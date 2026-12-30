package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"kavita/internal/catalog"
	"kavita/internal/metadata"
)

func TestMetadataControls(t *testing.T) {
	cfg := Config{Data: t.TempDir(), DeviceKey: "operator123"}
	s, web := fixture(t, cfg)
	const gh = "/api/settings/metadata/goodreads"
	const hc = "/api/settings/metadata/hardcover"
	const detail = "/api/items/test/community"
	book := catalog.Item{ID: "test", Title: "One", Kind: "book", Hardcover: "one", HardcoverStars: 4, ISBN: "0123456789", Summary: "Local", Genres: []string{"Fiction", "Fantasy", "Humor"}}
	lib := catalog.Library{Items: []catalog.Item{book}, Genres: []string{"Fantasy"}}
	if err := s.publish(lib); err != nil {
		t.Fatal(err)
	}
	if err := s.saveHardcover(hardcoverOptions{Auto: true, Token: "private", Account: 2}); err != nil {
		t.Fatal(err)
	}
	_, dev, err := s.Handlers()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{gh, hc, detail} {
		request(t, dev, "GET", p, "", 404)
	}
	request(t, web, "GET", gh+"/unknown", "", 404)
	request(t, web, "PUT", gh, `{"genres":true}`, 400)
	request(t, web, "PUT", gh, `{"reviews":null}`, 400)
	request(t, web, "PUT", hc, `{"reviews":true,"export":true}`, 400)
	request(t, web, "PUT", hc, `{}`, 400)
	request(t, web, "GET", "/api/items/missing/community", "", 404)
	var hcCalls, grCalls atomic.Int32
	s.lookups.readGoodreads = func(ctx context.Context, b catalog.Item, f metadata.Fields) (metadata.Book, error) {
		grCalls.Add(1)
		if b.ISBN != "0123456789" {
			t.Error("invalid edition")
		}
		return metadata.Book{GoodreadsID: 91, Stars: 4.7, Summary: "New summary", Reviews: []metadata.Review{{Author: "Bee", Text: "Great story", Stars: 5}}}, nil
	}
	s.lookups.readHardcover = func(ctx context.Context, token, slug string, f metadata.Fields) (metadata.Book, error) {
		hcCalls.Add(1)
		if token != "private" || slug != "one" || !f.Has(metadata.Reviews) {
			t.Error("invalid connection")
		}
		return metadata.Book{Reviews: []metadata.Review{{Author: "Cat", Text: "A classic", Stars: 4}}}, nil
	}
	request(t, web, "PUT", "/api/items/test/wanted", `{"wanted":true}`, 204)
	request(t, web, "PUT", "/api/items/test/progress", `{"page":8,"fraction":0.5,"updated":8}`, 204)
	for i := range 2 {
		w := request(t, web, "GET", detail, "", 200)
		body := w.Body.String()
		if strings.Contains(body, "private") || !strings.Contains(body, "Great story") || !strings.Contains(body, "A classic") || strings.Contains(body, `"updated":true`) != (i == 0) {
			t.Error("bad community result", body)
		}
	}
	b, _ := s.get("test")
	if b.Summary != "New summary" || b.GoodreadsStars != 4.7 || b.Goodreads != 91 || !b.State.Wanted || b.State.Progress.Page != 8 {
		t.Errorf("bad merged book %+v", b)
	}
	req := request(t, web, "GET", "/api/library", "", 200)
	if strings.Contains(req.Body.String(), "Great story") {
		t.Error("community reviews inflated catalog")
	}
	request(t, web, "PUT", hc, `{"ratings":false,"genres":false,"reviews":false}`, 200)
	request(t, web, "PUT", gh, `{"ratings":false,"descriptions":false}`, 200)
	body := request(t, web, "GET", detail, "", 200).Body.String()
	if strings.Contains(body, "A classic") || strings.Contains(body, "stars") || !strings.Contains(body, "Great story") {
		t.Error("disabled fields returned", body)
	}
	request(t, web, "PUT", gh, `{"reviews":false}`, 200)
	if body = request(t, web, "GET", detail, "", 200).Body.String(); !strings.Contains(body, `"sources":[]`) {
		t.Error(body)
	}
	if hcCalls.Load() != 1 || grCalls.Load() != 1 {
		t.Error("uncached provider requests")
	}
	b, _ = s.get("test")
	if b.HardcoverStars != 0 || b.GoodreadsStars != 0 || b.Summary != "Local" || len(b.Genres) > 0 || len(s.Genres()) > 0 {
		t.Error("disabled provider data remains")
	}
	opt, err := s.hardcoverOptions()
	if err != nil || opt.Progress || opt.Highlights {
		t.Error("unexpected export")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.publish(lib); err != nil {
		t.Fatal(err)
	}
	web, _, err = s.Handlers()
	if err != nil {
		t.Fatal(err)
	}
	if text := request(t, web, "GET", gh, "", 200).Body.String(); strings.Contains(text, "true") {
		t.Error("fields not persisted")
	}
	request(t, web, "PUT", gh, `{"reviews":true,"ratings":true,"descriptions":true}`, 200)
	request(t, web, "PUT", hc, `{"genres":true}`, 200)
	b, _ = s.get("test")
	if b.Summary != "New summary" || b.GoodreadsStars != 4.7 || b.State.Progress.Page != 8 || !b.State.Wanted || len(b.Genres) != 3 {
		t.Error("cache or progress lost")
	}
	s.lookups.readGoodreads = func(context.Context, catalog.Item, metadata.Fields) (metadata.Book, error) {
		grCalls.Add(1)
		return metadata.Book{}, errors.New("private error text")
	}
	key := metadata.Key{Source: metadata.Goodreads, Ref: "/book/isbn/0123456789"}
	entry := s.cache[key]
	entry.Checked = 1
	s.cache[key] = entry
	for range 2 {
		w := request(t, web, "GET", detail, "", 200)
		var data struct{ Sources []communitySource }
		if json.Unmarshal(w.Body.Bytes(), &data) != nil || len(data.Sources) != 1 || !data.Sources[0].Unavailable || len(data.Sources[0].Reviews) != 1 || strings.Contains(w.Body.String(), "private") {
			t.Error("provider outage should preserve cached reviews")
		}
	}
	if grCalls.Load() != 2 {
		t.Error("repeated request during provider outage")
	}
}

func TestMetadataSeries(t *testing.T) {
	s, _ := fixture(t, Config{Data: t.TempDir()})
	lib := catalog.Library{Items: []catalog.Item{
		{Kind: "book", ID: "a", Title: "Tea", Hardcover: "tea"},
		{Kind: "book", ID: "b", Title: "Cake", Hardcover: "cake"},
		{Kind: "book", ID: "c", Title: "Short story", Hardcover: "story"},
	}}
	for ref, info := range map[string]metadata.Book{
		"tea": {Series: "High tea", Number: 1}, "cake": {Series: "High tea", Number: 2}, "story": {Series: "Stories", Number: 1},
	} {
		s.cache[metadata.Key{Source: metadata.Hardcover, Ref: ref}] = metadata.Entry{Book: info}
	}
	if err := s.publish(lib); err != nil {
		t.Fatal(err)
	}
	if s.items[0].Series != "High tea" || s.items[1].Number != 2 || s.items[2].Series != "" || s.items[2].Number != 0 {
		t.Error("incorrect grouping")
	}
	s.prefs[metadata.Hardcover] &^= metadata.Series
	s.applyMetadata()
	if s.items[0].Series != "" || s.items[1].Series != "" {
		t.Error("series overlay retained")
	}
}
