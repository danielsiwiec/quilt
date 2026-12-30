// Package devices exposes a key-scoped OPDS catalog and KOReader sync for a
// personal library. Device URLs are credentials and must stay out of logs.
package devices

import (
	"crypto/subtle"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"kavita/internal/catalog"
)

type Library interface {
	Items() []catalog.Item
	DeviceItem(reference string) (catalog.Item, bool)
	Genres() []string
	UpdateProgress(id string, p catalog.Progress) error
	Notes() []catalog.Note
	AddNote(n catalog.Note) error
	DeleteNote(id string) error
	ServeFile(w http.ResponseWriter, r *http.Request, id string)
	ServeCover(w http.ResponseWriter, r *http.Request, id string)
}

type server struct {
	lib          Library
	db           *sql.DB
	deviceID     string
	publicOrigin string
	syncMu       sync.Mutex
}

// Match AuthKeyHelper.IsValidAuthKey in Kavita, including the pre-0.8.9
// canonical GUID. Arbitrary punctuation and longer path segments are invalid.
var keyFormat = regexp.MustCompile(`^(?:[A-Za-z0-9]{8,32}|[0-9A-Fa-f]{8}-(?:[0-9A-Fa-f]{4}-){3}[0-9A-Fa-f]{12})$`)

type Config struct {
	Key          string
	PublicOrigin string
}

// Register mounts device endpoints on both listeners. Management endpoints are
// installed on the trusted site only. Both share a single lock for note deltas.
func Register(web, restricted *http.ServeMux, db *sql.DB, cfg Config, library Library) error {
	if !keyFormat.MatchString(cfg.Key) {
		return errors.New("device key must be 8–32 letters or digits or a canonical UUID")
	}
	if cfg.PublicOrigin != "" {
		u, err := url.Parse(cfg.PublicOrigin)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || cfg.PublicOrigin != "https://"+u.Host {
			return errors.New("public device origin must be an HTTPS origin without a path")
		}
	}
	s := &server{lib: library, db: db, publicOrigin: cfg.PublicOrigin}
	// KOReader needs a stable device identifier even after an access key rotation.
	if err := initDevices(db); err != nil {
		return err
	}
	if err := db.QueryRow("SELECT name FROM device_identity WHERE id = 1").Scan(&s.deviceID); err != nil {
		return err
	}

	// Pairing belongs to the private web app. The device proxy must never
	// forward /api/readers or any other management endpoint.
	web.HandleFunc("GET /api/readers", s.listLinks)
	web.HandleFunc("POST /api/readers", s.addLink)
	web.HandleFunc("DELETE /api/readers/{id}", s.removeLink)
	handle := func(pattern string, fn http.HandlerFunc) {
		guarded := func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			provided := r.PathValue("key")
			if !authorized(db, cfg.Key, provided) {
				http.NotFound(w, r)
				return
			}
			fn(w, r)
		}
		for _, mux := range []*http.ServeMux{web, restricted} {
			mux.HandleFunc(pattern, guarded)
			// Accept the published OpenAPI spelling and common case variants.
			if strings.Contains(pattern, "/opds/") {
				mux.HandleFunc(strings.Replace(pattern, "/opds/", "/Opds/", 1), guarded)
				mux.HandleFunc(strings.Replace(pattern, "/opds/", "/OPDS/", 1), guarded)
			} else {
				mux.HandleFunc(strings.Replace(pattern, "/koreader/", "/Koreader/", 1), guarded)
				mux.HandleFunc(strings.Replace(pattern, "/koreader/", "/KOReader/", 1), guarded)
			}
		}
	}
	// The address shown in Settings works for both KOReader plugins. Keep
	// Kavita's original dedicated sync URL for existing integrations as well.
	for _, base := range []string{"/api/koreader/{key}", "/api/opds/{key}"} {
		handle("GET "+base+"/users/auth", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, map[string]string{"username": "Quilt"})
		})
		handle("GET "+base+"/syncs/progress/{document}", s.getProgress)
		handle("PUT "+base+"/syncs/progress", s.saveProgress)
		handle("PUT "+base+"/syncs/highlights", s.saveHighlights)
	}

	handle("GET /api/opds/{key}", s.feed)
	handle("GET /api/opds/{key}/{$}", s.feed)
	handle("POST /api/opds/{key}", s.feed)
	handle("POST /api/opds/{key}/{$}", s.feed)
	handle("GET /api/opds/{key}/search", searchDescription)
	handle("GET /api/opds/{key}/{shelf}", s.feed)
	handle("GET /api/opds/{key}/{shelf}/{section}", s.feed)
	handle("GET /api/opds/{key}/series/{section}/volume/{volume}", s.feed)
	// The optional reader proxy allowlists this path shape. The three numbers together
	// identify a single file or a preexisting Kavita chapter.
	const itemPath = "GET /api/opds/{key}/series/{a}/volume/{b}/chapter/{c}"
	handle(itemPath, s.serveItem)
	handle(itemPath+"/download/{filename}", s.serveItem)
	return nil
}

// GuardProgress is for API-key clients on the old LAN address. Unlike the
// private site's routes, the device listener always requires a credential.
func GuardProgress(db *sql.DB, key string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		keys := r.Header.Values("X-Api-Key")
		for name, values := range r.URL.Query() {
			if strings.EqualFold(name, "apiKey") {
				keys = append(keys, values...)
			}
		}
		if len(keys) == 0 || !authorized(db, key, keys[0]) {
			http.Error(w, "Reader key required", http.StatusUnauthorized)
			return
		}
		for _, other := range keys[1:] {
			if other != keys[0] {
				http.Error(w, "Conflicting reader keys", http.StatusUnauthorized)
				return
			}
		}
		next(w, r)
	}
}

func authorized(db *sql.DB, configured, provided string) bool {
	if !keyFormat.MatchString(provided) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(provided), []byte(configured)) == 1 || linked(db, provided)
}

func initDevices(db *sql.DB) error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS device_identity (
        id INTEGER PRIMARY KEY CHECK(id = 1), name TEXT NOT NULL
    ); INSERT OR IGNORE INTO device_identity VALUES (1, hex(randomblob(16)));
    CREATE TABLE IF NOT EXISTS device_links (
        id TEXT PRIMARY KEY, name TEXT NOT NULL, digest BLOB NOT NULL UNIQUE, created INTEGER NOT NULL
    )`)
	return err
}
