package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"kavita/internal/hardcover"
	"kavita/internal/metadata"
)

type hardcoverState struct {
	configure   sync.Mutex
	exports     *exportQueue
	manual      atomic.Bool
	running     atomic.Bool
	failed      atomic.Bool
	lastShelf   atomic.Int64
	shelfFailed atomic.Bool
}

// Never serialize these fields in a response. The private file is atomically
// replaced only after a new key has passed a read-only account check.
type hardcoverOptions struct {
	Token                             string
	Account                           int
	Auto, Progress, Highlights, Shelf bool
}

func (s *Server) hardcoverOptions() (hardcoverOptions, error) {
	var v hardcoverOptions
	data, err := os.ReadFile(filepath.Join(s.config.Data, "hardcover.json"))
	if errors.Is(err, os.ErrNotExist) {
		return hardcoverOptions{Auto: s.config.HardcoverToken != ""}, nil
	}
	if err != nil {
		return v, err
	}
	err = json.Unmarshal(data, &v)
	return v, err
}
func (s *Server) saveHardcover(v hardcoverOptions) error {
	q := s.hc.exports
	q.mu.Lock()
	defer q.mu.Unlock()
	if err := writePrivateJSON(filepath.Join(s.config.Data, "hardcover.json"), v); err != nil {
		return err
	}
	q.setSharing(v)
	return nil
}
func (s *Server) metadataToken(v hardcoverOptions) string {
	if v.Token != "" {
		return v.Token
	}
	return s.config.HardcoverToken
}

func (s *Server) hardcoverStatus(w http.ResponseWriter, r *http.Request) {
	v, err := s.hardcoverOptions()
	if err != nil {
		result(w, err)
		return
	}
	var last int64
	if err = s.db.QueryRowContext(r.Context(), "SELECT coalesce(max(checked),0) FROM (SELECT max(checked) AS checked FROM hardcover_tags UNION ALL SELECT max(checked) FROM metadata_cache WHERE source='hardcover')").Scan(&last); err != nil {
		result(w, err)
		return
	}
	source := "none"
	if v.Token != "" {
		source = "quilt"
	} else if s.config.HardcoverToken != "" {
		source = "server"
	}
	q := s.hc.exports
	jsonResponse(w, map[string]any{
		"shelf": v.Shelf, "shelfFailed": s.hc.shelfFailed.Load(), "lastShelf": s.hc.lastShelf.Load(),
		"source": source, "lastChecked": last, "auto": v.Auto, "progress": v.Progress, "highlights": v.Highlights,
		"canExport": v.Token != "" || s.config.HardcoverToken != "", "managed": s.config.HardcoverToken != "",
		"running": s.hc.running.Load() || s.hc.manual.Load(), "failed": s.hc.failed.Load(),
		"exporting": v.Progress && q.busy(), "lastExport": q.last.Load(), "exportFailed": v.Progress && q.failed.Load(),
	})
}
func (s *Server) configureHardcover(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Token                             string
		Auto, Progress, Highlights, Shelf *bool
		RemoveToken                       bool
	}
	if !decode(w, r, &input) {
		return
	}
	if !s.hc.configure.TryLock() {
		http.Error(w, "Settings are busy", 409)
		return
	}
	defer s.hc.configure.Unlock()
	opt, err := s.hardcoverOptions()
	if err != nil {
		result(w, err)
		return
	}
	if input.Auto != nil {
		opt.Auto = *input.Auto
	}
	if input.Shelf != nil {
		opt.Shelf = *input.Shelf
	}
	if input.Progress != nil {
		opt.Progress = *input.Progress
	}
	if input.Highlights != nil {
		opt.Highlights = *input.Highlights
	}
	if input.RemoveToken && input.Token != "" {
		result(w, ErrInvalid)
		return
	}
	if input.RemoveToken {
		opt.Token = ""
		opt.Auto, opt.Shelf = false, false
		opt.Progress, opt.Highlights = false, false
	}
	if input.Token != "" {
		token := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(input.Token), "Bearer "))
		if token == "" || len(token) > 8192 || strings.ContainsAny(token, "\r\n\t ") || s.config.HardcoverToken != "" {
			result(w, ErrInvalid)
			return
		}
		account, err := hardcover.Verify(r.Context(), token)
		if err != nil {
			http.Error(w, "Could not verify this Hardcover key. The current connection is unchanged.", 422)
			return
		}
		if opt.Account > 0 && opt.Account != account {
			http.Error(w, "This library is linked to another Hardcover account", 409)
			return
		}
		opt.Token, opt.Account = token, account
		// Connecting a key is never consent to export a library.
		opt.Progress, opt.Highlights = false, false
		opt.Auto = true
	}
	if opt.Highlights && !opt.Progress || (opt.Progress || opt.Shelf) && s.metadataToken(opt) == "" {
		result(w, ErrInvalid)
		return
	}
	if err = s.saveHardcover(opt); err != nil {
		result(w, err)
		return
	}
	importsChanged := input.Token != "" || input.RemoveToken || input.Auto != nil || input.Shelf != nil
	if importsChanged {
		s.mu.Lock()
		s.resetImports()
		s.mu.Unlock()
		s.hc.failed.Store(false)
	}
	if input.Shelf != nil || input.RemoveToken || input.Token != "" {
		s.hc.lastShelf.Store(0)
		s.hc.shelfFailed.Store(false)
	}
	if importsChanged && (opt.Auto || opt.Shelf) {
		select {
		case s.refreshMetadata <- struct{}{}:
		default:
		}
	}
	s.hardcoverStatus(w, r)
}

func (s *Server) requestRefresh(w http.ResponseWriter, r *http.Request) {
	v, err := s.hardcoverOptions()
	if err != nil || s.metadataToken(v) == "" {
		http.Error(w, "Connect Hardcover first", 409)
		return
	}
	if !s.hc.running.Load() && s.hc.manual.CompareAndSwap(false, true) {
		select {
		case s.refreshMetadata <- struct{}{}:
		default:
		}
	}
	w.WriteHeader(http.StatusAccepted)
}

// One worker serializes scheduled and manual refreshes. Navigation never
// depends on an external request, even if the service is unreachable.
func (s *Server) RunMetadataUpdates(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.refreshMetadata:
			s.hc.running.Store(true)
			force := s.hc.manual.Swap(false)
			s.updateMetadata(ctx, force)
			s.hc.running.Store(false)
		}
	}
}
func (s *Server) updateMetadata(ctx context.Context, force bool) {
	ctx, cancel := s.importContext(ctx)
	defer cancel()
	opt, err := s.hardcoverOptions()
	if err != nil {
		s.hc.failed.Store(true)
		return
	}
	token := s.metadataToken(opt)
	if token == "" {
		return
	}
	if opt.Auto || force {
		s.refreshCatalog(ctx, token, force)
	}
	if opt.Shelf && ctx.Err() == nil {
		s.pullShelf(ctx, token, opt.Account, force)
	}
}

func (s *Server) refreshCatalog(ctx context.Context, token string, force bool) {
	s.mu.RLock()
	fields, links := s.prefs[metadata.Hardcover], s.prefs[metadata.Goodreads] != 0
	s.mu.RUnlock()
	err := hardcover.RefreshCatalog(ctx, s.db, s.Items(), token, fields, links, force)
	if ctx.Err() != nil {
		return
	}
	s.hc.failed.Store(err != nil)
	tags, err := hardcover.CachedTags(ctx, s.db)
	if err != nil {
		s.hc.failed.Store(true)
		return
	}
	cache, err := metadata.Read(ctx, s.db)
	if err != nil {
		s.hc.failed.Store(true)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tags = tags
	for key, v := range cache {
		if key.Source == metadata.Hardcover {
			s.cache[key] = v
		}
	}
	s.applyMetadata()
}
