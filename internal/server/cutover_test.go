package server

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"kavita/internal/catalog"
	"kavita/internal/devices"
)

const (
	oldOPDS = "00000000-0000-4000-8000-00000000000A"
	oldKO   = "TestKO01"
	gateway = "https://example.com:8443"
)

func TestDeviceListenerImportAndRevocation(t *testing.T) {
	dir := t.TempDir()
	src, err := sql.Open("sqlite3", filepath.Join(dir, "kavita.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = src.Exec(`CREATE TABLE AppUserAuthKey(AppUserId,Provider,Name,Key,ExpiresAtUtc);
 INSERT INTO AppUserAuthKey VALUES
 (1,1,'opds','anotherUser',NULL),
 (2,0,'KOReader','expiredKey','2023-07-05'),
 (2,0,'KOReader','temporaryKey','2099-07-05'),
 (2,0,'Kobo Sync','otherKey',NULL),
 (2,1,'image-only','imageOnly',NULL),
 (2,1,'opds',?,NULL),
 (2,0,'KOReader',?,NULL);`, oldOPDS, oldKO)
	if err != nil {
		t.Fatal(err)
	}
	src.Close()
	cfg := Config{Data: t.TempDir(), Catalog: catalog.Config{Legacy: dir, UserID: 2}, DeviceKey: "operator123", DeviceOrigin: gateway, ImportReaders: true}
	const hash = "0123456789abcdef0123456789abcdef"
	open := func() (*Server, http.Handler, http.Handler) {
		t.Helper()
		s, err := Open(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		if err = s.publish(catalog.Library{Items: []catalog.Item{{ID: "book", Pages: 6, Format: "epub", Hash: hash, Legacy: catalog.LegacyIDs{Chapter: 23, Series: 84}}}}); err != nil {
			t.Fatal(err)
		}
		if err := devices.ImportReaders(s.db, cfg.Catalog); err != nil {
			t.Fatal(err)
		}
		web, dev, err := s.Handlers()
		if err != nil {
			t.Fatal(err)
		}
		return s, web, dev
	}
	s, web, dev := open()
	const list = "/api/readers"
	const read = "/api/Reader/get-progress?chapterId=23"
	const write = "/api/reader/progress"
	const body = `{"chapterId":23,"pageNum":2,"bookScrollId":"//body/p[3]"}`
	for _, path := range []string{"/", "/api/library", "/api/settings/keys", "/api/settings/hardcover", "/api/v1/library", list, "/api/items/book/progress", "/api/email/devices", "/api/health"} {
		request(t, dev, "GET", path, "", 404, "X-API-Key", oldOPDS)
	}
	request(t, dev, "POST", list, `{"name":"x"}`, 404)
	request(t, dev, "POST", "/api/email/send", "{}", 404)
	for _, key := range []string{"anotherUser", "expiredKey", "temporaryKey", "otherKey", "imageOnly", strings.ToLower(oldKO)} {
		request(t, dev, "GET", "/api/opds/"+key, "", 404)
	}
	for _, key := range []string{oldKO, oldOPDS, cfg.DeviceKey} {
		request(t, web, "GET", "/api/opds/"+key, "", 200)
		request(t, dev, "GET", "/api/opds/"+key, "", 200)
		request(t, dev, "POST", "/api/OPDS/"+key, "", 200)
		request(t, dev, "GET", "/api/KOReader/"+key+"/users/auth", "", 200)
		request(t, dev, "GET", read+"&apiKey="+key, "", 200)
		request(t, dev, "GET", read, "", 200, "X-Api-Key", key)
	}
	request(t, dev, "POST", write, body, 401)
	request(t, dev, "POST", write+"?apiKey="+oldKO, body, 401, "X-Api-Key", oldOPDS)
	request(t, dev, "GET", read, "", 401)
	request(t, dev, "GET", read+"&apikey=noSuchKey", "", 401)
	request(t, dev, "POST", write, body, 200, "X-Api-Key", oldKO)
	got := request(t, dev, "GET", "/api/koreader/"+oldOPDS+"/syncs/progress/"+hash, "", 200)
	if !strings.Contains(got.Body.String(), "/body/DocFragment[3]/body/p[3].0") {
		t.Fatal(got.Body)
	}
	var links struct {
		PublicOrigin string
		Readers      []struct {
			ID, Name string
			Imported bool
		}
	}
	raw := request(t, web, "GET", list, "", 200).Body.Bytes()
	if json.Unmarshal(raw, &links) != nil || len(links.Readers) != 2 || links.PublicOrigin != gateway || strings.Contains(string(raw), oldKO) || strings.Contains(string(raw), oldOPDS) {
		t.Fatal("expected two named private links and no keys")
	}
	var names []string
	for _, entry := range links.Readers {
		if !entry.Imported {
			t.Fatal("import marker missing")
		}
		names = append(names, entry.Name)
		if entry.Name == "Kavita KOReader" {
			request(t, web, "DELETE", list+"/"+entry.ID, "", 204)
		}
	}
	if !slices.Contains(names, "Kavita OPDS") || !slices.Contains(names, "Kavita KOReader") {
		t.Fatal(names)
	}
	request(t, dev, "GET", "/api/opds/"+oldKO, "", 404)
	request(t, dev, "POST", write+"?apiKey="+oldKO, body, 401)
	request(t, dev, "GET", "/api/opds/"+oldOPDS, "", 200)
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	_, _, restarted := open()
	request(t, restarted, "GET", "/api/opds/"+oldKO, "", 404)
	request(t, restarted, "GET", "/api/opds/"+oldOPDS, "", 200)
}

func TestPrimaryProgressSurvivesScanResetAndRestart(t *testing.T) {
	cfg := Config{Data: t.TempDir(), PrimaryProgress: true}
	open := func() *Server {
		s, err := Open(cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	s := open()
	scan := func(page int, ts int64) {
		book := catalog.Item{ID: "import", Pages: 40, State: catalog.State{Progress: catalog.Progress{Page: page, Updated: ts}}}
		other := book
		other.ID = "local"
		if err := s.publish(catalog.Library{Items: []catalog.Item{book, other}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`INSERT INTO reading(id,wanted,progress) VALUES('local',1,'{"page":12,"updated":110}')`); err != nil {
		t.Fatal(err)
	}
	scan(7, 100)
	check := func(a, b int) {
		t.Helper()
		items := s.Items()
		if items[0].State.Progress.Page != a || items[1].State.Progress.Page != b || !items[1].State.Wanted {
			t.Fatal(items)
		}
	}
	check(7, 12)
	scan(30, 120)
	check(7, 12)
	if err := s.UpdateProgress("import", catalog.Progress{}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	scan(35, 9999999999)
	check(0, 12)
}
