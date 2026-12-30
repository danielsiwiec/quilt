package hardcover

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"kavita/internal/catalog"
	"kavita/internal/metadata"
)

func TestReadFields(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Query string }
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
		}
		i := requests.Add(1)
		if strings.Contains(q.Query, "mutation") || strings.Contains(q.Query, "user_books") || strings.Contains(q.Query, "cached_tags") || strings.Contains(q.Query, "literary_type_id") {
			t.Error("unexpected field", q.Query)
		}
		if i == 1 && (strings.Contains(q.Query, "rating") || strings.Contains(q.Query, "book_mappings")) {
			t.Error("requested disabled fields")
		}
		if i == 2 && !strings.Contains(q.Query, "ratings_count") {
			t.Error("missing rating")
		}
		w.Write([]byte(`{"data":{"books":[{"slug":"tea","rating":4.153,"ratings_count":93,"description":"<p>Fresh &amp; hot</p>","featured_book_series":{"position":1.5,"series":{"name":"Cups"}}}]}}`))
	}))
	defer server.Close()
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	if _, err = CachedTags(ctx, db); err != nil {
		t.Fatal(err)
	}
	c := client{url: server.URL, token: "unused"}
	books := []catalog.Item{{Kind: "book", Hardcover: "tea"}}
	f := metadata.Descriptions | metadata.Series
	for _, fields := range []metadata.Fields{f, f, f | metadata.Ratings, f} {
		if err = c.refreshCatalog(ctx, db, books, fields, false, false); err != nil {
			t.Fatal(err)
		}
	}
	if requests.Load() != 2 {
		t.Error("cache miss", requests.Load())
	}
	cache, err := metadata.Read(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	b := cache[metadata.Key{Source: metadata.Hardcover, Ref: "tea"}].Book
	if b.Summary != "Fresh & hot" || b.Series != "Cups" || b.Number != 1.5 || b.Stars != 4.15 || b.RatingCount != 93 {
		t.Errorf("bad data %+v", b)
	}
	q := projection(metadata.Reviews)
	for _, required := range []string{"review_has_spoilers:{_eq:false}", "privacy_setting_id:{_eq:1}", "reviews_count"} {
		if !strings.Contains(q, required) {
			t.Error("reviews must be public and exclude flagged spoilers")
		}
	}
	if strings.Contains(q, "rating") {
		t.Error("ratings should be excluded")
	}
}
