package server

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kavita/internal/catalog"
)

func fixture(t *testing.T, cfg Config) (*Server, http.Handler) {
	t.Helper()
	s, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	book := catalog.Item{ID: "test", Title: "A real book", Kind: "book", Format: "pdf", Pages: 200, File: filepath.Join(cfg.Data, "test.pdf"), Hash: "private"}
	if err = os.WriteFile(book.File, []byte("0123456789"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.publish(catalog.Library{Items: []catalog.Item{book}, Notes: []catalog.Note{{ID: "from-old", ItemID: book.ID, Text: "An imported note"}}}); err != nil {
		t.Fatal(err)
	}
	h, _, err := s.Handlers()
	if err != nil {
		t.Fatal(err)
	}
	return s, h
}

func request(t *testing.T, h http.Handler, method, url, body string, status int, headers ...string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, url, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s: got %d, wanted %d (%s)", method, url, w.Code, status, w.Body.String())
	}
	return w
}
func TestStateSurvivesRestartAndDeletion(t *testing.T) {
	cfg := Config{Data: t.TempDir(), DeviceKey: "devicekey12345"}
	s, h := fixture(t, cfg)
	old := request(t, h, "GET", "/api/library", "", 200).Header().Get("ETag")
	request(t, h, "GET", "/api/library", "", 304, "If-None-Match", old)
	request(t, h, "PUT", "/api/items/test/wanted", `{"wanted":true}`, 204)
	request(t, h, "PUT", "/api/items/test/progress", `{"fraction":0.5,"page":100,"updated":500}`, 204)
	request(t, h, "PUT", "/api/items/test/progress", `{"fraction":0.1,"page":20,"updated":499}`, 409)
	request(t, h, "PUT", "/api/notes/local", `{"itemId":"test","page":100,"text":"Save me"}`, 204)
	request(t, h, "DELETE", "/api/notes/from-old", "", 204)
	request(t, h, "GET", "/api/library", "", 200, "If-None-Match", old)
	s.Close()
	s, h = fixture(t, cfg)
	b := s.Items()[0]
	if !b.State.Wanted || b.State.Progress.Page != 100 || len(s.Notes()) != 1 || s.Notes()[0].ID != "local" {
		t.Fatal("lost local changes on restart")
	}
	w := request(t, h, "GET", "/api/library", "", 200, "Accept-Encoding", "gzip")
	z, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(body) || bytes.Contains(body, []byte("private")) || bytes.Contains(body, []byte("test.pdf")) {
		t.Fatalf("unexpected metadata: %s", body)
	}
	request(t, h, "GET", "/api/opds/badkey", "", 404)
	request(t, h, "GET", "/api/opds/devicekey12345", "", 200)
}

func TestFilesAndValidation(t *testing.T) {
	_, h := fixture(t, Config{Data: t.TempDir()})
	w := request(t, h, "GET", "/api/items/test/file", "", 206, "Range", "bytes=3-6")
	if w.Body.String() != "3456" || w.Header().Get("Content-Range") != "bytes 3-6/10" {
		t.Fatal("wrong byte range")
	}
	request(t, h, "GET", "/api/items/unknown/file", "", 404)
	request(t, h, "GET", "/api/items/test/pages/1", "", 404)
	request(t, h, "PUT", "/api/items/test/progress", `{"fraction":2}`, 400)
	request(t, h, "PUT", "/api/items/test/progress", `{"page":1}{}`, 400)
	request(t, h, "PUT", "/api/items/test/wanted", `{}`, 400)
	request(t, h, "PUT", "/api/items/test/wanted", `{"wanted":true}`, 403, "Sec-Fetch-Site", "cross-site")
	request(t, h, "PUT", "/api/notes/test", `{"itemId":"missing","text":"x"}`, 404)
	request(t, h, "GET", "/api/opds/devicekey12345", "", 404)
}

func TestComicPageOrderAndCover(t *testing.T) {
	cfg := Config{Data: t.TempDir()}
	s, h := fixture(t, cfg)
	comic := catalog.Item{ID: "comic", Kind: "comic", Format: "cbz", File: filepath.Join(cfg.Data, "pages.cbz")}
	f, err := os.Create(comic.File)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for name, v := range map[string]uint8{"page10.png": 10, "page2.png": 2, "__MACOSX/page1.png": 1, ".hidden.png": 3} {
		dst, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		img := image.NewGray(image.Rect(0, 0, 2, 2))
		img.SetGray(0, 0, color.Gray{Y: v})
		if err = png.Encode(dst, img); err != nil {
			t.Fatal(err)
		}
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err = s.publish(catalog.Library{Items: []catalog.Item{comic}}); err != nil {
		t.Fatal(err)
	}
	request(t, h, "GET", "/api/items/missing/pages", "", 404)
	w := request(t, h, "GET", "/api/items/comic/pages", "", 200)
	if !strings.Contains(w.Body.String(), `"pages":2`) {
		t.Fatal(w.Body.String())
	}
	w = request(t, h, "GET", "/api/items/comic/pages/1", "", 200)
	got, err := png.Decode(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got.At(0, 0).(color.Gray).Y != 2 {
		t.Fatal("pages not naturally sorted")
	}
	request(t, h, "GET", "/api/items/comic/pages/0", "", 404)
	request(t, h, "GET", "/api/items/comic/pages/3", "", 404)
	w = request(t, h, "GET", "/api/items/comic/cover", "", 200)
	if http.DetectContentType(w.Body.Bytes()) != "image/jpeg" {
		t.Fatal("missing preview")
	}
}
