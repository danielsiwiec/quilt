package hardcover

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"

	"kavita/internal/catalog"
)

var library = []catalog.Item{
	{Kind: "book", ID: "first", HardcoverID: 42},
	{Kind: "book", ID: "copy", HardcoverID: 42},
	{Kind: "book", ID: "unknown"},
	{Kind: "magazine", ID: "mag", HardcoverID: 44},
	{Kind: "book", ID: "imported", HardcoverID: 45, State: catalog.State{Progress: catalog.Progress{Fraction: .7, Updated: 200}}},
}

func exec(t *testing.T, db *sql.DB, sql string) {
	t.Helper()
	if _, err := db.Exec(sql); err != nil {
		t.Fatal(err)
	}
}

func database(t *testing.T) *sql.DB {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	exec(t, db, `CREATE TABLE reading(id TEXT PRIMARY KEY,progress TEXT);
 CREATE TABLE notes(id TEXT PRIMARY KEY,body TEXT);
 INSERT INTO reading VALUES('first','{"fraction":0.005}'),('unknown','{"fraction":1}'),('mag','{"fraction":1}'),('imported','{"fraction":0.4,"updated":100}');
 INSERT INTO notes VALUES('n','{"id":"n","itemId":"first","text":"Selected text","comment":"private comment","updated":1750000000}'),('old',NULL);`)
	return db
}

const (
	emptyShelf   = `{"data":{"me":[{"id":10,"user_books":[]}]}}`
	readingShelf = `{"data":{"me":[{"id":10,"user_books":[{"id":21,"status_id":2,"user_book_reads":[{"id":22,"progress":10,"edition_id":14,"edition":{"pages":200},"started_at":"2025-04-03"}]}]}]}}`
	saved        = `{"data":{"saved":{"id":21,"error":null}}}`
)

type step struct {
	operation, response string
	want                []string
}

// The only requests in these tests go to this local HTTP fixture.
func run(t *testing.T, db *sql.DB, highlights bool, steps ...step) error {
	t.Helper()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls >= len(steps) {
			t.Error("unexpected request")
			w.WriteHeader(500)
			return
		}
		current := steps[calls]
		calls++
		body, _ := io.ReadAll(r.Body)
		var payload struct{ Query string }
		if json.Unmarshal(body, &payload) != nil || !strings.Contains(payload.Query, current.operation) {
			t.Errorf("expected %s, got %s", current.operation, body)
		}
		if r.Header.Get("Authorization") != "Bearer fixture" || strings.Contains(string(body), "private comment") {
			t.Error("incorrect credential or leaked comment")
		}
		for _, want := range current.want {
			if !strings.Contains(string(body), want) {
				t.Errorf("%s missing from %s", want, body)
			}
		}
		io.WriteString(w, current.response)
	}))
	c := client{url: server.URL, token: "fixture"}
	err := c.sync(t.Context(), db, library, highlights)
	server.Close()
	if calls != len(steps) {
		t.Fatalf("expected %d calls, got %d (%v)", len(steps), calls, err)
	}
	return err
}

func TestProgressExport(t *testing.T) {
	db := database(t)
	if err := Sync(t.Context(), nil, library, "", true); err != nil {
		t.Fatal(err)
	}
	if err := run(t, db, false); err != nil {
		t.Fatal(err)
	}
	exec(t, db, `INSERT OR REPLACE INTO reading VALUES('first','{"fraction":0.2}'),('copy','{"fraction":0.431}');`)
	if err := run(t, db, false,
		step{"user_books", emptyShelf, []string{`"book":42`}},
		step{"insert_user_book(", saved, []string{`"status":2`}},
		step{"user_books", readingShelf, nil},
		step{"update_user_book_read", saved, []string{`"progress":43.1`, `"progress_pages":86`, `"edition_id":14`, `"started_at":"2025-04-03"`, `"id":22`}},
	); err != nil {
		t.Fatal(err)
	}
	if err := run(t, db, false); err != nil {
		t.Fatal(err)
	}
	exec(t, db, `UPDATE reading SET progress='{"fraction":1}' WHERE id='first'`)
	if err := run(t, db, false,
		step{"user_books", readingShelf, nil}, step{"update_user_book(", saved, []string{`"status":3`, `"id":21`}},
	); err != nil {
		t.Fatal(err)
	}
}

func TestProgressNeverMovesBack(t *testing.T) {
	for _, shelf := range []string{readingShelf, strings.Replace(readingShelf, `"status_id":2`, `"status_id":3`, 1), strings.Replace(readingShelf, `"status_id":2`, `"status_id":4`, 1)} {
		db := database(t)
		exec(t, db, `UPDATE reading SET progress='{"fraction":0.05}' WHERE id='first'`)
		if err := run(t, db, false, step{"user_books", shelf, nil}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPrivateHighlights(t *testing.T) {
	db := database(t)
	identity := step{"me{id}", `{"data":{"me":[{"id":10}]}}`, nil}
	journal := step{"reading_journals", `{"data":{"reading_journals":[]}}`, []string{`"book":42`, `"user":10`}}
	quote := step{"insert_reading_journal", saved, []string{`"privacy_setting_id":3`, `"entry":"Selected text"`, `"event":"quote"`, `"book_id":42`}}
	if err := run(t, db, true, identity, journal, quote); err != nil {
		t.Fatal(err)
	}
	if err := run(t, db, true); err != nil {
		t.Fatal(err)
	}
	// A lost acknowledgement must not duplicate a quote already on Hardcover.
	exec(t, db, "DELETE FROM hardcover_exports")
	existing := step{"reading_journals", `{"data":{"reading_journals":[{"id":111,"entry":"Selected  text"}]}}`, nil}
	if err := run(t, db, true, identity, existing, journal); err != nil {
		t.Fatal(err)
	}
	if err := run(t, db, true); err != nil {
		t.Fatal(err)
	}
}

func TestFailureDoesNotMarkSent(t *testing.T) {
	db := database(t)
	exec(t, db, `UPDATE reading SET progress='{"fraction":0.5}' WHERE id='first'`)
	shelf := step{"user_books", readingShelf, nil}
	failure := step{"update_user_book_read", `{"data":{"saved":{"id":21,"error":"sensitive detail"}}}`, nil}
	if err := run(t, db, false, shelf, failure); err == nil || strings.Contains(err.Error(), "sensitive detail") {
		t.Fatal("unsafe response handling")
	}
	if err := run(t, db, false, shelf, step{"update_user_book_read", saved, nil}); err != nil {
		t.Fatal(err)
	}
}
