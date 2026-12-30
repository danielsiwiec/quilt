package catalog

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}

func archive(t *testing.T, path string, content map[string]string) {
	t.Helper()
	write(t, path, "")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for name, text := range content {
		part, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = part.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func byTitle(t *testing.T, lib Library, title string) Item {
	t.Helper()
	for _, item := range lib.Items {
		if item.Title == title {
			return item
		}
	}
	t.Fatalf("missing %q from %v", title, lib.Items)
	return Item{}
}

func TestScanAndRescan(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // pdfinfo is optional
	dir := t.TempDir()
	cfg := Config{Books: filepath.Join(dir, "books"), Comics: filepath.Join(dir, "comics"), Magazines: filepath.Join(dir, "magazines")}
	first := filepath.Join(cfg.Books, "A. Writer", "One (1)", "book.epub")
	archive(t, first, map[string]string{
		"META-INF/container.xml": `<container><rootfiles><rootfile full-path="OEBPS/content.opf"/></rootfiles></container>`,
		"OEBPS/content.opf": `<package><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
        <dc:title>First</dc:title><dc:creator>A. Writer</dc:creator><dc:date>2023-03-01</dc:date>
        <dc:subject>History</dc:subject><dc:description>&lt;b&gt;An&lt;/b&gt; adventure</dc:description>
        <meta property="belongs-to-collection">History</meta><meta property="group-position">1</meta>
        </metadata><spine><itemref/><itemref/></spine></package>`,
	})
	second := filepath.Join(cfg.Books, "A. Writer", "Two (2)", "two.epub")
	write(t, filepath.Join(cfg.Books, "malformed.epub"), "not a zip archive")
	archive(t, second, map[string]string{
		"META-INF/container.xml": `<container><rootfiles><rootfile full-path="content.opf"/></rootfiles></container>`,
		"content.opf":            `<package><metadata><title>Embedded</title></metadata><spine><itemref/></spine></package>`,
	})
	sidecar := filepath.Join(filepath.Dir(second), "metadata.opf")
	opf := `<package><metadata><title>Second</title><creator>Another Author</creator>
        <identifier scheme="ISBN">9780123456789</identifier>
        <meta name="calibre:series" content="History"/><meta name="calibre:series_index" content="2.5"/>
        <meta name="calibre:rating" content="8"/></metadata></package>`
	write(t, sidecar, opf)
	write(t, filepath.Join(filepath.Dir(second), "cover.jpg"), "cover")
	write(t, filepath.Join(cfg.Books, ".caltrash", "discard.epub"), "hidden")
	write(t, filepath.Join(cfg.Books, "._hidden.epub"), "hidden")
	if err := os.Symlink(first, filepath.Join(cfg.Books, "link.epub")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(cfg.Magazines, "Weekly", "Weekly - 2026-08-02.pdf"), "invalid pdf")
	archive(t, filepath.Join(cfg.Comics, "Hero", "Hero #002.cbz"), map[string]string{
		"1.png": "first", "2.JPG": "second", "ComicInfo.xml": "text", "__MACOSX/cover.png": "hidden",
	})
	write(t, filepath.Join(cfg.Comics, "Hero", "Hero #003.cbr"), "comic")
	lib, err := Load(t.Context(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(lib.UnreadableEPUBs, []string{"malformed"}) {
		t.Fatalf("skipped files: %v", lib.UnreadableEPUBs)
	}
	if len(lib.Items) != 5 {
		t.Fatalf("items: %v", lib.Items)
	}
	one, two := byTitle(t, lib, "First"), byTitle(t, lib, "Second")
	if one.Series != "History" || one.Number != 1 || one.Pages != 2 || one.Year != 2023 || one.Summary != "An adventure" || len(one.Genres) != 0 {
		t.Fatalf("EPUB: %+v", one)
	}
	if two.Author != "Another Author" || two.ISBN != "9780123456789" || two.Number != 2.5 || two.Rating != 80 || two.Stars != 4 || two.Cover == "" {
		t.Fatalf("Calibre: %+v", two)
	}
	if i := byTitle(t, lib, "Hero #002"); i.Pages != 2 || i.Number != 2 || i.Format != "cbz" {
		t.Fatalf("CBZ: %+v", i)
	}
	if i := byTitle(t, lib, "Weekly - 2026-08-02"); i.Year != 2026 || i.Series != "Weekly" {
		t.Fatalf("issue: %+v", i)
	}

	write(t, sidecar, strings.Replace(opf, "Second", "Updated", 1))
	when := time.Now().Add(time.Hour)
	if err := os.Chtimes(sidecar, when, when); err != nil {
		t.Fatal(err)
	}
	for i := range lib.Items {
		lib.Items[i].Hash = "cached"
	}
	updated, err := Load(t.Context(), cfg, lib.Items)
	if err != nil {
		t.Fatal(err)
	}
	if first := byTitle(t, updated, "First"); first.scan != one.scan || first.Hash != "cached" {
		t.Fatal("unchanged metadata reloaded")
	}
	if byTitle(t, updated, "Updated").ID != two.ID {
		t.Fatal("sidecar update changed identity")
	}
	if err := os.Remove(second); err != nil {
		t.Fatal(err)
	}
	after, err := Load(t.Context(), cfg, updated.Items)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Items) != 4 || byTitle(t, after, "First").Series != "" {
		t.Fatal("removed title or singleton wrapper left behind")
	}
}

func TestIdentityAndPathSafety(t *testing.T) {
	if fromPath("comic", "Astérix/01.cbz").ID != fromPath("comic", "Aste\u0301rix/01.cbz").ID {
		t.Fatal("unicode normalization changed id")
	}
	for _, invalid := range []string{"../item.epub", "/item.epub", "docs/../item.epub", "docs\\..\\item.epub", "secret.db"} {
		if fromPath("book", invalid).ID != "" {
			t.Fatalf("accepted %q", invalid)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Load(ctx, Config{}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if _, err := Load(t.Context(), Config{Legacy: t.TempDir()}, nil); err == nil {
		t.Fatal("missing legacy database silently accepted")
	}
}

// Minimal rows from Kavita's schema. The series contains two distinct books,
// only the second of which is shelved on Hardcover.
const legacyFixture = `
CREATE TABLE MangaFile(Id,ChapterId,FilePath,Bytes,CreatedUtc,FileLastWriteTimeUtc,KoreaderHash,Pages);
CREATE TABLE Chapter(Id,VolumeId,TitleName,MinNumber,ReleaseDate,ISBN,Summary,CoverImageFileId);
CREATE TABLE Volume(Id,SeriesId,MinNumber);
CREATE TABLE Series(Id,Name,LibraryId);
CREATE TABLE FolderPath(LibraryId,Path);
CREATE TABLE SeriesMetadata(SeriesId,Summary);
CREATE TABLE ChapterPeople(ChapterId,PersonId,Role,OrderWeight);
CREATE TABLE Person(Id,Name);
CREATE TABLE Genre(Id,Title);
CREATE TABLE ChapterGenre(ChaptersId,GenresId);
CREATE TABLE ImageFile(Id,FileName);
CREATE TABLE AppUserChapterRating(ChapterId,AppUserId,HasBeenRated,Rating);
CREATE TABLE AppUserRating(SeriesId,AppUserId,HasBeenRated,Rating);
CREATE TABLE AppUserWantToRead(Id,SeriesId,AppUserId);
CREATE TABLE AppUserProgresses(ChapterId,AppUserId,PagesRead,BookScrollId,LastModifiedUtc,KoboSpan);
CREATE TABLE AppUserAnnotation(Id,ChapterId,PageNumber,XPath,SelectedText,CommentPlainText,Comment,KoboId,LastModifiedUtc,AppUserId);
CREATE TABLE AppUserDashboardStream(Name,AppUserId,Visible,StreamType,"Order");
CREATE TABLE ServerSetting("Key",Value);

INSERT INTO Series VALUES(10,'A real series',6);
INSERT INTO FolderPath VALUES(6,'/books');
INSERT INTO Volume VALUES(1,10,1),(2,10,2);
INSERT INTO Chapter VALUES(11,1,'First',-100000,'2015-01-01','123','<p>Start</p>',1),(12,2,'Second',-100000,'2016-04-01','','',2);
INSERT INTO MangaFile VALUES(1,11,'/books/First.epub',123,'2020-01-01','2019-01-01','ABC',12),
    (2,12,'/books/Second.epub',456,'2021-01-01','2021-01-01','DEF',15),
    (3,11,'/books/../../secret.epub',456,'2021-01-01','2021-01-01','DEF',15);
INSERT INTO ImageFile VALUES(1,'first.png'),(2,'../kavita.db');
INSERT INTO Person VALUES(1,'Writer');
INSERT INTO ChapterPeople VALUES(11,1,3,0);
INSERT INTO Genre VALUES(1,'Fantasy');
INSERT INTO ChapterGenre VALUES(11,1);
INSERT INTO AppUserDashboardStream VALUES('Fantasy',1,1,4,0);
INSERT INTO AppUserChapterRating VALUES(11,1,1,4.23);
INSERT INTO AppUserRating VALUES(10,1,1,4.80);
INSERT INTO SeriesMetadata VALUES(10,'Series only');
INSERT INTO AppUserWantToRead VALUES(1,10,1);
INSERT INTO AppUserProgresses VALUES(11,1,2,'//body/p[1]','2025-01-01','kobo.1.2'),(12,2,3,'','2023-01-01',null);
INSERT INTO AppUserAnnotation VALUES(1,11,2,'//body/p[1]','excerpt','my note','','koreader-a','2025-01-01',1),
    (2,12,1,'','another user','','','','2025-01-01',2);
INSERT INTO ServerSetting VALUES(1003,'{"KavitaUserId":1,"Books":[{"SeriesId":10,"BookId":101}]}');`

func TestLegacy(t *testing.T) {
	cfg := Config{Legacy: t.TempDir()}
	dbPath := filepath.Join(cfg.Legacy, "kavita.db")
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(legacyFixture); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(cfg.Legacy, "covers", "first.png"), "cover")
	write(t, filepath.Join(cfg.Legacy, "hardcover-sync.json"), `{"Lookups":{"11":{"Book":{"Id":100,"Slug":"first","Rating":3.52}},"12":{"Book":{"Id":101,"Slug":"second","Rating":3.9,"Genres":[{"Name":"Fantasy"},{"Name":"Humor"},{"Name":"Comedy & Humor"},{"Name":"Science Fiction"}]}}}}`)
	write(t, filepath.Join(cfg.Legacy, "goodreads-sync.json"), `{"Lookups":{"11":{"Book":{"Id":111,"Rating":4.099,"ISBN":"9781234567890","Genres":[{"Name":"Adventure"}]}},"12":{"Book":{"Id":222,"Rating":9,"Genres":[{"Name":"Science Fiction"}]}}}}`)
	write(t, filepath.Join(cfg.Legacy, "book-progress.json"), `{"1-11":{"PagesRead":2,"BookScrollId":"//body/p[1]","Percentage":0.11}}`)
	before, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	lib, err := Load(t.Context(), cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(lib.Items) != 2 || len(lib.Notes) != 1 || !slices.Equal(lib.Genres, []string{"Fantasy"}) {
		t.Fatalf("catalog: %+v", lib)
	}
	a, b := byTitle(t, lib, "First"), byTitle(t, lib, "Second")
	if a.HardcoverStars != 3.52 || b.HardcoverStars != 3.9 || a.Goodreads != 111 || a.GoodreadsStars != 4.1 || a.GoodreadsISBN != "9781234567890" || b.Goodreads != 222 || b.GoodreadsStars != 0 {
		t.Fatal("Goodreads edition and rating must be distinct from the original library stars")
	}
	if a.Legacy != (LegacyIDs{Library: 6, Series: 10, Volume: 1, Chapter: 11}) || b.Legacy.Chapter != 12 || a.State.Progress.KoboSpan != "kobo.1.2" {
		t.Fatalf("lost legacy progress references: %+v, %+v", a.Legacy, b.Legacy)
	}
	if len(a.Genres) != 0 || !slices.Equal(b.Genres, []string{"Fantasy", "Humor", "Comedy & Humor"}) {
		t.Fatalf("expected only original Hardcover rankings: %v %v", a.Genres, b.Genres)
	}
	if a.File != "" || a.Cover == "" || a.Author != "Writer" || a.Hash != "abc" || a.HardcoverID != 0 || a.Rating != 85 || a.Stars != 4.23 || a.State.Wanted || a.State.Progress.Fraction != 0.11 || a.State.Progress.Page != 3 {
		t.Fatalf("first: %+v", a)
	}
	if b.Cover != "" || b.Hardcover != "second" || b.HardcoverID != 101 || b.Summary != "" || b.Rating != 78 || !b.State.Wanted || b.State.Progress.Updated != 0 {
		t.Fatalf("second: %+v", b)
	}
	if n := lib.Notes[0]; n.ID != KOReaderNoteID(a.ID, "a") || n.ItemID != a.ID || n.Page != 3 || n.Text != "excerpt" || n.Comment != "my note" {
		t.Fatalf("note: %+v", n)
	}
	raw, err := json.Marshal(lib.Items)
	if err != nil || strings.Contains(string(raw), cfg.Legacy) {
		t.Fatal("serialization exposed a local path")
	}
	after, err := os.ReadFile(dbPath)
	if err != nil || !slices.Equal(before, after) {
		t.Fatal("legacy database changed")
	}

	cfg.Books = t.TempDir()
	write(t, filepath.Join(cfg.Books, "Second.epub"), "replacement")
	mounted, err := Load(t.Context(), cfg, lib.Items)
	if err != nil {
		t.Fatal(err)
	}
	if len(mounted.Items) != 1 || len(mounted.Notes) != 0 || mounted.Items[0].ID != b.ID || mounted.Items[0].File == "" || mounted.Items[0].Hash != "" || mounted.Items[0].HardcoverID != 0 {
		t.Fatalf("mounted: %+v", mounted)
	}
}

func TestSingleIssuesKeepTheirPublication(t *testing.T) {
	lib := Library{Items: []Item{
		fromPath("comic", "Hero/Hero #012.cbz"),
		fromPath("comic", "Dark Moon 07 - The Forest (1998).pdf"),
		fromPath("magazine", "Journal 2026-01-01.pdf"),
		fromPath("comic", "Annual.cbr"),
		{ID: "book1", Kind: "book", Title: "Hero", Series: "Hero", Number: 1},
		{ID: "book2", Kind: "book", Title: "Hero", Series: "Hero", Number: 1},
	}}
	finalize(&lib)
	for title, name := range map[string]string{"Hero #012": "Hero", "Dark Moon 07 - The Forest (1998)": "Dark Moon", "Journal 2026-01-01": "Journal", "Annual": "Annual", "Hero": ""} {
		if b := byTitle(t, lib, title); b.Series != name {
			t.Errorf("%s: got publication %q, want %q", title, b.Series, name)
		}
	}
	if b := byTitle(t, lib, "Dark Moon 07 - The Forest (1998)"); b.Number != 7 {
		t.Errorf("lost issue number %v", b)
	}
}
