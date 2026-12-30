package server

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"kavita/internal/catalog"
)

// These numeric identifiers are for clients of the original Reader API. Look
// up the file by chapter and derive its parents from the read-only import.
type readerProgress struct {
	catalog.LegacyIDs
	PageNum         int       `json:"pageNum"`
	BookScrollID    *string   `json:"bookScrollId"`
	KoboSpan        *string   `json:"koboSpan"`
	LastModifiedUTC time.Time `json:"lastModifiedUtc"`
}

func asReaderProgress(b catalog.Item) readerProgress {
	p := b.State.Progress
	dto := readerProgress{LegacyIDs: b.Legacy, PageNum: p.Page}
	if p.Updated > 0 {
		dto.LastModifiedUTC = time.Unix(p.Updated, 0).UTC()
	}
	if p.KoboSpan != "" {
		dto.KoboSpan = &p.KoboSpan
	}
	if b.Format == "epub" {
		// Kavita uses a zero-based EPUB spine, with the position after the
		// last section reserved for completion. Fixed pages are one-based.
		dto.PageNum = max(0, p.Page-1)
		if p.XPath != "" {
			dto.BookScrollID = &p.XPath
		} else if strings.HasPrefix(p.Location, "//") {
			dto.BookScrollID = &p.Location
		}
	}
	if p.Fraction >= 1 && b.Pages > 0 {
		dto.PageNum, dto.BookScrollID, dto.KoboSpan = b.Pages, nil, nil
	}
	return dto
}

func (s *Server) legacyProgress(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	var input struct {
		catalog.LegacyIDs
		PageNum      *int   `json:"pageNum"`
		BookScrollID string `json:"bookScrollId"`
		KoboSpan     string `json:"koboSpan"`
	}
	if r.Method == http.MethodGet {
		input.Chapter, _ = strconv.Atoi(r.URL.Query().Get("chapterId"))
	} else {
		if !decode(w, r, &input) {
			return
		}
		if input.PageNum == nil {
			result(w, ErrInvalid)
			return
		}
	}
	if input.Chapter <= 0 {
		result(w, ErrInvalid)
		return
	}
	s.mu.RLock()
	i, ok := s.chapters[input.Chapter]
	var b catalog.Item
	if ok && i >= 0 {
		b = s.items[i]
	}
	s.mu.RUnlock()
	if !ok {
		result(w, ErrMissing)
		return
	}
	if i < 0 {
		http.Error(w, "Ambiguous chapter. Use the individual item's progress endpoint.", http.StatusConflict)
		return
	}
	old := asReaderProgress(b)
	if r.Method == http.MethodGet {
		jsonResponse(w, old)
		return
	}

	page := max(0, *input.PageNum)
	p := catalog.Progress{Page: page, KoboSpan: input.KoboSpan}
	if b.Pages > 0 {
		page = min(page, b.Pages)
		p.Page = page
		p.Fraction = float64(page) / float64(b.Pages)
	}
	if p.Fraction == 1 {
		p.KoboSpan = ""
	} else if b.Format == "epub" && (page > 0 || input.BookScrollID != "" || p.KoboSpan != "") {
		p.Page = page + 1
		p.Location = input.BookScrollID
		if strings.HasPrefix(p.Location, "//") {
			p.XPath = p.Location
		}
	}
	// A duplicate report must not replace an exact device percentage or
	// browser CFI with the coarser position represented in the old protocol.
	current := b.State.Progress
	if old.PageNum == page && current.KoboSpan == p.KoboSpan &&
		((old.BookScrollID == nil && p.Location == "") || (old.BookScrollID != nil && *old.BookScrollID == p.Location)) &&
		(current.Page == p.Page || p.Page != 0) {
		w.WriteHeader(http.StatusOK)
		return
	}
	if err := s.UpdateProgress(b.ID, p); err != nil {
		result(w, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (s *Server) hasProgress(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.URL.Query().Get("seriesId"))
	if err != nil || id <= 0 {
		result(w, ErrInvalid)
		return
	}
	s.mu.RLock()
	has := false
	for _, b := range s.items {
		if b.Legacy.Series == id && (b.State.Progress.Page > 0 || b.State.Progress.Fraction > 0) {
			has = true
			break
		}
	}
	s.mu.RUnlock()
	w.Header().Set("Cache-Control", "private, no-store")
	jsonResponse(w, has)
}
