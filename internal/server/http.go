package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"kavita/internal/catalog"
	"kavita/internal/devices"
)

func jsonResponse(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(value)
}
func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		http.Error(w, "expected JSON", 415)
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024))
	if dec.Decode(dst) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid JSON", 400)
		return false
	}
	return true
}
func result(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		w.WriteHeader(204)
	case errors.Is(err, ErrMissing):
		http.Error(w, err.Error(), 404)
	case errors.Is(err, ErrInvalid):
		http.Error(w, err.Error(), 400)
	case errors.Is(err, ErrScanning), errors.Is(err, ErrStale):
		http.Error(w, err.Error(), 409)
	default:
		log.Printf("request failed: %v", err)
		http.Error(w, "server error", 500)
	}
}

// Handlers returns separate servers for the trusted web app and the reader
// proxies. The latter never registers the app shell or private endpoints.
func (s *Server) Handlers() (http.Handler, http.Handler, error) {
	mux := http.NewServeMux()
	restricted := http.NewServeMux()
	s.registerKeys(mux)
	mux.HandleFunc("GET /api/settings/metadata/{source}", s.metadataSettings)
	mux.HandleFunc("PUT /api/settings/metadata/{source}", s.metadataSettings)
	mux.HandleFunc("GET /api/items/{id}/community", s.community)
	mux.HandleFunc("GET /api/settings/hardcover", s.hardcoverStatus)
	mux.HandleFunc("PUT /api/settings/hardcover", s.configureHardcover)
	mux.HandleFunc("POST /api/settings/hardcover/refresh", s.requestRefresh)
	mux.HandleFunc("POST /api/settings/goodreads/preview", s.goodreadsPreview)
	mux.HandleFunc("POST /api/settings/goodreads/import", s.goodreadsImport)
	mux.HandleFunc("POST /api/settings/recipients", s.editRecipient)
	mux.HandleFunc("PUT /api/settings/recipients/{id}", s.editRecipient)
	mux.HandleFunc("DELETE /api/settings/recipients/{id}", s.editRecipient)
	mux.HandleFunc("PUT /api/settings/recipients/{id}/visibility", s.recipientVisibility)
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		s.mu.RLock()
		defer s.mu.RUnlock()
		jsonResponse(w, map[string]any{"items": len(s.items), "notes": len(s.notes)})
	})
	mux.HandleFunc("GET /api/library/events", s.libraryEvents)
	mux.HandleFunc("GET /api/library", func(w http.ResponseWriter, r *http.Request) {
		data := s.representation()
		w.Header().Set("ETag", data.etag)
		w.Header().Set("Vary", "Accept-Encoding")
		w.Header().Set("Cache-Control", "private, no-cache")
		if r.Header.Get("If-None-Match") == data.etag {
			w.WriteHeader(304)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			w.Write(data.compressed)
		} else {
			w.Write(data.raw)
		}
	})
	mux.HandleFunc("GET /api/email/devices", s.emailDevices)
	mux.HandleFunc("POST /api/email/send", s.sendToDevice)
	mux.HandleFunc("POST /api/scan", func(w http.ResponseWriter, r *http.Request) { result(w, s.Scan(r.Context())) })
	mux.HandleFunc("GET /api/items/{id}/file", func(w http.ResponseWriter, r *http.Request) { s.ServeFile(w, r, r.PathValue("id")) })
	mux.HandleFunc("GET /api/items/{id}/cover", func(w http.ResponseWriter, r *http.Request) { s.ServeCover(w, r, r.PathValue("id")) })
	mux.HandleFunc("GET /api/items/{id}/pages", s.pages)
	mux.HandleFunc("GET /api/items/{id}/pages/{page}", s.pages)
	for _, prefix := range []string{"/api/reader/", "/api/Reader/"} {
		mux.HandleFunc("GET "+prefix+"get-progress", s.legacyProgress)
		mux.HandleFunc("POST "+prefix+"progress", s.legacyProgress)
		mux.HandleFunc("GET "+prefix+"has-progress", s.hasProgress)
	}
	mux.HandleFunc("GET /api/items/{id}/progress", func(w http.ResponseWriter, r *http.Request) {
		b, ok := s.get(r.PathValue("id"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		jsonResponse(w, b.State.Progress)
	})
	mux.HandleFunc("PUT /api/items/{id}/progress", func(w http.ResponseWriter, r *http.Request) {
		var p catalog.Progress
		if decode(w, r, &p) {
			result(w, s.UpdateProgress(r.PathValue("id"), p))
		}
	})
	mux.HandleFunc("PUT /api/items/{id}/wanted", func(w http.ResponseWriter, r *http.Request) {
		var v struct {
			Wanted *bool `json:"wanted"`
		}
		if decode(w, r, &v) {
			if v.Wanted == nil {
				result(w, ErrInvalid)
				return
			}
			result(w, s.want(r.PathValue("id"), *v.Wanted))
		}
	})
	mux.HandleFunc("PUT /api/notes/{id}", func(w http.ResponseWriter, r *http.Request) {
		var n catalog.Note
		if decode(w, r, &n) {
			n.ID = r.PathValue("id")
			result(w, s.AddNote(n))
		}
	})
	mux.HandleFunc("DELETE /api/notes/{id}", func(w http.ResponseWriter, r *http.Request) { result(w, s.DeleteNote(r.PathValue("id"))) })
	if s.config.DeviceKey != "" {
		cfg := devices.Config{Key: s.config.DeviceKey, PublicOrigin: s.config.DeviceOrigin}
		if err := devices.Register(mux, restricted, s.db, cfg, s); err != nil {
			return nil, nil, err
		}
		for _, prefix := range []string{"/api/reader/", "/api/Reader/"} {
			readWrite := devices.GuardProgress(s.db, cfg.Key, s.legacyProgress)
			restricted.HandleFunc("GET "+prefix+"get-progress", readWrite)
			restricted.HandleFunc("POST "+prefix+"progress", readWrite)
			restricted.HandleFunc("GET "+prefix+"has-progress", devices.GuardProgress(s.db, cfg.Key, s.hasProgress))
		}
	} else {
		mux.HandleFunc("GET /api/readers", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			jsonResponse(w, map[string]bool{"enabled": false})
		})
	}
	mux.HandleFunc("GET /api/", http.NotFound)
	assets := http.FileServer(http.Dir(s.config.Web))
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/install" {
			r.URL.Path = "/install.html"
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public,max-age=31536000,immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'wasm-unsafe-eval' blob:; style-src 'self' 'unsafe-inline' blob:; img-src 'self' data: blob:; font-src 'self' data: blob:; media-src 'self' data: blob:; connect-src 'self' blob: data:; worker-src 'self' blob:; frame-src 'self' blob:; object-src 'none'; base-uri 'self' blob:; frame-ancestors 'self'")
		// Compression is done once during the build, including the PDF worker.
		ext := filepath.Ext(r.URL.Path)
		if ext == ".webmanifest" {
			w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
		}
		if (ext == ".js" || ext == ".mjs" || ext == ".css" || ext == ".wasm") && r.URL.Path != "/sw.js" {
			w.Header().Set("Vary", "Accept-Encoding")
			if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") && r.Header.Get("Range") == "" {
				w.Header().Set("Content-Type", mime.TypeByExtension(ext))
				w.Header().Set("Content-Encoding", "gzip")
				r.URL.Path += ".gz"
			}
		}
		assets.ServeHTTP(w, r)
	})
	return guarded(mux), guarded(restricted), nil
}

func guarded(mux http.Handler) http.Handler {
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		if strings.HasPrefix(r.URL.Path, "/api/settings/") {
			w.Header().Set("Cache-Control", "private, no-store")
		}
		protected.ServeHTTP(w, r)
	})
}

var mediaTypes = map[string]string{"pdf": "application/pdf", "epub": "application/epub+zip", "cbr": "application/vnd.comicbook-rar", "cbz": "application/vnd.comicbook+zip"}

func (s *Server) ServeFile(w http.ResponseWriter, r *http.Request, id string) {
	b, ok := s.get(id)
	if !ok || b.File == "" {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(b.File)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	kind := mediaTypes[b.Format]
	if kind == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", kind)
	// A versioned API request may already require no-store.
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "private, no-cache")
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(b.File)}))
	w.Header().Set("ETag", fmt.Sprintf(`"%x-%x"`, info.Size(), info.ModTime().UnixNano()))
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}
