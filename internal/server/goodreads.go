package server

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"kavita/internal/catalog"
	"kavita/internal/goodreads"
)

func (s *Server) goodreadsPreview(w http.ResponseWriter, r *http.Request) {
	var in struct{ Profile int64 }
	if !decode(w, r, &in) {
		return
	}
	if in.Profile < 1 || in.Profile > 9999999999 {
		result(w, ErrInvalid)
		return
	}
	if !s.goodreads.TryLock() {
		http.Error(w, "A shelf preview is in progress", 409)
		return
	}
	defer s.goodreads.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	preview, err := goodreads.Read(ctx, in.Profile)
	if err != nil {
		http.Error(w, "Could not read public shelves. Check the profile or import a CSV file.", 502)
		return
	}
	jsonResponse(w, preview)
}

// The client previews a public shelf or a local CSV. Only explicitly selected
// book IDs and states are submitted. Never import tags, reviews or credentials.
func (s *Server) goodreadsImport(w http.ResponseWriter, r *http.Request) {
	var input struct{ Changes []struct{ ID, Shelf string } }
	if !decode(w, r, &input) {
		return
	}
	if len(input.Changes) == 0 || len(input.Changes) > 2500 {
		result(w, ErrInvalid)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changes := map[int]catalog.State{}
	seen := map[string]bool{}
	now := time.Now().Unix()
	for _, c := range input.Changes {
		i, ok := s.index[c.ID]
		if !ok || seen[c.ID] || s.items[i].Kind != "book" || (c.Shelf != "to-read" && c.Shelf != "currently-reading" && c.Shelf != "read") {
			result(w, ErrInvalid)
			return
		}
		seen[c.ID] = true
		b := s.items[i]
		// Recheck under the lock. A title may have advanced since preview.
		state := b.State
		if state.Progress.Page > 0 || state.Progress.Fraction > 0 {
			continue
		}
		switch c.Shelf {
		case "to-read":
			if state.Wanted {
				continue
			}
			state.Wanted = true
		case "currently-reading":
			state.Progress = catalog.Progress{Page: 1, Updated: now}
		case "read":
			state.Progress = catalog.Progress{Page: max(1, b.Pages), Fraction: 1, Updated: now}
		}
		changes[i] = state
	}
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		result(w, err)
		return
	}
	defer tx.Rollback()
	for i, state := range changes {
		item := s.items[i]
		if state.Wanted != item.State.Wanted {
			_, err = tx.Exec("INSERT INTO reading(id,wanted) VALUES(?,1) ON CONFLICT(id) DO UPDATE SET wanted=1", item.ID)
		} else {
			body, _ := json.Marshal(state.Progress)
			_, err = tx.Exec("INSERT INTO reading(id,progress) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET progress=excluded.progress", item.ID, string(body))
		}
		if err != nil {
			result(w, err)
			return
		}
	}
	if err = tx.Commit(); err != nil {
		result(w, err)
		return
	}
	for i, state := range changes {
		s.items[i].State = state
		s.hc.exports.progressSaved(s.items[i])
	}
	s.libraryChanged()
	jsonResponse(w, map[string]int{"applied": len(changes)})
}
