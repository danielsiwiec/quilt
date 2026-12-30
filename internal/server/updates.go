package server

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"kavita/internal/catalog"
)

// File copies often preserve a publication's original timestamp. Keep that
// date for the initial collection, then remember when each new title arrived
// even across restarts. An empty ID marks a completed, possibly empty, seed.
func (s *Server) rememberAdditions(ctx context.Context, items []catalog.Item) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, "SELECT id,added FROM first_seen")
	if err != nil {
		return err
	}
	defer rows.Close()
	seen := make(map[string]int64, len(items)+1)
	for rows.Next() {
		var id string
		var added int64
		if err = rows.Scan(&id, &added); err != nil {
			return err
		}
		seen[id] = added
	}
	if err = rows.Err(); err != nil {
		return err
	}
	now := time.Now().Unix()
	_, seeded := seen[""]
	if !seeded {
		if _, err = tx.ExecContext(ctx, "INSERT INTO first_seen VALUES('',?)", now); err != nil {
			return err
		}
	}
	for i := range items {
		b := &items[i]
		if added, ok := seen[b.ID]; ok {
			b.Added = added
			continue
		}
		if seeded {
			b.Added = now
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO first_seen VALUES(?,?)", b.ID, b.Added); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Called under mu for catalog and metadata changes. The per-reader outbox
// handles progress writes without triggering a full reload on every page turn.
func (s *Server) libraryChanged() {
	s.payload = nil
	if s.changes != nil {
		close(s.changes)
	}
	s.changes = make(chan struct{})
}

// Only the private web listener has this route. An initial ETag on every
// connection closes the race between loading the shelf and subscribing.
func (s *Server) libraryEvents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	if r.Method == http.MethodHead {
		return
	}
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	controller := http.NewResponseController(w)
	var last string
updates:
	for {
		s.mu.RLock()
		changed := s.changes
		s.mu.RUnlock()
		if tag := s.representation().etag; tag != last {
			if _, err := fmt.Fprintf(w, "data: %s\n\n", tag); err != nil || controller.Flush() != nil {
				return
			}
			last = tag
		}
		for {
			select {
			case <-r.Context().Done():
				return
			case <-changed:
				continue updates
			case <-heartbeat.C:
				if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil || controller.Flush() != nil {
					return
				}
			}
		}
	}
}
