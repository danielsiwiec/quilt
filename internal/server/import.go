package server

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"

	"kavita/internal/catalog"
	"kavita/internal/devices"
	"kavita/internal/hardcover"
)

// Preserve the private identifiers needed by existing readers. Item's HTTP
// representation deliberately excludes them and the absolute filesystem paths.
type catalogRecord struct {
	Book        catalog.Item
	Identifiers catalog.LegacyIDs
	HardcoverID int
	Hash        string
	Artwork     bool
}

// Imported annotations are a baseline, separate from the edited notes and
// tombstones table. In particular they are never queued for remote export.
func (s *Server) storedLibrary(ctx context.Context) (catalog.Library, error) {
	var lib catalog.Library
	var notes, genres []byte
	err := s.db.QueryRowContext(ctx, "SELECT notes,genres FROM catalog_import WHERE id=1").Scan(&notes, &genres)
	if errors.Is(err, sql.ErrNoRows) {
		return lib, nil
	}
	if err != nil {
		return lib, err
	}
	if err = json.Unmarshal(notes, &lib.Notes); err != nil {
		return lib, err
	}
	if err = json.Unmarshal(genres, &lib.Genres); err != nil {
		return lib, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id,body FROM catalog_records")
	if err != nil {
		return lib, err
	}
	defer rows.Close()
	for rows.Next() {
		var rec catalogRecord
		var body []byte
		var id string
		if err = rows.Scan(&id, &body); err != nil {
			return lib, err
		}
		if err = json.Unmarshal(body, &rec); err != nil {
			return lib, err
		}
		if !validRecordID(id) || rec.Book.ID != id {
			return lib, errors.New("invalid library record")
		}
		b := rec.Book
		b.Legacy, b.Hash, b.HardcoverID = rec.Identifiers, rec.Hash, rec.HardcoverID
		if rec.Artwork {
			b.Cover = filepath.Join(s.config.Data, "artwork", id)
		}
		lib.Items = append(lib.Items, b)
	}
	return lib, rows.Err()
}

func validRecordID(id string) bool {
	_, err := hex.DecodeString(id)
	return len(id) == 32 && err == nil
}

// Called by the explicit --import-kavita command, never by the server.
func (s *Server) ImportKavita(ctx context.Context) error {
	var done bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM catalog_import)").Scan(&done); err != nil {
		return err
	}
	if done {
		return errors.New("the catalog has already been imported")
	}
	cfg := s.config
	if cfg.Catalog.Legacy == "" {
		return errors.New("a read-only source mount is required for import")
	}
	lib, err := catalog.Load(ctx, cfg.Catalog, nil)
	if err != nil {
		return err
	}
	if len(lib.Items) == 0 {
		return errors.New("refusing to import an empty library")
	}
	if cfg.ImportReaders {
		if err = devices.ImportReaders(s.db, cfg.Catalog); err != nil {
			return err
		}
	}
	if cfg.HardcoverTags && cfg.HardcoverToken == "" {
		path := filepath.Join(cfg.Data, "hardcover.json")
		if _, err = os.Stat(path); errors.Is(err, os.ErrNotExist) {
			token, shelf, err := hardcover.ImportConnection(ctx, cfg.Catalog.Legacy)
			if err != nil {
				return err
			}
			account, err := hardcover.Verify(ctx, token)
			if err != nil {
				return err
			}
			// Setting up read access never enables posting reading activity.
			if err = s.saveHardcover(hardcoverOptions{Token: token, Account: account, Auto: true, Shelf: shelf}); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
	}
	var targets []mailTarget
	if cfg.MailConfig == "legacy" {
		targets, err = s.importMail(ctx)
		if err != nil {
			return err
		}
	}
	return s.storeImport(ctx, lib, targets)
}

func (s *Server) importMail(ctx context.Context) ([]mailTarget, error) {
	var cfg mailSettings
	if err := cfg.readLegacy(ctx, s.config.Catalog); err != nil {
		return nil, err
	}
	// Keep any hidden destinations available for Restore. Promote visible
	// ones to editable records with the same opaque ID and delivery history.
	original := append([]mailTarget(nil), cfg.Devices...)
	normalized, err := s.normalizeMail(ctx, cfg)
	if err != nil {
		return nil, err
	}
	cfg.Devices = nil
	for _, target := range original {
		for _, hidden := range normalized.hidden {
			if target.Address != "" && target.preview().ID == hidden.ID {
				cfg.Devices = append(cfg.Devices, target)
				break
			}
		}
	}
	path := filepath.Join(s.config.Data, "mail.json")
	if _, err = os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err = writePrivateJSON(path, cfg); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	return normalized.Devices, nil
}

func (s *Server) storeImport(ctx context.Context, lib catalog.Library, targets []mailTarget) error {
	dir := filepath.Join(s.config.Data, "artwork")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	seeded, err := s.progressSeeded()
	if err != nil {
		return err
	}
	records := make(map[string][]byte, len(lib.Items))
	var artwork int
	for _, b := range lib.Items {
		if err = ctx.Err(); err != nil {
			return err
		}
		if !validRecordID(b.ID) || records[b.ID] != nil {
			return errors.New("invalid or duplicate catalog record")
		}
		// Do not resurrect a legacy position if this library has already
		// switched to managing its own progress.
		if seeded {
			b.State.Progress = catalog.Progress{}
		}
		rec := catalogRecord{Book: b, Identifiers: b.Legacy, HardcoverID: b.HardcoverID, Hash: b.Hash}
		if b.Cover != "" {
			if err = copyArtwork(b.Cover, filepath.Join(dir, b.ID)); err != nil {
				return fmt.Errorf("import artwork for %s: %w", b.ID, err)
			}
			rec.Artwork = true
			artwork++
		}
		if records[b.ID], err = json.Marshal(rec); err != nil {
			return err
		}
	}
	notes, err := json.Marshal(lib.Notes)
	if err != nil {
		return err
	}
	genres, err := json.Marshal(lib.Genres)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "INSERT INTO catalog_import(id,created,notes,genres) VALUES(1,unixepoch(),?,?)", notes, genres); err != nil {
		return err
	}
	for id, body := range records {
		if _, err = tx.ExecContext(ctx, "INSERT INTO catalog_records(id,body) VALUES(?,?)", id, body); err != nil {
			return err
		}
	}
	for _, target := range targets {
		if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO recipients(id,name,platform,address) VALUES(?,?,?,?)`, target.preview().ID, target.Name, target.Platform, target.Address); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	log.Printf("Imported %d titles, %d covers, %d annotations and %d email destinations", len(lib.Items), artwork, len(lib.Notes), len(targets))
	return nil
}

func copyArtwork(src, dest string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxPage {
		return errors.New("invalid image file")
	}
	return atomicWrite(dest, func(out *os.File) error {
		if _, err := io.CopyN(out, f, info.Size()); err != nil {
			return err
		}
		return os.Chtimes(out.Name(), info.ModTime(), info.ModTime())
	})
}

func writePrivateJSON(path string, v any) error {
	return atomicWrite(path, func(f *os.File) error { return json.NewEncoder(f).Encode(v) })
}
func atomicWrite(path string, write func(*os.File) error) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".quilt-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = write(tmp)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}
