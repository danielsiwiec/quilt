package hardcover

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"kavita/internal/catalog"
)

func TestTopThreeHardcoverTags(t *testing.T) {
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		var body struct {
			Query     string
			Variables struct{ Slugs []string }
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil ||
			!strings.HasPrefix(body.Query, "query ") || strings.Contains(body.Query, "mutation") ||
			!strings.Contains(body.Query, `cached_tags(path:"Genre")`) ||
			!slices.Equal(body.Variables.Slugs, []string{"night-watch", "manual", "unknown", "empty"}) {
			t.Errorf("unexpected query: %+v", body)
		}
		if count.Load() > 1 {
			http.Error(w, "temporary failure", 503)
			return
		}
		w.Write([]byte(`{"data":{"books":[
            {"slug":"night-watch","literary_type_id":1,"genres":[{"tag":"Fantasy"},{"tag":"Humor"},{"tag":"Comedy & Humor"},{"tag":"Humour"},{"tag":"Science Fiction"}]},
            {"slug":"manual","literary_type_id":2,"genres":[{"tag":" Nonfiction "},{"tag":" "},{"tag":"Craft & Design"},{"tag":"History"}]},
            {"slug":"empty","literary_type_id":null,"genres":null}
        ]}}`))
	}))
	defer srv.Close()
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "reader.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	items := []catalog.Item{
		{Kind: "book", Hardcover: "night-watch", Genres: []string{"Science Fiction"}},
		{Kind: "book", Hardcover: "night-watch"},
		{Kind: "book", Hardcover: "manual"},
		{Kind: "book", Hardcover: "unknown", Genres: []string{"Existing Hardcover entry"}},
		{Kind: "book", Hardcover: "empty", Genres: []string{"Old"}},
		{Kind: "comic", Hardcover: "night-watch"},
		{Kind: "book"},
	}
	c := client{url: srv.URL, token: "test"}
	if _, err := CachedTags(ctx, db); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := c.refreshTags(ctx, db, items); err != nil {
			t.Fatal(err)
		}
	}
	if count.Load() != 1 {
		t.Fatal("cache miss")
	}
	if _, err = db.Exec("UPDATE hardcover_tags SET checked=0"); err != nil {
		t.Fatal(err)
	}
	if c.refreshTags(ctx, db, items) == nil {
		t.Fatal("missing failure")
	}
	tags, err := CachedTags(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	tags.Apply(items)
	for i, want := range [][]string{
		{"Fiction", "Fantasy", "Humor"}, {"Fiction", "Fantasy", "Humor"},
		{"Nonfiction", "Craft & Design", "History"}, {"Existing Hardcover entry"}, {}, {}, {},
	} {
		if !slices.Equal(want, items[i].Genres) {
			t.Errorf("item %d got %v, wanted %v", i, items[i].Genres, want)
		}
	}
}

func TestSupplementalTags(t *testing.T) {
	ctx := t.Context()
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "tags.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = CachedTags(ctx, db); err != nil {
		t.Fatal(err)
	}
	items := []catalog.Item{
		{Kind: "book", Title: "Birds: An Atlas", Author: "Someone Private", ISBN: "978-1-234567-89-7"},
		{Kind: "book", Title: "The Fiery Trial: Lincoln", Author: "Someone Private", ISBN: "9780393066180"},
		{Kind: "book", Title: "The Sea, 3rd Edition", Author: "Rose, Jane"},
		{Kind: "book", Title: "Twins", Author: "Jane Rose"},
		{Kind: "book", Title: "Wrong Author", Author: "Sam"},
		{Kind: "book", Title: "Private document", Author: "Unknown"},
		{Kind: "comic", Title: "Other", Author: "Jane Rose"},
	}
	var called atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called.Add(1)
		var body struct {
			Query     string
			Variables struct {
				Titles  []string
				Numbers []string
			}
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || strings.Contains(body.Query, "mutation") ||
			!slices.Contains(body.Variables.Numbers, "9781234567897") || !slices.Contains(body.Variables.Titles, "The Sea") ||
			slices.Contains(body.Variables.Titles, "Private document") || slices.Contains(body.Variables.Titles, "Other") {
			t.Error("unexpected request")
		}
		w.Write([]byte(`{"data":{"editions":[
           {"isbn_13":"9781234567897","book":{"title":"Birds","slug":"birds","literary_type_id":2,"genres":[{"tag":"Nature"}]}},
           {"isbn_13":"9780393066180","book":{"title":"This Fiery Trial","slug":"wrong-work","literary_type_id":1}}
        ],"books":[
           {"title":"The Sea","slug":"sea","literary_type_id":1,"contributions":[{"author":{"name":"Jane Rose"}}]},
           {"title":"Twins","slug":"twin1","contributions":[{"author":{"name":"Jane Rose"}}]},
           {"title":"Twins","slug":"twin2","contributions":[{"author":{"name":"Jane Rose"}}]},
           {"title":"Wrong Author","slug":"other","contributions":[{"author":{"name":"Not Sam"}}]}
        ]}}`))
	}))
	defer srv.Close()
	c := client{url: srv.URL, token: "fixture"}
	for range 2 {
		if err = c.refreshTags(ctx, db, items); err != nil {
			t.Fatal(err)
		}
	}
	tags, err := CachedTags(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	tags.Apply(items)
	if called.Load() != 1 || !slices.Equal(items[0].Genres, []string{"Nonfiction", "Nature"}) ||
		items[0].Hardcover != "birds" || items[0].HardcoverID != 0 || items[2].Hardcover != "sea" {
		t.Fatalf("unexpected matches: %v", items)
	}
	for _, i := range []int{1, 3, 4, 5, 6} {
		if items[i].Hardcover != "" {
			t.Errorf("incorrect match for %s", items[i].Title)
		}
	}
}
