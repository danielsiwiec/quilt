// Package server owns the private reading state. The source catalog is always read-only.
package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
	"golang.org/x/sync/singleflight"
	"kavita/internal/catalog"
	"kavita/internal/devices"
	"kavita/internal/hardcover"
	"kavita/internal/metadata"
)

type Config struct {
	Catalog                          catalog.Config
	Data, Web, DeviceKey, MailConfig string
	DeviceOrigin                     string
	ImportReaders, PrimaryProgress   bool
	HardcoverTags                    bool
	HardcoverToken                   string
}

type Server struct {
	unreadableEPUBs []string
	sending         sync.Mutex
	goodreads       sync.Mutex
	config          Config
	db              *sql.DB
	mu              sync.RWMutex
	scan            sync.Mutex
	base            []catalog.Item
	baseGenres      []string
	prefs           metadata.Preferences
	cache           metadata.Cache
	lookups         lookups
	imports         context.Context
	cancelImports   context.CancelFunc
	items           []catalog.Item
	index           map[string]int
	chapters        map[int]int
	deviceIndex     map[string]int
	genres          []string
	notes           map[string]catalog.Note
	payload         *representation
	changes         chan struct{}
	media           singleflight.Group
	workers         chan struct{}
	tags            hardcover.Tags
	refreshMetadata chan struct{}
	hc              hardcoverState
}
type representation struct {
	raw, compressed []byte
	etag            string
}

func Open(cfg Config) (*Server, error) {
	if err := os.MkdirAll(filepath.Join(cfg.Data, "covers"), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", filepath.Join(cfg.Data, "reader.db")+"?_busy_timeout=5000&_journal_mode=WAL&_synchronous=NORMAL")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	_, err = db.Exec(`
 CREATE TABLE IF NOT EXISTS catalog_import (
    id INTEGER PRIMARY KEY CHECK (id=1), created INTEGER NOT NULL, notes BLOB NOT NULL, genres BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS first_seen (id TEXT PRIMARY KEY, added INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS catalog_records (id TEXT PRIMARY KEY, body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS api_keys (
    id TEXT PRIMARY KEY, name TEXT NOT NULL, digest BLOB UNIQUE NOT NULL,
    download INTEGER NOT NULL, progress INTEGER NOT NULL, created INTEGER NOT NULL, last_used INTEGER NOT NULL DEFAULT 0);
 CREATE TABLE IF NOT EXISTS recipients (
    id TEXT PRIMARY KEY, name TEXT NOT NULL, platform TEXT NOT NULL, address TEXT UNIQUE COLLATE NOCASE NOT NULL);
 CREATE TABLE IF NOT EXISTS hidden_recipients (id TEXT PRIMARY KEY);
 CREATE TABLE IF NOT EXISTS reading (id TEXT PRIMARY KEY, wanted INTEGER, progress TEXT);
 CREATE TABLE IF NOT EXISTS notes (id TEXT PRIMARY KEY, body TEXT);
 CREATE TABLE IF NOT EXISTS mail_history (
    id TEXT PRIMARY KEY, device TEXT NOT NULL, items TEXT NOT NULL, status TEXT NOT NULL, created INTEGER NOT NULL);
 `)
	// Running the importer beside a live server must not touch in-flight mail.
	if err == nil && cfg.Catalog.Legacy == "" {
		_, err = db.Exec("UPDATE mail_history SET status='unknown' WHERE status='sending'")
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	s := &Server{config: cfg, db: db, changes: make(chan struct{}), workers: make(chan struct{}, 3), refreshMetadata: make(chan struct{}, 1)}
	s.hc.exports = newExportQueue()
	s.tags, err = hardcover.CachedTags(context.Background(), db)
	if err != nil {
		db.Close()
		return nil, err
	}
	if s.prefs, err = metadata.LoadPreferences(context.Background(), db); err != nil {
		db.Close()
		return nil, err
	}
	if s.cache, err = metadata.Read(context.Background(), db); err != nil {
		db.Close()
		return nil, err
	}
	s.lookups = newLookups()
	s.imports, s.cancelImports = context.WithCancel(context.Background())
	return s, nil
}

func (s *Server) Close() error {
	s.mu.Lock()
	s.cancelImports()
	s.mu.Unlock()
	return s.db.Close()
}

var ErrScanning = errors.New("scan already in progress")
var ErrMissing = errors.New("item not found")
var ErrStale = errors.New("newer position already saved")
var ErrInvalid = errors.New("invalid data")

// A scan runs without blocking readers. Apply overrides just before swapping the
// index, so changes made during a scan cannot disappear.
func (s *Server) Scan(ctx context.Context) error {
	if !s.scan.TryLock() {
		return ErrScanning
	}
	defer s.scan.Unlock()
	start := time.Now()
	saved, err := s.storedLibrary(ctx)
	if err != nil {
		return err
	}
	lib, err := catalog.Scan(ctx, s.config.Catalog, s.Items(), saved)
	if err != nil {
		return err
	}
	if s.config.DeviceKey != "" {
		for i := range lib.Items {
			item := &lib.Items[i]
			if item.Hash == "" && item.File != "" {
				item.Hash, _ = devices.Hash(item.File)
			}
		}
	}
	if err = s.rememberAdditions(ctx, lib.Items); err != nil {
		return err
	}
	if err = s.publish(lib); err != nil {
		return err
	}
	select {
	case s.refreshMetadata <- struct{}{}:
	default:
	}
	log.Printf("indexed %d items in %v", len(lib.Items), time.Since(start).Round(time.Millisecond))
	return nil
}

func (s *Server) publish(lib catalog.Library) error {
	index := make(map[string]int, len(lib.Items))
	chapters := make(map[int]int)
	notes := make(map[string]catalog.Note)
	for i, b := range lib.Items {
		if _, ok := index[b.ID]; ok || b.ID == "" {
			return fmt.Errorf("duplicate or empty item id: %q", b.ID)
		}
		index[b.ID] = i
		if chapter := b.Legacy.Chapter; chapter > 0 {
			// Never guess when an old chapter still identifies two files.
			if _, duplicate := chapters[chapter]; duplicate {
				chapters[chapter] = -1
			} else {
				chapters[chapter] = i
			}
		}
		if b.Genres == nil {
			lib.Items[i].Genres = []string{}
		}
	}
	for _, n := range lib.Notes {
		if _, ok := index[n.ItemID]; ok {
			notes[n.ID] = n
		}
	}
	var deviceIndex map[string]int
	if s.config.DeviceKey != "" {
		deviceIndex = devices.Index(lib.Items)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	seeded, err := s.progressSeeded()
	if err != nil {
		return err
	}
	if seeded {
		for i := range lib.Items {
			lib.Items[i].State.Progress = catalog.Progress{}
		}
	}
	rows, err := s.db.Query("SELECT id,wanted,progress FROM reading")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var wanted sql.NullBool
		var progress []byte
		if err = rows.Scan(&id, &wanted, &progress); err != nil {
			return err
		}
		i, ok := index[id]
		if !ok {
			continue
		}
		state := &lib.Items[i].State
		if wanted.Valid {
			state.Wanted = wanted.Bool
		}
		if progress != nil {
			var p catalog.Progress
			if err = json.Unmarshal(progress, &p); err != nil {
				return err
			}
			if p.Updated >= state.Progress.Updated {
				state.Progress = p
			}
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows, err = s.db.Query("SELECT id,body FROM notes")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var body []byte
		if err = rows.Scan(&id, &body); err != nil {
			return err
		}
		if body == nil {
			delete(notes, id)
			continue
		}
		var n catalog.Note
		if err = json.Unmarshal(body, &n); err != nil {
			return err
		}
		if _, ok := index[n.ItemID]; ok {
			notes[id] = n
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if s.config.PrimaryProgress && !seeded {
		if err := s.seedProgress(lib.Items); err != nil {
			return err
		}
	}
	// A previously unavailable book may have unsent changes on disk.
	// Reconcile only when an eligible book returns, never on a routine scan.
	if q := s.hc.exports; q.progress.Load() {
		for i := range lib.Items {
			b := &lib.Items[i]
			if b.Kind != "book" || b.HardcoverID <= 0 {
				continue
			}
			if old, ok := s.index[b.ID]; !ok || s.items[old].HardcoverID != b.HardcoverID {
				signalExport(q.activity)
				break
			}
		}
	}
	s.unreadableEPUBs = lib.UnreadableEPUBs
	s.chapters = chapters
	s.deviceIndex = deviceIndex
	s.base, s.baseGenres = lib.Items, lib.Genres
	s.items, s.index, s.notes = nil, index, notes
	s.applyMetadata()
	return nil
}
func (s *Server) Items() []catalog.Item {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.items)
}
func (s *Server) DeviceItem(reference string) (catalog.Item, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	i, ok := s.deviceIndex[reference]
	if !ok || i < 0 {
		return catalog.Item{}, false
	}
	return s.items[i], true
}
func (s *Server) get(id string) (catalog.Item, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	i, ok := s.index[id]
	if !ok {
		return catalog.Item{}, false
	}
	return s.items[i], true
}
func (s *Server) Notes() []catalog.Note {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.allNotes()
}
func (s *Server) allNotes() []catalog.Note {
	result := make([]catalog.Note, 0, len(s.notes))
	for _, n := range s.notes {
		result = append(result, n)
	}
	slices.SortFunc(result, func(a, b catalog.Note) int { return strings.Compare(a.ID, b.ID) })
	return result
}
func (s *Server) representation() *representation {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.payload == nil {
		raw, _ := json.Marshal(map[string]any{"items": s.items, "notes": s.allNotes(), "genres": s.genres, "unreadableEPUBs": s.unreadableEPUBs})
		var buf bytes.Buffer
		z, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
		z.Write(raw)
		z.Close()
		s.payload = &representation{raw, buf.Bytes(), fmt.Sprintf(`W/"%x"`, sha256.Sum256(raw))}
	}
	return s.payload
}
func (s *Server) UpdateProgress(id string, p catalog.Progress) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.index[id]
	if !ok {
		return ErrMissing
	}
	if p.Fraction < 0 || p.Fraction > 1 || math.IsNaN(p.Fraction) || p.Page < 0 || p.Page > 1000000 || len(p.Location)+len(p.XPath) > 16384 || len(p.KoboSpan) > 1024 {
		return ErrInvalid
	}
	now := time.Now().Unix()
	if p.Updated <= 0 || p.Updated > now {
		p.Updated = now
	}
	if p.Updated < s.items[i].State.Progress.Updated {
		return ErrStale
	}
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if _, err = s.db.Exec("INSERT INTO reading(id,progress) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET progress=excluded.progress", id, string(body)); err != nil {
		return err
	}
	s.items[i].State.Progress = p
	s.payload = nil
	s.hc.exports.progressSaved(s.items[i])
	return nil
}
func (s *Server) want(id string, wanted bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.index[id]
	if !ok {
		return ErrMissing
	}
	_, err := s.db.Exec("INSERT INTO reading(id,wanted) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET wanted=excluded.wanted", id, wanted)
	if err != nil {
		return err
	}
	s.items[i].State.Wanted = wanted
	s.payload = nil
	return nil
}
func (s *Server) AddNote(n catalog.Note) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.index[n.ItemID]
	if !ok {
		return ErrMissing
	}
	if n.ID == "" || len(n.ID) > 256 || n.Page < 0 || (n.Text == "" && n.Comment == "") || len(n.Text)+len(n.Comment)+len(n.Location) > 128*1024 {
		return ErrInvalid
	}
	if current, ok := s.notes[n.ID]; ok && current.ItemID != n.ItemID {
		return ErrInvalid
	}
	if n.Updated <= 0 {
		n.Updated = time.Now().Unix()
	}
	body, err := json.Marshal(n)
	if err != nil {
		return err
	}
	if _, err = s.db.Exec("INSERT OR REPLACE INTO notes(id,body) VALUES(?,?)", n.ID, string(body)); err != nil {
		return err
	}
	s.notes[n.ID] = n
	s.payload = nil
	if strings.TrimSpace(n.Text) != "" && s.hc.exports.highlights.Load() {
		s.hc.exports.notify(s.items[i])
	}
	return nil
}
func (s *Server) DeleteNote(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.notes[id]; !ok {
		return nil
	}
	// A tombstone also hides imported notes after future scans.
	if _, err := s.db.Exec("INSERT OR REPLACE INTO notes(id,body) VALUES(?,NULL)", id); err != nil {
		return err
	}
	delete(s.notes, id)
	s.payload = nil
	return nil
}

func (s *Server) Genres() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.genres)
}
