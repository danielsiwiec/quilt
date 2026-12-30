package server

import (
	"context"
	"database/sql"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"kavita/internal/catalog"
	"kavita/internal/hardcover"
)

// SQLite holds the latest position, each highlight and the export receipts.
// One wake-up covers any number of commits before the worker reads them.
type exportQueue struct {
	activity, settings   chan struct{}
	progress, highlights atomic.Bool
	running, failed      atomic.Bool
	last                 atomic.Int64

	// Serialize changes of consent with starting or cancelling a batch.
	// Never hold this lock while contacting Hardcover.
	mu     sync.Mutex
	cancel context.CancelFunc
}

func newExportQueue() *exportQueue {
	return &exportQueue{activity: make(chan struct{}, 1), settings: make(chan struct{}, 1)}
}

func (q *exportQueue) busy() bool {
	return q.running.Load() || len(q.settings) > 0 || (!q.failed.Load() && len(q.activity) > 0)
}

func signalExport(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (q *exportQueue) notify(b catalog.Item) {
	if b.Kind == "book" && b.HardcoverID > 0 {
		signalExport(q.activity)
	}
}

func (q *exportQueue) progressSaved(b catalog.Item) {
	if q.progress.Load() && b.State.Progress.Fraction >= .01 {
		q.notify(b)
	}
}

// Called with mu held after the preferences have been saved successfully.
func (q *exportQueue) setSharing(opt hardcoverOptions) {
	if q.progress.Load() == opt.Progress && q.highlights.Load() == opt.Highlights {
		return
	}
	if q.cancel != nil {
		q.cancel()
	}
	q.progress.Store(opt.Progress)
	q.highlights.Store(opt.Highlights)
	q.failed.Store(false)
	if !opt.Progress {
		q.last.Store(0)
	}
	signalExport(q.settings)
}

type exportFunc func(context.Context, *sql.DB, []catalog.Item, string, bool) error

// The worker is independent of catalog refreshes. Both use the same Hardcover
// request limiter. On restart, reconcile any writes made before shutdown.
func (s *Server) RunHardcoverExports(ctx context.Context) {
	s.runExports(ctx, hardcover.Sync)
}

func (s *Server) runExports(ctx context.Context, send exportFunc) {
	q := s.hc.exports
	signalExport(q.settings)
	var retry <-chan time.Time
	var delay time.Duration
	activity := q.activity
	for {
		select {
		case <-ctx.Done():
			return
		case <-q.settings:
			delay = 0
		case <-activity:
		case <-retry:
		}
		if ctx.Err() != nil {
			return
		}
		if err := s.export(ctx, send); err != nil {
			// Page turns during an outage must not defeat backoff. Changes
			// of consent still take effect immediately, even during a retry.
			delay = min(max(5*time.Second, 2*delay), 5*time.Minute)
			retry, activity = time.After(delay), nil
			log.Printf("Hardcover sync failed, retrying in %s", delay)
			continue
		}
		delay, retry, activity = 0, nil, q.activity
	}
}

func (s *Server) export(ctx context.Context, send exportFunc) error {
	q := s.hc.exports
	q.running.Store(true)
	defer q.running.Store(false)
	q.mu.Lock()
	// Drain only before the snapshot. A save during a request must schedule
	// another pass even if it updates the very same book.
	select {
	case <-q.settings:
	default:
	}
	select {
	case <-q.activity:
	default:
	}
	opt, err := s.hardcoverOptions()
	if err != nil {
		q.failed.Store(true)
		q.mu.Unlock()
		return err
	}
	// The flags filter notifications. Always check the persisted opt-in
	// before sending, including after restart or a failed request.
	q.progress.Store(opt.Progress)
	q.highlights.Store(opt.Highlights)
	token := s.metadataToken(opt)
	if !opt.Progress || token == "" {
		q.mu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	q.cancel = cancel
	q.mu.Unlock()

	err = send(ctx, s.db, s.Items(), token, opt.Highlights)

	q.mu.Lock()
	defer q.mu.Unlock()
	q.cancel = nil
	if ctx.Err() != nil {
		return nil
	}
	q.failed.Store(err != nil)
	if err == nil {
		q.last.Store(time.Now().Unix())
	}
	return err
}
