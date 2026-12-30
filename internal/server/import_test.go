package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kavita/internal/catalog"
)

func TestStandaloneImport(t *testing.T) {
	ctx := t.Context()
	media, old := t.TempDir(), t.TempDir()
	file := filepath.Join(media, "Tea.pdf")
	cover := filepath.Join(old, "cover.jpg")
	if err := os.WriteFile(file, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cover, []byte("image"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{Data: t.TempDir(), Catalog: catalog.Config{Books: media}, PrimaryProgress: true, DeviceKey: "reader123"}
	lib, err := catalog.Scan(ctx, cfg.Catalog, nil, catalog.Library{})
	if err != nil || len(lib.Items) != 1 {
		t.Fatal("read media", err)
	}
	book := &lib.Items[0]
	book.Pages = 8
	book.Cover = cover
	book.Title = "A cup of tea"
	book.Hardcover = "cup-of-tea"
	book.HardcoverID = 56
	book.Hash = "c8bbbd6759b3939116dc9f020dca32fe"
	book.Legacy = catalog.LegacyIDs{Chapter: 123, Series: 22, Volume: 42, Library: 5}
	book.State.Wanted = true
	book.State.Progress = catalog.Progress{Page: 4, Fraction: .5, Updated: 90}
	lib.Notes = []catalog.Note{{ID: "old", ItemID: book.ID, Text: "hello"}}
	lib.Genres = []string{"Cooking"}
	s, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.storeImport(ctx, lib, nil); err != nil {
		t.Fatal(err)
	}
	if err = s.ImportKavita(ctx); err == nil || !strings.Contains(err.Error(), "already") {
		t.Error("duplicate import accepted")
	}
	var raw string
	if err = s.db.QueryRow("SELECT body FROM catalog_records").Scan(&raw); err != nil || strings.Contains(raw, old) || strings.Contains(raw, media) {
		t.Error("absolute source path persisted")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(cover); err != nil {
		t.Fatal(err)
	}
	s, err = Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	b, ok := s.DeviceItem(book.Hash)
	if !ok || b.Title != book.Title || b.Legacy != book.Legacy || b.HardcoverID != 56 || !b.State.Wanted || b.State.Progress.Page != 4 || len(s.Notes()) != 1 || len(s.Genres()) != 1 {
		t.Errorf("incomplete restoration %+v", b)
	}
	if img, err := source(b); err != nil || string(img) != "image" {
		t.Error("cover not independent")
	}
	if err = s.DeleteNote("old"); err != nil {
		t.Fatal(err)
	}
	if err = s.UpdateProgress(book.ID, catalog.Progress{Updated: 140}); err != nil {
		t.Fatal(err)
	}
	if err = s.want(book.ID, false); err != nil {
		t.Fatal(err)
	}
	if err = s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if s.Items()[0].State.Wanted || s.Items()[0].State.Progress.Page != 0 || len(s.Notes()) != 0 {
		t.Error("scan revived historical state")
	}
	if err = os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err = s.Scan(ctx); err != nil || len(s.Items()) > 0 {
		t.Error("preserved stale or deleted file", err)
	}
}
