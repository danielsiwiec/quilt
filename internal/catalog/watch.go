package catalog

import (
	"context"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Monitor keeps the directory watches in step with the visible media tree.
// A bind mount may deliver only part of a rename, or no event at all. Keep
// a second, metadata-only check independent of the full scheduled reindex.
type Monitor struct {
	roots        []string
	watcher      *fsnotify.Watcher
	indexed      map[string]fileStamp
	dirs         map[string]time.Time
	lastCheck    time.Time
	incomplete   bool
	quiet, check time.Duration
}

type fileStamp struct{ size, modified int64 }

// Open the watches before the initial scan so an addition during startup
// cannot slip between the scan and the first observation of the directory.
func NewMonitor(ctx context.Context, cfg Config) *Monitor {
	m := &Monitor{quiet: 250 * time.Millisecond, check: 2 * time.Second}
	for _, root := range cfg.roots() {
		if root != "" {
			if abs, err := filepath.Abs(root); err == nil {
				m.roots = append(m.roots, abs)
			}
		}
	}
	if len(m.roots) == 0 {
		return m
	}
	var err error
	m.watcher, err = fsnotify.NewBufferedWatcher(512)
	if err != nil {
		log.Printf("file notifications unavailable, checking for changes every 2s: %v", err)
		m.incomplete = true
	}
	if m.indexed, err = m.snapshot(ctx); err != nil {
		log.Printf("initial media check: %v", err)
	}
	return m
}

func mediaInput(name string) bool {
	return !strings.HasPrefix(name, ".") && (mediaFormat(name) != "" || name == "cover.jpg" || name == "metadata.opf")
}

// A snapshot reads names, sizes and timestamps only. Register a new directory
// before enumerating its contents, including when a whole folder is moved in.
func (m *Monitor) snapshot(ctx context.Context) (map[string]fileStamp, error) {
	stamps := make(map[string]fileStamp, len(m.indexed))
	dirs := make(map[string]time.Time, len(m.dirs))
	existing := map[string]bool{}
	if m.watcher != nil {
		for _, p := range m.watcher.WatchList() {
			existing[p] = true
		}
	}
	for _, root := range m.roots {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if d.IsDir() {
				if p != root && ignoredDir(d.Name()) {
					return filepath.SkipDir
				}
				info, err := d.Info()
				if err != nil {
					return err
				}
				dirs[p] = info.ModTime()
				if m.watcher != nil && !existing[p] {
					if err := m.watcher.Add(p); err != nil && !m.incomplete {
						log.Printf("incomplete file notifications, checking for changes every 2s: %v", err)
						m.incomplete = true
					}
				}
				delete(existing, p)
				return nil
			}
			if !d.Type().IsRegular() || !mediaInput(d.Name()) {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			stamps[p] = fileStamp{info.Size(), info.ModTime().UnixNano()}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	for p := range existing {
		_ = m.watcher.Remove(p)
	}
	m.dirs = dirs
	m.lastCheck = time.Now()
	return stamps, nil
}

// Testing directory mtimes catches missed additions, moves and deletes without
// repeatedly listing every book. Reconcile in-place writes less frequently.
func (m *Monitor) needsCheck() bool {
	if m.incomplete || time.Since(m.lastCheck) >= time.Minute {
		return true
	}
	for dir, mtime := range m.dirs {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || !info.ModTime().Equal(mtime) {
			return true
		}
	}
	return false
}

// Run serializes bursts into one scan, leaving normal HTTP handlers free.
// Only advance the baseline after a successful scan. Busy scanners, temporary
// I/O failures and notification overflows must never lose a change.
func (m *Monitor) Run(ctx context.Context, scan func(context.Context) error) {
	if len(m.roots) == 0 {
		return
	}
	var events <-chan fsnotify.Event
	var errs <-chan error
	if m.watcher != nil {
		defer m.watcher.Close()
		events, errs = m.watcher.Events, m.watcher.Errors
	}
	check := time.NewTimer(m.check)
	defer check.Stop()
	quiet := time.NewTimer(m.quiet)
	quiet.Stop()
	defer quiet.Stop()
	var pending bool
	var deadline time.Time
	queue := func() {
		now := time.Now()
		if !pending {
			pending = true
			deadline = now.Add(2 * time.Second)
		}
		if now.Before(deadline) {
			quiet.Reset(min(m.quiet, deadline.Sub(now)))
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case event, open := <-events:
			if !open {
				events = nil
				m.incomplete = true
				continue
			}
			name := filepath.Base(event.Name)
			// Directory creation, removal and moves also need reconciliation.
			if ignoredDir(name) || (!mediaInput(name) && !event.Has(fsnotify.Create|fsnotify.Remove|fsnotify.Rename)) {
				continue
			}
			queue()
		case err, open := <-errs:
			if !open {
				errs = nil
				continue
			}
			log.Printf("checking media after file notification error: %v", err)
			queue()
		case <-check.C:
			check.Reset(m.check)
			if pending || !m.needsCheck() {
				continue
			}
			current, err := m.snapshot(ctx)
			if err != nil {
				if ctx.Err() == nil && !os.IsNotExist(err) {
					log.Printf("media check: %v", err)
				}
				continue
			}
			if !maps.Equal(m.indexed, current) {
				queue()
			}
		case <-quiet.C:
			pending = false
			current, err := m.snapshot(ctx)
			if err == nil && !maps.Equal(m.indexed, current) {
				err = scan(ctx)
				if err == nil {
					m.indexed = current
				}
			}
			if err != nil && ctx.Err() == nil {
				log.Printf("library change pending: %v", err)
				m.lastCheck = time.Time{}
				check.Reset(time.Second)
			}
		}
	}
}
