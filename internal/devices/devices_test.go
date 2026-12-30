package devices

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"

	"kavita/internal/catalog"
)

const (
	key      = "testdevice123"
	ko       = "/api/koreader/" + key
	opds     = "/api/opds/" + key
	bookHash = "0123456789abcdef0123456789abcdef"
)

type testLibrary struct {
	items []catalog.Item
	notes map[string]catalog.Note
}

func (l *testLibrary) Items() []catalog.Item { return l.items }
func (l *testLibrary) DeviceItem(ref string) (catalog.Item, bool) {
	i, ok := Index(l.items)[ref]
	if !ok || i < 0 {
		return catalog.Item{}, false
	}
	return l.items[i], true
}
func (l *testLibrary) Genres() []string { return []string{"Fantasy", "History"} }
func (l *testLibrary) UpdateProgress(id string, p catalog.Progress) error {
	for i, it := range l.items {
		if it.ID == id {
			l.items[i].State.Progress = p
			return nil
		}
	}
	return fmt.Errorf("item %s missing", id)
}
func (l *testLibrary) Notes() []catalog.Note {
	var notes []catalog.Note
	for _, n := range l.notes {
		notes = append(notes, n)
	}
	return notes
}
func (l *testLibrary) AddNote(n catalog.Note) error { l.notes[n.ID] = n; return nil }
func (l *testLibrary) DeleteNote(id string) error   { delete(l.notes, id); return nil }
func (l *testLibrary) ServeFile(w http.ResponseWriter, r *http.Request, id string) {
	fmt.Fprint(w, "file "+id)
}
func (l *testLibrary) ServeCover(w http.ResponseWriter, r *http.Request, id string) {
	fmt.Fprint(w, "cover "+id)
}

func fixture(t *testing.T) (*testLibrary, *http.ServeMux) {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	lib := &testLibrary{notes: map[string]catalog.Note{}, items: []catalog.Item{
		{ID: "one", Kind: "book", Title: "One & Two", Author: "Anna", Genres: []string{"A & B"}, Format: "epub", Pages: 25, File: "/private/One & Two.epub", Hash: strings.ToUpper(bookHash), Rating: 79, State: catalog.State{Wanted: true}},
		{ID: "two", Kind: "magazine", Title: "Issue 2", Format: "pdf", Pages: 100, Hash: strings.Repeat("a", 32)},
	}}
	mux := http.NewServeMux()
	if err := Register(mux, http.NewServeMux(), db, Config{Key: key}, lib); err != nil {
		t.Fatal(err)
	}
	return lib, mux
}

func request(t *testing.T, h http.Handler, path, body string, status int) string {
	t.Helper()
	method := http.MethodGet
	if body != "" {
		method = http.MethodPut
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	if w.Code != status {
		t.Fatalf("%s %s: expected %d, got %d %s", method, path, status, w.Code, w.Body.String())
	}
	return w.Body.String()
}

func TestQuiltDeviceIdentity(t *testing.T) {
	_, mux := fixture(t)
	var feed atomFeed
	raw := request(t, mux, opds, "", 200)
	if err := xml.Unmarshal([]byte(raw), &feed); err != nil || feed.Title != "Quilt" || feed.Author.Name != "Quilt" {
		t.Fatal("unexpected OPDS identity", err)
	}
	if !strings.Contains(request(t, mux, opds+"/search", "", 200), "<ShortName>Quilt</ShortName>") {
		t.Fatal("unexpected OpenSearch name")
	}
	for _, base := range []string{ko, opds} {
		auth := request(t, mux, base+"/users/auth", "", 200)
		if !strings.Contains(auth, `"username":"Quilt"`) {
			t.Fatal("unexpected KOReader name")
		}
	}
}

func TestKeyEnforcement(t *testing.T) {
	_, mux := fixture(t)
	for _, path := range []string{ko + "/users/auth", ko + "/syncs/progress/" + bookHash, opds, opds + "/search", opds + "/libraries/6"} {
		request(t, mux, path, "", 200)
		request(t, mux, strings.Replace(path, key, "wrong", 1), "", 404)
	}
	if err := Register(http.NewServeMux(), http.NewServeMux(), nil, Config{}, nil); err == nil {
		t.Fatal("empty key accepted")
	}
}

func TestProgressRoundTrip(t *testing.T) {
	lib, mux := fixture(t)
	const position = "/body/DocFragment[9]/body/div/p[3]/text()[1].17"
	path := ko + "/syncs/progress"
	request(t, mux, path, `{"document":"`+bookHash+`","progress":"`+position+`","percentage":0.1136}`, 200)
	p := lib.items[0].State.Progress
	if p.Page != 9 || p.Location != "//body/div/p[3]/text()[1].17" || p.Fraction != .1136 {
		t.Fatalf("saved %+v", p)
	}
	var result struct {
		Progress   string
		Percentage float64
		Timestamp  int64
	}
	raw := request(t, mux, path+"/"+bookHash, "", 200)
	if err := json.Unmarshal([]byte(raw), &result); err != nil || result.Progress != position || result.Percentage != .1136 || result.Timestamp != p.Updated {
		t.Fatalf("response %s, %v", raw, err)
	}
	request(t, mux, path, `{"document":"`+bookHash+`","progress":"#_doc_fragment_10_foo","percentage":1}`, 200)
	if got := devicePosition(lib.items[0]); got != "/body/DocFragment[25].0" {
		t.Fatal(got)
	}
	request(t, mux, path, `{"document":"`+lib.items[1].Hash+`","progress":"42","percentage":0.42}`, 200)
	if got := devicePosition(lib.items[1]); got != "42" {
		t.Fatal(got)
	}
	lib.items[0].State.Progress = catalog.Progress{Page: 3, Location: "epubcfi(/6)", XPath: "//body/h1[1]"}
	if got := devicePosition(lib.items[0]); got != "/body/DocFragment[3]/body/h1[1].0" {
		t.Fatal(got)
	}
	request(t, mux, path, `{"document":"`+bookHash+`","progress":"2","percentage":1.1}`, 400)
	request(t, mux, path, `{"document":"missing","progress":"3"}`, 400)
	request(t, mux, path, strings.Repeat("x", 16<<10+1), 400)
}

func TestHighlightDelta(t *testing.T) {
	lib, mux := fixture(t)
	path := ko + "/syncs/highlights"
	const body = `{"document":"` + bookHash + `","highlights":[{"id":"date","start":"/body/DocFragment[9]/body/p[3]/text().7","text":"Text","note":"Original","created":100.0}]}`
	for range 2 {
		request(t, mux, path, body, 200)
	}
	id := catalog.KOReaderNoteID("one", "date")
	n := lib.notes[id]
	if len(lib.notes) != 1 || n.Page != 9 || n.Location != "//body/p[3]" || n.Comment != "Original" || n.Updated != 100 {
		t.Fatalf("saved %+v", lib.notes)
	}
	n.Comment = "Edited in browser"
	lib.notes[id] = n
	request(t, mux, path, body, 200)
	if lib.notes[id].Comment != "Edited in browser" {
		t.Fatal("lost local edit")
	}
	request(t, mux, path, strings.Replace(body, `"note":`, `"noteChanged":true,"note":`, 1), 200)
	if lib.notes[id].Comment != "Original" {
		t.Fatal("device edit missing")
	}
	lib.notes["date"] = catalog.Note{ID: "date", ItemID: "one", Text: "made in browser"}
	for range 2 {
		request(t, mux, path, `{"document":"`+bookHash+`","deleted":["date"]}`, 200)
	}
	if len(lib.notes) != 1 || lib.notes["date"].Text != "made in browser" {
		t.Fatal("deletion crossed note namespaces")
	}
}

func TestOPDSDirectAcquisition(t *testing.T) {
	lib, mux := fixture(t)
	for _, suffix := range []string{"/want-to-read", "/smart-filters/19", "/libraries/6", "/series?query=one+anna", "/" + genreShelves(lib.items, nil)[0].path} {
		raw := request(t, mux, opds+suffix, "", 200)
		var feed atomFeed
		if err := xml.Unmarshal([]byte(raw), &feed); err != nil || len(feed.Entries) != 1 || feed.Entries[0].Title != "One & Two" || strings.Contains(raw, "/private/") {
			t.Fatal(raw, err)
		}
		download := feed.Entries[0].Links[0]
		if !regexp.MustCompile(`/series/\d{1,9}/volume/\d{1,9}/chapter/\d{1,9}/download/[^/]+$`).MatchString(download.Href) || download.Type != "application/epub+zip" {
			t.Fatalf("bad acquisition %+v", download)
		}
		if got := request(t, mux, download.Href, "", 200); got != "file one" {
			t.Fatal(got)
		}
		cover := feed.Entries[0].Links[1].Href
		if got := request(t, mux, cover, "", 200); got != "cover one" {
			t.Fatal(got)
		}
		// nginx maps every client filename to "book".
		if got := request(t, mux, cover+"/download/book", "", 200); got != "file one" {
			t.Fatal(got)
		}
		request(t, mux, strings.Replace(download.Href, key, "wrong", 1), "", 404)
	}
	for i := range pageSize {
		lib.items = append(lib.items, catalog.Item{ID: fmt.Sprint(i), Kind: "book", Format: "epub", Title: "Book"})
	}
	var feed atomFeed
	raw := request(t, mux, opds+"/libraries/6", "", 200)
	if err := xml.Unmarshal([]byte(raw), &feed); err != nil || len(feed.Entries) != pageSize || feed.Links[0].Rel != "next" {
		t.Fatal(err)
	}
	if next := request(t, mux, feed.Links[0].Href, "", 200); strings.Count(next, "<entry>") != 1 {
		t.Fatal(next)
	}
	request(t, mux, opds+"/libraries/6?pageNumber=-1", "", 400)
}

func TestOPDSDiscovery(t *testing.T) {
	lib, mux := fixture(t)
	lib.items[0].Title = "Łódź"
	lib.items[0].Genres = []string{"Adventure", "History", "Fantasy"}
	var feed atomFeed
	raw := request(t, mux, opds+"/smart-filters", "", 200)
	if err := xml.Unmarshal([]byte(raw), &feed); err != nil || len(feed.Entries) != 3 || feed.Entries[0].Title != "Fantasy" || feed.Entries[1].Title != "History" {
		t.Fatal(raw, err)
	}
	if raw := request(t, mux, opds+"/series?query=lodz+epub", "", 200); !strings.Contains(raw, "Łódź") {
		t.Fatal(raw)
	}
}

func TestPartialChecksum(t *testing.T) {
	var data []byte
	for i := range 18 {
		data = append(data, bytes.Repeat([]byte{byte(i)}, 1024)...)
	}
	file := filepath.Join(t.TempDir(), "sample.epub")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := Hash(file); err != nil || got != "ad8e895a5a2cf4263717f5afca14d8d7" {
		t.Fatal(got, err)
	}
}

func TestSeriesCatalogAndLegacyBookmarks(t *testing.T) {
	lib, mux := fixture(t)
	lib.items[0].Series, lib.items[0].Number = "Two Worlds", 2
	lib.items[0].Legacy = catalog.LegacyIDs{Library: 6, Series: 7, Volume: 8, Chapter: 9}
	lib.items[1].Series = "Monthly"
	lib.items = append(lib.items,
		catalog.Item{ID: "start", Title: "Zoo", Series: "Two Worlds", Number: 1, Kind: "book", Format: "epub", Genres: []string{"Fiction", "Fantasy", "Humor"}},
		catalog.Item{ID: "novel", Title: "Just one", Kind: "book", Format: "epub"},
		catalog.Item{ID: "strip", Title: "A new issue", Series: "Two Worlds", Kind: "comic", Format: "cbz"},
		catalog.Item{ID: "latest", Title: "Monthly 2025-08-22", Series: "Monthly", Kind: "magazine", Format: "pdf"})
	read := func(path string) atomFeed {
		t.Helper()
		var out atomFeed
		if err := xml.Unmarshal([]byte(request(t, mux, path, "", 200)), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	groups := read("/api/Opds/" + key + "/series")
	if len(groups.Entries) != 3 || groups.Entries[0].Title != "Monthly" || groups.Entries[1].Title != "Two Worlds" || groups.Entries[1].Links[0] == groups.Entries[2].Links[0] {
		t.Fatal(groups)
	}
	if newest := read(groups.Entries[0].Links[0].Href); len(newest.Entries) != 2 || newest.Entries[0].Title != "Monthly 2025-08-22" {
		t.Fatal(newest)
	}
	if books := read(groups.Entries[1].Links[0].Href); len(books.Entries) != 2 || books.Entries[0].Title != "Zoo" || len(books.Entries[0].Tags) != 3 {
		t.Fatal(books)
	}
	if comic := read(groups.Entries[2].Links[0].Href); len(comic.Entries) != 1 || comic.Entries[0].Title != "A new issue" {
		t.Fatal(comic)
	}
	for _, suffix := range []string{"/series/7", "/series/7/volume/8"} {
		if old := read(opds + suffix); len(old.Entries) != 1 || old.Entries[0].Title != "One & Two" {
			t.Fatal(old)
		}
	}
	request(t, mux, opds+"/series/7/volume/99", "", 404)
	if got := request(t, mux, opds+"/series/7/volume/8/chapter/9/download/book", "", 200); got != "file one" {
		t.Fatal(got)
	}
	request(t, mux, opds+"/series/7/volume/8/chapter/10/download/book", "", 404)
	request(t, mux, "/api/Koreader/"+key+"/users/auth", "", 200)
	request(t, mux, "/api/KOReader/"+key+"/syncs/progress/"+bookHash, "", 200)
	// A duplicate device identifier must never pick a file at random.
	lib.items[1].Hash = bookHash
	request(t, mux, ko+"/syncs/progress/"+bookHash, "", 400)
}
func TestKeyFormatsAndDeviceOrigin(t *testing.T) {
	const guid = "12345678-90ab-cdEF-1234-56789abcdef0"
	for _, good := range []string{guid, "Abcd1234", strings.Repeat("A", 32)} {
		db, err := sql.Open("sqlite3", ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		db.SetMaxOpenConns(1)
		t.Cleanup(func() { db.Close() })
		proxy := http.NewServeMux()
		if err = Register(http.NewServeMux(), proxy, db, Config{Key: good, PublicOrigin: "https://device.example:8443"}, &testLibrary{}); err != nil {
			t.Fatal(err)
		}
		request(t, proxy, "/api/opds/"+good, "", 200)
		request(t, proxy, "/api/opds/"+good+"/users/auth", "", 200)
		request(t, proxy, "/api/opds/"+strings.ToLower(good), "", 404)
	}
	for _, bad := range []string{"", "k123456", "1234567-", "short key", strings.Repeat("a", 33), guid + "0", strings.Replace(guid, "-", "_", 1), "/badpath", strings.Replace(guid, "0", "g", 1)} {
		if keyFormat.MatchString(bad) {
			t.Fatal("accepted invalid key")
		}
	}
	for _, origin := range []string{"http://example.org", "https://example.org/foo", "https://user:pw@example.org", "https://example.org?q=1", "https://example.org#fragment"} {
		if err := Register(http.NewServeMux(), http.NewServeMux(), nil, Config{Key: guid, PublicOrigin: origin}, nil); err == nil {
			t.Fatal("invalid public origin accepted")
		}
	}
}

func TestOldChapterBookmarkIsAFeed(t *testing.T) {
	lib, mux := fixture(t)
	lib.items[0].Legacy = catalog.LegacyIDs{Series: 7, Volume: 8, Chapter: 9}
	var out atomFeed
	raw := request(t, mux, opds+"/series/7/volume/8/chapter/9", "", 200)
	if err := xml.Unmarshal([]byte(raw), &out); err != nil || len(out.Entries) != 1 {
		t.Fatal(err, raw)
	}
	entry := out.Entries[0]
	if body := request(t, mux, entry.Links[0].Href, "", 200); body != "file one" {
		t.Fatal(body)
	}
	if body := request(t, mux, entry.Links[1].Href, "", 200); body != "cover one" {
		t.Fatal(body)
	}
}
