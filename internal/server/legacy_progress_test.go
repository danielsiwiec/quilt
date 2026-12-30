package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"kavita/internal/catalog"
)

func TestReadAndUpdateBetweenKavitaKOReaderAndWeb(t *testing.T) {
	const hash = "0123456789abcdef0123456789abcdef"
	const ko = "/api/koreader/testreader/syncs/progress"
	const read = "/api/Reader/get-progress?chapterId=41"
	const write = "/api/reader/progress"
	cfg := Config{Data: t.TempDir(), DeviceKey: "testreader"}
	s, h := fixture(t, cfg)
	book := catalog.Item{ID: "work", Format: "epub", Pages: 12, Hash: hash, Legacy: catalog.LegacyIDs{Chapter: 41, Volume: 7, Series: 88, Library: 6}}
	lib := catalog.Library{Items: []catalog.Item{book}}
	if err := s.publish(lib); err != nil {
		t.Fatal(err)
	}
	legacy := func() readerProgress {
		var p readerProgress
		r := request(t, h, "GET", read, "", 200)
		if err := json.Unmarshal(r.Body.Bytes(), &p); err != nil || p.LegacyIDs != book.Legacy || !strings.Contains(r.Header().Get("Cache-Control"), "no-store") {
			t.Fatal(err, p)
		}
		return p
	}
	has := func() bool {
		return strings.TrimSpace(request(t, h, "GET", "/api/reader/has-progress?seriesId=88", "", 200).Body.String()) == "true"
	}
	if legacy().PageNum != 0 || has() {
		t.Fatal("empty chapter had progress")
	}
	request(t, h, "POST", write, `{"chapterId":41,"pageNum":3,"volumeId":999,"libraryId":999,"seriesId":999,"bookScrollId":"//body/p[6]","koboSpan":"kobo.2.8"}`, 200)
	if p := legacy(); p.PageNum != 3 || p.BookScrollID == nil || *p.BookScrollID != "//body/p[6]" || p.LastModifiedUTC.IsZero() || p.KoboSpan == nil || !has() {
		t.Fatalf("lost reader position %+v", p)
	}
	check := func(page int, fraction float64, position string) {
		t.Helper()
		var saved catalog.Progress
		if err := json.Unmarshal(request(t, h, "GET", "/api/items/work/progress", "", 200).Body.Bytes(), &saved); err != nil || saved.Page != page || saved.Fraction != fraction {
			t.Fatal(err, saved)
		}
		var device struct {
			Progress   string
			Percentage float64
		}
		if err := json.Unmarshal(request(t, h, "GET", ko+"/"+hash, "", 200).Body.Bytes(), &device); err != nil || device.Progress != position || device.Percentage != fraction {
			t.Fatal(err, device)
		}
	}
	check(4, .25, "/body/DocFragment[4]/body/p[6].0")
	request(t, h, "PUT", ko, `{"document":"`+hash+`","percentage":0.1287,"progress":"/body/DocFragment[4]/body/p[4]/text().8"}`, 200)
	// Duplicate writes through another protocol preserve an exact percentage.
	request(t, h, "POST", write, `{"chapterId":41,"pageNum":3,"bookScrollId":"//body/p[4]/text().8"}`, 200)
	check(4, .1287, "/body/DocFragment[4]/body/p[4]/text().8")
	request(t, h, "PUT", "/api/items/work/progress", `{"page":7,"fraction":0.67,"xpath":"//body/h1[1]","location":"epubcfi(/6/12!)"}`, 204)
	if p := legacy(); p.PageNum != 6 || p.BookScrollID == nil || *p.BookScrollID != "//body/h1[1]" {
		t.Fatal(p)
	}
	check(7, .67, "/body/DocFragment[7]/body/h1[1].0")
	request(t, h, "POST", "/api/Reader/progress", `{"chapterId":41,"pageNum":40}`, 200)
	check(12, 1, "/body/DocFragment[12].0")
	if p := legacy(); p.PageNum != 12 || p.KoboSpan != nil {
		t.Fatal(p)
	}
	if err := s.publish(catalog.Library{Items: []catalog.Item{book}}); err != nil {
		t.Fatal(err)
	}
	check(12, 1, "/body/DocFragment[12].0")
	request(t, h, "POST", write, `{"chapterId":41,"pageNum":0,"bookScrollId":null}`, 200)
	if has() {
		t.Fatal("reset was ignored")
	}
	check(0, 0, "/body/DocFragment[1].0")
	request(t, h, "POST", write, `{"chapterId":41}`, 400)
	request(t, h, "POST", write, `{"chapterId":41,"pageNum":1}`, 403, "Origin", "https://other.invalid")
	request(t, h, "GET", "/api/reader/get-progress?chapterId=99", "", 404)
	request(t, h, "GET", "/api/reader/get-progress?chapterId=-1", "", 400)
	request(t, h, "GET", "/api/items/removed/progress", "", 404)

	book.Format = "pdf"
	if err := s.publish(catalog.Library{Items: []catalog.Item{book}}); err != nil {
		t.Fatal(err)
	}
	request(t, h, "POST", write, `{"chapterId":41,"pageNum":6}`, 200)
	check(6, .5, "6")
	other := book
	other.ID = "other"
	if err := s.publish(catalog.Library{Items: []catalog.Item{book, other}}); err != nil {
		t.Fatal(err)
	}
	request(t, h, http.MethodPost, write, `{"chapterId":41,"pageNum":7}`, 409)
}

func TestReaderLinksStayPrivateAndCanBeRevokedSeparately(t *testing.T) {
	cfg := Config{Data: t.TempDir(), DeviceKey: "operator12345"}
	s, h := fixture(t, cfg)
	const list = "/api/readers"
	const payload = `{"name":"Reading tablet"}`
	create := func() (string, string) {
		t.Helper()
		var response struct {
			Path   string
			Reader struct{ ID, Name string }
		}
		r := request(t, h, "POST", list, payload, 200)
		if err := json.Unmarshal(r.Body.Bytes(), &response); err != nil || response.Reader.Name != "Reading tablet" || len(response.Reader.ID) != 32 || !strings.HasPrefix(response.Path, "/api/opds/") || len(strings.TrimPrefix(response.Path, "/api/opds/")) != 32 || !strings.Contains(r.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("invalid connection response", err)
		}
		return response.Reader.ID, response.Path
	}
	request(t, h, "POST", list, payload, 403, "Sec-Fetch-Site", "cross-site")
	request(t, h, "POST", list, `{"name":"   "}`, 400)
	id, path := create()
	_, second := create()
	if path == second {
		t.Fatal("duplicate keys")
	}
	for _, route := range []string{list, "/api/library", "/api/health"} {
		out := request(t, h, "GET", route, "", 200).Body.String()
		if strings.Contains(out, strings.TrimPrefix(path, "/api/opds/")) || strings.Contains(out, cfg.DeviceKey) {
			t.Fatal("leaked credential")
		}
	}
	request(t, h, "GET", path, "", 200)
	request(t, h, "GET", path+"/users/auth", "", 200)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	_, h = fixture(t, cfg)
	request(t, h, "GET", path, "", 200)
	request(t, h, "DELETE", list+"/"+id, "", 204)
	request(t, h, "GET", path, "", 404)
	request(t, h, "GET", path+"/users/auth", "", 404)
	request(t, h, "PUT", path+"/syncs/progress", "{}", 404)
	request(t, h, "GET", second, "", 200)
	request(t, h, "GET", "/api/opds/"+cfg.DeviceKey, "", 200)
	request(t, h, "DELETE", list+"/"+id, "", 404)
	_, off := fixture(t, Config{Data: t.TempDir()})
	request(t, off, "GET", list, "", 200)
	request(t, off, "GET", second, "", 404)
	request(t, off, "POST", list, payload, 405)
}
