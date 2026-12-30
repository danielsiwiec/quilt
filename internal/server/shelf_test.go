package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"kavita/internal/catalog"
	"kavita/internal/hardcover"
	"kavita/internal/metadata"
)

func TestShelfOnlyAddsUniqueUnreadBooks(t *testing.T) {
	s, h := fixture(t, Config{Data: t.TempDir()})
	lib := catalog.Library{Items: []catalog.Item{
		{ID: "a", Kind: "book", Hardcover: "match", HardcoverID: 10},
		{ID: "b", Kind: "book", Hardcover: "local", State: catalog.State{Wanted: true}},
		{ID: "c", Kind: "book", Hardcover: "duplicate"},
		{ID: "d", Kind: "book", Hardcover: "duplicate"},
		{ID: "e", Kind: "book", Hardcover: "started", State: catalog.State{Progress: catalog.Progress{Page: 1}}},
		{ID: "f", Kind: "book", Hardcover: "wrong", HardcoverID: 42},
		{ID: "g", Kind: "comic", Hardcover: "comic"},
	}}
	if err := s.publish(lib); err != nil {
		t.Fatal(err)
	}
	shelf := hardcover.Shelf{"match": 10, "duplicate": 11, "started": 12, "wrong": 13, "comic": 14}
	if err := s.addShelfMatches(t.Context(), shelf); err != nil {
		t.Fatal(err)
	}
	if err := s.publish(lib); err != nil {
		t.Fatal(err)
	}
	for i, b := range s.Items() {
		if b.State.Wanted != (i < 2) {
			t.Errorf("bad bookmark for %s", b.ID)
		}
	}
	if err := s.want("a", false); err != nil {
		t.Fatal(err)
	}
	if err := s.addShelfMatches(t.Context(), shelf); err != nil {
		t.Fatal(err)
	}
	if s.Items()[0].State.Wanted {
		t.Error("revived a dismissed book")
	}
	if err := s.saveHardcover(hardcoverOptions{Token: "private"}); err != nil {
		t.Fatal(err)
	}
	request(t, h, "PUT", "/api/settings/hardcover", `{"shelf":true}`, 200)
	opt, _ := s.hardcoverOptions()
	if !opt.Shelf || opt.Progress || opt.Highlights {
		t.Error("shelf import changed sharing permissions")
	}
	request(t, h, "PUT", "/api/settings/hardcover", `{"removeToken":true}`, 200)
	opt, _ = s.hardcoverOptions()
	if opt.Shelf {
		t.Error("disconnected account should stop shelf import")
	}
}

func TestChangeCancelsProviderRequest(t *testing.T) {
	s, h := fixture(t, Config{Data: t.TempDir()})
	if err := s.publish(catalog.Library{Items: []catalog.Item{{ID: "a", Kind: "book", Goodreads: 123}}}); err != nil {
		t.Fatal(err)
	}
	started, finished := make(chan struct{}), make(chan struct{})
	s.lookups.readGoodreads = func(ctx context.Context, _ catalog.Item, _ metadata.Fields) (metadata.Book, error) {
		close(started)
		<-ctx.Done()
		return metadata.Book{Stars: 4.2}, nil // a late result must still be discarded
	}
	go func() {
		defer close(finished)
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/items/a/community", nil))
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("lookup did not start")
	}
	request(t, h, "PUT", "/api/settings/metadata/goodreads", `{"ratings":false}`, 200)
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("provider work not cancelled")
	}
	if len(s.cache) != 0 {
		t.Error("discarded fields cached after cancellation")
	}
}
