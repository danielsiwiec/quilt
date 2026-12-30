package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"kavita/internal/catalog"
)

// Keep application credentials separate from OPDS URLs. The management
// endpoints belong to the private web UI and are never part of /api/v1/.
type authorizedApp struct{}

type appKey struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Download bool   `json:"download"`
	Progress bool   `json:"progress"`
	Created  int64  `json:"created"`
	LastUsed int64  `json:"lastUsed"`
}

func validLabel(s string) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= 60 && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (s *Server) listKeys(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.QueryContext(r.Context(), "SELECT id,name,download,progress,created,last_used FROM api_keys ORDER BY created DESC,rowid DESC")
	if err != nil {
		result(w, err)
		return
	}
	defer rows.Close()
	keys := []appKey{}
	for rows.Next() {
		var k appKey
		if err = rows.Scan(&k.ID, &k.Name, &k.Download, &k.Progress, &k.Created, &k.LastUsed); err != nil {
			result(w, err)
			return
		}
		keys = append(keys, k)
	}
	if err = rows.Err(); err != nil {
		result(w, err)
		return
	}
	jsonResponse(w, keys)
}

func (s *Server) createKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name               string
		Download, Progress bool
	}
	if !decode(w, r, &in) {
		return
	}
	k := appKey{Name: strings.TrimSpace(in.Name), Download: in.Download, Progress: in.Progress}
	if !validLabel(k.Name) {
		result(w, ErrInvalid)
		return
	}
	k.ID, k.Created, k.LastUsed = rand.Text(), time.Now().Unix(), 0
	token := "quilt_" + rand.Text()
	digest := sha256.Sum256([]byte(token))
	_, err := s.db.ExecContext(r.Context(), "INSERT INTO api_keys(id,name,digest,download,progress,created) VALUES(?,?,?,?,?,?)", k.ID, k.Name, digest[:], k.Download, k.Progress, k.Created)
	if err != nil {
		result(w, err)
		return
	}
	jsonResponse(w, map[string]any{"key": k, "token": token})
}

func (s *Server) deleteKey(w http.ResponseWriter, r *http.Request) {
	var id string
	err := s.db.QueryRowContext(r.Context(), "DELETE FROM api_keys WHERE id=? RETURNING id", r.PathValue("id")).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrMissing
	}
	result(w, err)
}

func (s *Server) registerKeys(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings/keys", s.listKeys)
	mux.HandleFunc("POST /api/settings/keys", s.createKey)
	mux.HandleFunc("DELETE /api/settings/keys/{id}", s.deleteKey)
	api := http.NewServeMux()
	api.HandleFunc("GET /library", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, map[string]any{"items": s.Items()})
	})
	api.HandleFunc("GET /items/{id}", func(w http.ResponseWriter, r *http.Request) {
		b, found := s.get(r.PathValue("id"))
		if !found {
			result(w, ErrMissing)
			return
		}
		jsonResponse(w, b)
	})
	api.HandleFunc("GET /items/{id}/cover", func(w http.ResponseWriter, r *http.Request) {
		s.ServeCover(w, r, r.PathValue("id"))
	})
	api.HandleFunc("GET /items/{id}/file", func(w http.ResponseWriter, r *http.Request) {
		if !r.Context().Value(authorizedApp{}).(appKey).Download {
			http.Error(w, "Download permission required", http.StatusForbidden)
			return
		}
		s.ServeFile(w, r, r.PathValue("id"))
	})
	api.HandleFunc("GET /items/{id}/progress", func(w http.ResponseWriter, r *http.Request) {
		b, found := s.get(r.PathValue("id"))
		if !found {
			result(w, ErrMissing)
			return
		}
		jsonResponse(w, b.State.Progress)
	})
	api.HandleFunc("PUT /items/{id}/progress", func(w http.ResponseWriter, r *http.Request) {
		if !r.Context().Value(authorizedApp{}).(appKey).Progress {
			http.Error(w, "Progress permission required", http.StatusForbidden)
			return
		}
		var in struct {
			Page            *int     `json:"page"`
			Fraction        *float64 `json:"fraction"`
			Location, XPath string
			Updated         int64
		}
		if !decode(w, r, &in) {
			return
		}
		if in.Page == nil || in.Fraction == nil {
			result(w, ErrInvalid)
			return
		}
		b, ok := s.get(r.PathValue("id"))
		if !ok {
			result(w, ErrMissing)
			return
		}
		if b.Pages > 0 && *in.Page > b.Pages || *in.Page == 0 && *in.Fraction != 0 {
			result(w, ErrInvalid)
			return
		}
		result(w, s.UpdateProgress(b.ID, catalog.Progress{Page: *in.Page, Fraction: *in.Fraction, Location: in.Location, XPath: in.XPath, Updated: in.Updated}))
	})
	endpoints := http.StripPrefix("/api/v1", api)
	authorize := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Vary", "Authorization")
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		deny := func() {
			w.Header().Set("WWW-Authenticate", `Bearer realm="Quilt"`)
			http.Error(w, "A valid API key is required", http.StatusUnauthorized)
		}
		// Keys issued before the rename remain valid with their original prefix.
		if !strings.EqualFold(scheme, "Bearer") || !(strings.HasPrefix(token, "quilt_") || strings.HasPrefix(token, "dog_")) {
			deny()
			return
		}
		digest := sha256.Sum256([]byte(token))
		var k appKey
		err := s.db.QueryRowContext(r.Context(), "SELECT id,download,progress,last_used FROM api_keys WHERE digest=?", digest[:]).Scan(&k.ID, &k.Download, &k.Progress, &k.LastUsed)
		if errors.Is(err, sql.ErrNoRows) {
			deny()
			return
		}
		if err != nil {
			result(w, err)
			return
		}
		if time.Now().Unix()-k.LastUsed >= 60 {
			_, _ = s.db.ExecContext(r.Context(), "UPDATE api_keys SET last_used=unixepoch() WHERE id=? AND last_used=?", k.ID, k.LastUsed)
		}
		endpoints.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), authorizedApp{}, k)))
	}
	mux.HandleFunc("GET /api/v1/", authorize)
	mux.HandleFunc("PUT /api/v1/", authorize)
}
