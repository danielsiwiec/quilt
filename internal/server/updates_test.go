package server

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kavita/internal/catalog"
)

func TestLiveShelfAndDiscoveryTime(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no external PDF renderer needed
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dir := t.TempDir()
	cfg := Config{Data: t.TempDir(), Catalog: catalog.Config{Books: dir}}
	s, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	monitor := catalog.NewMonitor(ctx, cfg.Catalog)
	if err = s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); monitor.Run(ctx, s.Scan) }()
	defer func() { cancel(); <-done }()
	web, devices, err := s.Handlers()
	if err != nil {
		t.Fatal(err)
	}
	request(t, devices, http.MethodGet, "/api/library/events", "", 404)
	server := httptest.NewServer(web)
	defer server.Close()
	client := server.Client()
	client.Timeout = 8 * time.Second
	resp, err := client.Get(server.URL + "/api/library/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Type") != "text/event-stream" || !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") {
		t.Fatal("bad event stream headers")
	}
	in := bufio.NewScanner(resp.Body)
	next := func() string {
		t.Helper()
		if !in.Scan() || !strings.HasPrefix(in.Text(), "data: ") {
			t.Fatalf("missing shelf update: %v", in.Err())
		}
		tag := strings.TrimPrefix(in.Text(), "data: ")
		if !in.Scan() || in.Text() != "" {
			t.Fatal("unterminated event")
		}
		snapshot := request(t, web, "GET", "/api/library", "", 200)
		if snapshot.Header().Get("ETag") != tag {
			t.Fatal("stale event tag")
		}
		return tag
	}
	first := next()
	if err = s.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	// An unchanged scan must not generate another message. Preserve the old
	// mtime when assigning the visible name, like a copied Calibre export.
	temp := filepath.Join(dir, ".download")
	if err = os.WriteFile(temp, []byte("example"), 0600); err != nil {
		t.Fatal(err)
	}
	ancient := time.Unix(123456789, 0)
	if err = os.Chtimes(temp, ancient, ancient); err != nil {
		t.Fatal(err)
	}
	started := time.Now().Unix()
	book := filepath.Join(dir, "Autumn.pdf")
	if err = os.Rename(temp, book); err != nil {
		t.Fatal(err)
	}
	if tag := next(); tag == first {
		t.Fatal("unchanged snapshot was sent")
	}
	items := s.Items()
	if len(items) != 1 || items[0].Modified != ancient.Unix() || items[0].Added < started {
		t.Fatal("new file was buried under its original date")
	}
	id, added := items[0].ID, items[0].Added
	if err = s.UpdateProgress(id, catalog.Progress{Page: 2, Fraction: .5, Updated: started}); err != nil {
		t.Fatal(err)
	}
	cover := filepath.Join(dir, "cover.jpg")
	if err = os.WriteFile(cover, []byte("image"), 0600); err != nil {
		t.Fatal(err)
	}
	next()
	items = s.Items()
	if items[0].CoverVersion == "" || items[0].State.Progress.Fraction != .5 {
		t.Fatal("cover refresh lost the reading position")
	}
	// Reopen the same private database to exercise process restarts.
	restarted, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	if err = restarted.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if restarted.Items()[0].Added != added {
		t.Fatal("first-seen time changed after restart")
	}
	if err = os.Remove(book); err != nil {
		t.Fatal(err)
	}
	next()
	if len(s.Items()) != 0 {
		t.Fatal("removed book still present")
	}
}
