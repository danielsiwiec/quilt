package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"kavita/internal/catalog"
)

const exportSettings = "/api/settings/hardcover"
const testDocument = "0123456789abcdef0123456789abcdef"

func sharingFixture(t *testing.T) (*Server, http.Handler) {
	t.Helper()
	s, h := fixture(t, Config{Data: t.TempDir(), DeviceKey: "testreader"})
	if err := s.publish(catalog.Library{Items: []catalog.Item{
		{ID: "linked", Kind: "book", Format: "epub", Hash: testDocument, HardcoverID: 42, Pages: 100},
		{ID: "other", Kind: "book", HardcoverID: 43, Pages: 200},
		{ID: "unmatched", Kind: "book", Hardcover: "display-only"},
		{ID: "mag", Kind: "magazine", HardcoverID: 44},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := s.saveHardcover(hardcoverOptions{Token: "fixture"}); err != nil {
		t.Fatal(err)
	}
	return s, h
}

type hardcoverTransport func(*http.Request) (*http.Response, error)

func (f hardcoverTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Exercise the full path from real Quilt handlers through the shared request
// limiter and SQLite receipts, without sending anything outside this process.
func TestHardcoverEventDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, h := sharingFixture(t)
		var calls, progress, quotes atomic.Int32
		original := http.DefaultTransport
		defer func() { http.DefaultTransport = original }()
		http.DefaultTransport = hardcoverTransport(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			b, _ := io.ReadAll(r.Body)
			var req struct{ Query string }
			if r.URL.Host != "api.hardcover.app" || r.Header.Get("Authorization") != "Bearer fixture" || json.Unmarshal(b, &req) != nil || strings.Contains(string(b), "local comment") {
				t.Error("unexpected request or leaked comment")
				return nil, errors.New("bad request")
			}
			reply := ""
			switch {
			case strings.Contains(req.Query, "user_books("):
				reply = `{"data":{"me":[{"id":10,"user_books":[{"id":21,"status_id":2,"user_book_reads":[{"id":22,"progress":1}]}]}]}}`
			case strings.Contains(req.Query, "update_user_book_read("):
				progress.Add(1)
				if !strings.Contains(string(b), `"progress":25`) && !strings.Contains(string(b), `"progress":50`) && !strings.Contains(string(b), `"progress":65`) {
					t.Error("wrong progress")
				}
			case strings.Contains(req.Query, "me{id}"):
				reply = `{"data":{"me":[{"id":10}]}}`
			case strings.Contains(req.Query, "reading_journals("):
				reply = `{"data":{"reading_journals":[]}}`
			case strings.Contains(req.Query, "insert_reading_journal("):
				quotes.Add(1)
				if !strings.Contains(string(b), `"privacy_setting_id":3`) || !strings.Contains(string(b), `"entry":"passage`) {
					t.Error("incorrect journal entry")
				}
			default:
				t.Error("unexpected operation")
			}
			if reply == "" {
				reply = `{"data":{"saved":{"id":21}}}`
			}
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(reply))}, nil
		})
		ctx, cancel := context.WithCancel(t.Context())
		defer func() { cancel(); synctest.Wait() }()
		go s.RunHardcoverExports(ctx)
		synctest.Wait()
		put := func(path, data string, code int) {
			t.Helper()
			request(t, h, "PUT", path, data, code)
			synctest.Wait()
		}
		// A previous test can have reserved an API slot. The worker must
		// start without advancing time, then respect that shared limit.
		finish := func() {
			t.Helper()
			if !s.hc.exports.running.Load() {
				t.Fatal("save did not start a sync immediately")
			}
			deadline := time.Now().Add(time.Hour)
			for s.hc.exports.busy() && time.Now().Before(deadline) {
				time.Sleep(time.Second)
				synctest.Wait()
			}
			if s.hc.exports.busy() || s.hc.exports.failed.Load() {
				t.Fatal("sync did not finish successfully")
			}
		}
		put("/api/items/linked/progress", `{"page":25,"fraction":0.25}`, 204)
		put("/api/notes/browser", `{"itemId":"linked","text":"passage A","comment":"local comment"}`, 204)

		if calls.Load() != 0 {
			t.Fatal("sharing without consent")
		}
		put(exportSettings, `{"progress":true}`, 200)
		finish()
		if progress.Load() != 1 || quotes.Load() != 0 {
			t.Fatal("incorrect progress-only export", progress.Load(), quotes.Load())
		}
		put("/api/koreader/testreader/syncs/progress", `{"document":"`+testDocument+`","percentage":0.5,"progress":"/body/DocFragment[50].0"}`, 200)
		finish()
		if progress.Load() != 2 || quotes.Load() != 0 {
			t.Fatal("missing KOReader update")
		}
		put(exportSettings, `{"highlights":true}`, 200)
		finish()
		if quotes.Load() != 1 {
			t.Fatal("missing previous highlight")
		}
		put("/api/notes/another", `{"itemId":"linked","text":"passage B","comment":"local comment"}`, 204)
		finish()
		if quotes.Load() != 2 {
			t.Fatal("missing web highlight")
		}
		const koHighlights = "/api/koreader/testreader/syncs/highlights"
		const batch = `{"document":"` + testDocument + `","highlights":[{"id":"n1","text":"passage C","note":"local comment"},{"id":"n2","text":"passage D"}]}`
		put(koHighlights, batch, 200)
		finish()
		if quotes.Load() != 4 {
			t.Fatal("missing KOReader highlights", quotes.Load())
		}
		before := calls.Load()
		put(koHighlights, batch, 200)
		put("/api/items/linked/progress", `{"page":50,"fraction":0.5}`, 204)
		put("/api/notes/comment", `{"itemId":"linked","comment":"local comment"}`, 204)
		put("/api/items/unmatched/progress", `{"fraction":0.9}`, 204)
		put("/api/items/mag/progress", `{"fraction":0.9}`, 204)
		if calls.Load() != before || s.hc.exports.busy() {
			t.Fatal("duplicate or ineligible work sent")
		}
		put(exportSettings, `{"progress":false,"highlights":false}`, 200)
		put("/api/items/linked/progress", `{"fraction":0.65}`, 204)
		put("/api/notes/final", `{"itemId":"linked","text":"passage E"}`, 204)
		if calls.Load() != before {
			t.Fatal("activity sent after disabling")
		}

		// Simulate stopping after new commits but before the next export.
		// The journal receipts and the unsent work must both survive.
		cancel()
		synctest.Wait()
		put(exportSettings, `{"progress":true,"highlights":true}`, 200)
		cfg := s.config
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		restarted, err := Open(cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer restarted.Close()
		book := catalog.Item{ID: "linked", Kind: "book", HardcoverID: 42}
		publish := func(books ...catalog.Item) {
			t.Helper()
			if err := restarted.publish(catalog.Library{Items: books}); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
		}
		publish(book)
		ctx2, stop := context.WithCancel(t.Context())
		defer func() { stop(); synctest.Wait() }()
		go restarted.RunHardcoverExports(ctx2)
		synctest.Wait()
		time.Sleep(10 * time.Second)
		synctest.Wait()
		if quotes.Load() != 5 || progress.Load() != 3 || restarted.hc.exports.failed.Load() {
			t.Fatal("restart did not send just the missing activity", quotes.Load(), progress.Load())
		}
		last := restarted.hc.exports.last.Load()
		publish(book)
		if restarted.hc.exports.last.Load() != last {
			t.Fatal("unchanged scan woke exporter")
		}
		publish()
		time.Sleep(time.Second)
		publish(book)
		if restarted.hc.exports.last.Load() <= last || quotes.Load() != 5 {
			t.Fatal("returning book was not reconciled exactly once")
		}
	})
}

// A slow write must not delay local saves or prevent revoking consent.
func TestHardcoverExportInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, h := sharingFixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer func() { cancel(); synctest.Wait() }()
		type batch struct {
			position   float64
			highlights bool
			notes      int
		}
		started := make(chan batch, 8)
		release := make(chan struct{}, 1)
		cancelled := make(chan bool, 1)
		go s.runExports(ctx, func(ctx context.Context, _ *sql.DB, items []catalog.Item, _ string, highlights bool) error {
			started <- batch{items[0].State.Progress.Fraction, highlights, len(s.Notes())}
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				cancelled <- true
				return ctx.Err()
			}
		})
		synctest.Wait()
		put := func(path, body string, status int) {
			t.Helper()
			request(t, h, "PUT", path, body, status)
			synctest.Wait()
		}
		next := func(expected batch) {
			t.Helper()
			synctest.Wait()
			if len(started) != 1 {
				t.Fatal("wrong number of exports", len(started))
			}
			if got := <-started; got != expected {
				t.Fatalf("got %+v, wanted %+v", got, expected)
			}
		}
		put(exportSettings, `{"progress":true,"highlights":true}`, 200)
		next(batch{0, true, 0})
		put("/api/items/linked/progress", `{"fraction":0.11}`, 204)
		put("/api/notes/n1", `{"itemId":"linked","text":"first"}`, 204)
		put("/api/items/linked/progress", `{"fraction":0.72}`, 204)
		put("/api/notes/n2", `{"itemId":"linked","text":"second"}`, 204)
		put("/api/items/linked/progress", `{"fraction":1.2}`, 400)
		put("/api/items/linked/progress", `{"fraction":0.9,"updated":2}`, 409)
		if len(started) != 0 || len(s.hc.exports.activity) != 1 {
			t.Fatal("writes were not coalesced")
		}
		release <- struct{}{}
		next(batch{.72, true, 2})
		put(exportSettings, `{"highlights":false}`, 200)
		if len(cancelled) != 1 {
			t.Fatal("journal update was not cancelled")
		}
		<-cancelled
		next(batch{.72, false, 2})
		put(exportSettings, `{"progress":false}`, 200)
		if len(cancelled) != 1 {
			t.Fatal("progress update was not cancelled")
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if len(started) != 0 || s.hc.exports.busy() || s.hc.exports.failed.Load() {
			t.Fatal("work continued after opt-out")
		}
	})
}

func TestHardcoverExportRetryAndIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, h := sharingFixture(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer func() { cancel(); synctest.Wait() }()
		attempts := make(chan float64, 8)
		var count int
		go s.runExports(ctx, func(_ context.Context, _ *sql.DB, items []catalog.Item, _ string, _ bool) error {
			attempts <- items[0].State.Progress.Fraction
			count++
			if count <= 2 {
				return errors.New("offline")
			}
			return nil
		})
		synctest.Wait()
		request(t, h, "PUT", exportSettings, `{"progress":true}`, 200)
		synctest.Wait()
		if len(attempts) != 1 || <-attempts != 0 || !s.hc.exports.failed.Load() {
			t.Fatal("missing initial failure")
		}
		request(t, h, "PUT", "/api/items/linked/progress", `{"fraction":0.37}`, 204)
		time.Sleep(4 * time.Second)
		synctest.Wait()
		if len(attempts) != 0 {
			t.Fatal("page turn defeated backoff")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if len(attempts) != 1 || <-attempts != .37 {
			t.Fatal("first retry missed updated position")
		}
		time.Sleep(9 * time.Second)
		synctest.Wait()
		if len(attempts) != 0 {
			t.Fatal("retry failed to back off")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if len(attempts) != 1 || <-attempts != .37 || s.hc.exports.failed.Load() {
			t.Fatal("retry did not recover")
		}
		time.Sleep(time.Hour)
		synctest.Wait()
		if len(attempts) != 0 {
			t.Fatal("idle syncs after recovery")
		}
		request(t, h, "POST", "/api/settings/goodreads/import", `{"changes":[{"id":"other","shelf":"read"}]}`, 200)
		synctest.Wait()
		if len(attempts) != 1 || s.Items()[1].State.Progress.Fraction != 1 {
			t.Fatal("completed import did not wake worker")
		}
	})
}
