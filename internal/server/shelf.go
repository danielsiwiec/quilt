package server

import (
	"context"
	"time"

	"kavita/internal/hardcover"
)

func (s *Server) pullShelf(ctx context.Context, token string, account int, force bool) {
	if !force && s.hc.lastShelf.Load() > time.Now().Add(-time.Hour).Unix() {
		return
	}
	shelf, err := hardcover.WantToRead(ctx, token, account)
	if err == nil {
		err = s.addShelfMatches(ctx, shelf)
	}
	if ctx.Err() != nil {
		return
	}
	s.hc.shelfFailed.Store(err != nil)
	if err == nil {
		s.hc.lastShelf.Store(time.Now().Unix())
	}
}

// A remote shelf can suggest new bookmarks. It never removes a local choice,
// restores a dismissed title, or touches reading progress or annotations.
func (s *Server) addShelfMatches(ctx context.Context, shelf hardcover.Shelf) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	matches := map[int]int{}
	for i, b := range s.items {
		id := shelf[b.Hardcover]
		if b.Kind != "book" || id == 0 || (b.HardcoverID != 0 && id != b.HardcoverID) {
			continue
		}
		if _, found := matches[id]; found {
			matches[id] = -1
		} else {
			matches[id] = i
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var added []int
	for _, i := range matches {
		if i < 0 {
			continue
		}
		b := s.items[i]
		if b.State.Wanted || b.State.Progress.Fraction > 0 || b.State.Progress.Page > 0 {
			continue
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO reading(id,wanted) VALUES(?,1)
            ON CONFLICT(id) DO UPDATE SET wanted=1 WHERE reading.wanted IS NULL`, b.ID)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n > 0 {
			added = append(added, i)
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	for _, i := range added {
		s.items[i].State.Wanted = true
	}
	if len(added) > 0 {
		s.libraryChanged()
	}
	return nil
}
