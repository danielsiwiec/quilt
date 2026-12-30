package server

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"
	"kavita/internal/catalog"
	"kavita/internal/goodreads"
	"kavita/internal/hardcover"
	"kavita/internal/metadata"
)

// Invalidate in-flight provider requests when a key or selection changes,
// including queued batches that have not yet reached the network.
func (s *Server) resetImports() {
	s.cancelImports()
	s.imports, s.cancelImports = context.WithCancel(context.Background())
	clear(s.lookups.retry)
}

func (s *Server) importContext(parent context.Context) (context.Context, context.CancelFunc) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(s.imports, cancel)
	return ctx, func() { stop(); cancel() }
}

// Always rebuild the projection from local records, so switches take effect
// immediately, without a scan or another request to either provider. Reading
// activity may have changed since the scan and must survive every refresh.
// The caller holds s.mu.
func (s *Server) applyMetadata() {
	items := slices.Clone(s.base)
	if items == nil {
		items = []catalog.Item{}
	}
	hc, gr := s.prefs[metadata.Hardcover], s.prefs[metadata.Goodreads]
	s.genres = s.baseGenres
	if !hc.Has(metadata.Genres) {
		s.genres = []string{}
	}
	s.tags.Apply(items)
	for i := range items {
		b := &items[i]
		if len(s.items) > 0 {
			b.State = s.items[i].State
		}
		if b.Kind != "book" {
			continue
		}
		h := s.cache[metadata.Key{Source: metadata.Hardcover, Ref: b.Hardcover}].Book
		if b.Goodreads == 0 && h.GoodreadsID > 0 {
			b.Goodreads = h.GoodreadsID
		}
		g := s.cache[metadata.Key{Source: metadata.Goodreads, Ref: goodreads.Reference(*b)}].Book
		if b.Goodreads == 0 && g.GoodreadsID > 0 {
			b.Goodreads = g.GoodreadsID
		}
		if !hc.Has(metadata.Genres) {
			b.Genres = []string{}
		}
		if !hc.Has(metadata.Ratings) {
			if b.Stars == b.HardcoverStars && b.HardcoverStars > 0 {
				b.Stars, b.Rating = 0, 0
			}
			b.HardcoverStars = 0
		} else if h.Stars > 0 {
			b.HardcoverStars = h.Stars
		}
		if !gr.Has(metadata.Ratings) {
			if b.Stars == b.GoodreadsStars && b.GoodreadsStars > 0 {
				b.Stars, b.Rating = 0, 0
			}
			b.GoodreadsStars = 0
		} else if g.Stars > 0 {
			b.GoodreadsStars = g.Stars
		}
		if hc.Has(metadata.Descriptions) && h.Summary != "" {
			b.Summary = h.Summary
		} else if gr.Has(metadata.Descriptions) && g.Summary != "" {
			b.Summary = g.Summary
		}
		// Keep a curated reading order. Fill gaps without turning a lone
		// volume into a series or moving a book out of a local collection.
		if hc.Has(metadata.Series) && h.Series != "" {
			if b.Series == "" {
				b.Series, b.Number = h.Series, h.Number
			}
			if b.Number == 0 && strings.EqualFold(b.Series, h.Series) {
				b.Number = h.Number
			}
		}
	}
	catalog.GroupSeries(items)
	s.items = items
	s.libraryChanged()
}

func (s *Server) metadataSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	provider := r.PathValue("source")
	allowed := metadata.Supported(provider)
	if allowed == 0 {
		http.NotFound(w, r)
		return
	}
	var patch map[string]*bool
	if r.Method == "PUT" {
		if !decode(w, r, &patch) {
			return
		}
		if len(patch) == 0 {
			result(w, ErrInvalid)
			return
		}
		for name, value := range patch {
			if value == nil || metadata.Names[name]&allowed == 0 {
				result(w, ErrInvalid)
				return
			}
		}
	}
	s.mu.Lock()
	f := s.prefs[provider]
	for name, value := range patch {
		if *value {
			f |= metadata.Names[name]
		} else {
			f &^= metadata.Names[name]
		}
	}
	change := s.prefs[provider] != f
	if change {
		if err := s.prefs.Set(r.Context(), s.db, provider, f); err != nil {
			s.mu.Unlock()
			result(w, err)
			return
		}
		s.resetImports()
		s.applyMetadata()
	}
	s.mu.Unlock()
	if change {
		select {
		case s.refreshMetadata <- struct{}{}:
		default:
		}
	}
	jsonResponse(w, f.Options(provider))
}

type lookups struct {
	group         singleflight.Group
	goodreadsGate chan struct{}
	nextGoodreads time.Time
	retry         map[metadata.Key]time.Time
	// The production clients are fixed-host, read-only requests.
	readGoodreads func(context.Context, catalog.Item, metadata.Fields) (metadata.Book, error)
	readHardcover func(context.Context, string, string, metadata.Fields) (metadata.Book, error)
}

func newLookups() lookups {
	return lookups{goodreadsGate: make(chan struct{}, 1), retry: map[metadata.Key]time.Time{},
		readGoodreads: goodreads.Lookup, readHardcover: hardcover.Reviews}
}
func (l *lookups) fetchGoodreads(ctx context.Context, b catalog.Item, f metadata.Fields) (metadata.Book, error) {
	select {
	case l.goodreadsGate <- struct{}{}:
	case <-ctx.Done():
		return metadata.Book{}, ctx.Err()
	}
	defer func() { <-l.goodreadsGate }()
	if wait := time.Until(l.nextGoodreads); wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return metadata.Book{}, ctx.Err()
		}
	}
	l.nextGoodreads = time.Now().Add(2 * time.Second)
	return l.readGoodreads(ctx, b, f)
}

type communitySource struct {
	Source      string            `json:"source"`
	Count       int               `json:"count,omitempty"`
	Reviews     []metadata.Review `json:"reviews,omitempty"`
	Unavailable bool              `json:"unavailable,omitempty"`
	Updated     bool              `json:"-"`
}

type lookup struct {
	provider, token string
	item            catalog.Item
	key             metadata.Key
	fields          metadata.Fields
}

// Keep the ISBN as the key for a match made from an ISBN, even after a
// successful lookup gives the browser a new, clickable edition link.
func (s *Server) lookupPlan(id string, token string) ([]lookup, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	i, ok := s.index[id]
	if !ok {
		return nil, false
	}
	b := s.items[i]
	var plan []lookup
	if b.Kind != "book" {
		return plan, true
	}
	if f := s.prefs[metadata.Hardcover]; b.Hardcover != "" && f.Has(metadata.Reviews) {
		key := metadata.Key{Source: metadata.HardcoverReviews, Ref: b.Hardcover}
		if token != "" || s.cache[key].Checked > 0 {
			plan = append(plan, lookup{metadata.Hardcover, token, b, key, f & (metadata.Ratings | metadata.Reviews)})
		}
	}
	if f := s.prefs[metadata.Goodreads]; f != 0 {
		b.Goodreads = s.base[i].Goodreads
		if b.Goodreads == 0 {
			b.Goodreads = s.cache[metadata.Key{Source: metadata.Hardcover, Ref: b.Hardcover}].GoodreadsID
		}
		if ref := goodreads.Reference(b); ref != "" {
			plan = append(plan, lookup{metadata.Goodreads, "", b, metadata.Key{Source: metadata.Goodreads, Ref: ref}, f})
		}
	}
	return plan, true
}

func (s *Server) community(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	scope, done := s.importContext(r.Context())
	defer done()
	opt, err := s.hardcoverOptions()
	if err != nil {
		result(w, err)
		return
	}
	plan, ok := s.lookupPlan(r.PathValue("id"), s.metadataToken(opt))
	if !ok {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(scope, 14*time.Second)
	defer cancel()
	// Neither provider blocks the other or the main catalog request.
	jobs := make([]chan communitySource, len(plan))
	for i, q := range plan {
		jobs[i] = make(chan communitySource, 1)
		go func() { jobs[i] <- s.lookup(ctx, q) }()
	}
	sources := []communitySource{}
	updated := false
	for _, job := range jobs {
		src := <-job
		updated = updated || src.Updated
		if src.Source != "" && (src.Unavailable || len(src.Reviews) > 0 || src.Count > 0) {
			sources = append(sources, src)
		}
	}
	jsonResponse(w, map[string]any{"sources": sources, "updated": updated})
}

func (s *Server) lookup(ctx context.Context, q lookup) communitySource {
	changed, err, _ := s.lookups.group.Do(q.key.Source+"\x00"+q.key.Ref, func() (any, error) {
		s.mu.RLock()
		cached, retry := s.cache[q.key], s.lookups.retry[q.key]
		s.mu.RUnlock()
		if cached.Fresh(q.fields) || retry.After(time.Now()) || (q.provider == metadata.Hardcover && q.token == "") {
			return nil, nil
		}
		var b metadata.Book
		var err error
		if q.provider == metadata.Hardcover {
			b, err = s.lookups.readHardcover(ctx, q.token, q.item.Hardcover, q.fields)
		} else {
			b, err = s.lookups.fetchGoodreads(ctx, q.item, q.fields)
		}
		if err != nil {
			if ctx.Err() == nil {
				s.mu.Lock()
				s.lookups.retry[q.key] = time.Now().Add(15 * time.Minute)
				s.mu.Unlock()
			}
			return nil, err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		// A user may have turned a field off while the request was in flight.
		if ctx.Err() != nil || !s.prefs[q.provider].Has(q.fields) {
			return nil, nil
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, err
		}
		defer tx.Rollback()
		entry, err := metadata.Save(ctx, tx, q.key, q.fields, b)
		if err != nil {
			return nil, err
		}
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		delete(s.lookups.retry, q.key)
		s.cache[q.key] = entry
		if q.provider == metadata.Goodreads {
			s.applyMetadata()
			return true, nil
		}
		return nil, nil
	})
	s.mu.RLock()
	defer s.mu.RUnlock()
	f := s.prefs[q.provider]
	cached := s.cache[q.key]
	out := communitySource{Updated: changed == true}
	if !f.Has(metadata.Reviews) {
		return out
	}
	out.Source = q.provider
	out.Unavailable = err != nil || s.lookups.retry[q.key].After(time.Now())
	out.Count = cached.ReviewCount
	out.Reviews = slices.Clone(cached.Reviews)
	if !f.Has(metadata.Ratings) {
		for i := range out.Reviews {
			out.Reviews[i].Stars = 0
		}
	}
	return out
}
