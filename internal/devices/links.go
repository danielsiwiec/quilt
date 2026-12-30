package devices

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// A paired reader gets a separate, individually revocable key. Only the
// creation response contains its URL. Neither the settings list nor a database
// backup can be used to recover the key or the operator's configured key.
type link struct {
	Imported bool   `json:"imported,omitempty"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Created  int64  `json:"created"`
}

func linked(db *sql.DB, key string) bool {
	sum := sha256.Sum256([]byte(key))
	var id string
	return db.QueryRow("SELECT id FROM device_links WHERE digest=?", sum[:]).Scan(&id) == nil
}

func (s *server) listLinks(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	rows, err := s.db.QueryContext(r.Context(), "SELECT id,name,created FROM device_links ORDER BY created DESC, id")
	if err != nil {
		http.Error(w, "Cannot list readers", 500)
		return
	}
	defer rows.Close()
	links := []link{}
	for rows.Next() {
		var l link
		if err := rows.Scan(&l.ID, &l.Name, &l.Created); err != nil {
			http.Error(w, "Cannot list readers", 500)
			return
		}
		l.Imported = strings.HasPrefix(l.ID, "kavita-")
		links = append(links, l)
	}
	if rows.Err() != nil {
		http.Error(w, "Cannot list readers", 500)
		return
	}
	writeJSON(w, map[string]any{"enabled": true, "readers": links, "publicOrigin": s.publicOrigin})
}

func (s *server) addLink(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	var input struct{ Name string }
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		http.Error(w, "Expected JSON", http.StatusUnsupportedMediaType)
		return
	}
	if !decode(w, r, 1024, &input) {
		return
	}
	name := strings.TrimSpace(input.Name)
	if name == "" || utf8.RuneCountInString(name) > 60 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		http.Error(w, "Invalid reader name", http.StatusBadRequest)
		return
	}
	var buf [32]byte
	rand.Read(buf[:])
	key := hex.EncodeToString(buf[:16])
	access := link{ID: hex.EncodeToString(buf[16:]), Name: name, Created: time.Now().Unix()}
	sum := sha256.Sum256([]byte(key))
	_, err := s.db.ExecContext(r.Context(), "INSERT INTO device_links(id, name, digest, created) VALUES(?,?,?,?)",
		access.ID, name, sum[:], access.Created)
	if err != nil {
		http.Error(w, "Cannot add reader", 500)
		return
	}
	writeJSON(w, map[string]any{"reader": access, "path": "/api/opds/" + key, "publicOrigin": s.publicOrigin})
}

func (s *server) removeLink(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	var id string
	err := s.db.QueryRowContext(r.Context(), "DELETE FROM device_links WHERE id=? RETURNING id", r.PathValue("id")).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		http.NotFound(w, r)
	case err != nil:
		http.Error(w, "Cannot remove reader", 500)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
