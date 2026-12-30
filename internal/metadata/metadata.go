// Package metadata contains the provider-independent cache and the fields the
// library owner chose to retrieve. No account secrets are stored here.
package metadata

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"html"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	Hardcover        = "hardcover"
	Goodreads        = "goodreads"
	HardcoverReviews = "hardcover-reviews" // fetched only on opening a book
	Lifetime         = 7 * 24 * time.Hour
)

type Fields int

const (
	Genres Fields = 1 << iota
	Ratings
	Descriptions
	Series
	Reviews
)

var Names = map[string]Fields{
	"genres":       Genres,
	"ratings":      Ratings,
	"descriptions": Descriptions,
	"series":       Series,
	"reviews":      Reviews,
}

func Supported(source string) Fields {
	switch source {
	case Hardcover:
		return Genres | Ratings | Descriptions | Series | Reviews
	case Goodreads:
		return Ratings | Descriptions | Reviews
	}
	return 0
}

func (f Fields) Has(field Fields) bool { return f&field == field }
func (f Fields) Options(source string) map[string]bool {
	options := map[string]bool{}
	for name, flag := range Names {
		if Supported(source).Has(flag) {
			options[name] = f.Has(flag)
		}
	}
	return options
}

type Review struct {
	Author string  `json:"author"`
	Stars  float64 `json:"stars,omitempty"`
	Text   string  `json:"text"`
}

type Book struct {
	Stars       float64  `json:"stars,omitempty"`
	RatingCount int      `json:"ratingCount,omitempty"`
	ReviewCount int      `json:"reviewCount,omitempty"`
	Summary     string   `json:"summary,omitempty"`
	Series      string   `json:"series,omitempty"`
	Number      float64  `json:"number,omitempty"`
	GoodreadsID int      `json:"goodreadsId,omitempty"`
	Reviews     []Review `json:"reviews,omitempty"`
}

type Key struct{ Source, Ref string }
type Entry struct {
	Book
	Fields  Fields
	Checked int64
}

func (e Entry) Fresh(fields Fields) bool {
	return e.Fields.Has(fields) && e.Checked > time.Now().Add(-Lifetime).Unix()
}

type Cache map[Key]Entry
type Preferences map[string]Fields

func Init(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS metadata_settings(
        source TEXT PRIMARY KEY, fields INTEGER NOT NULL);
        CREATE TABLE IF NOT EXISTS metadata_cache(
        source TEXT NOT NULL, ref TEXT NOT NULL, fields INTEGER NOT NULL,
        checked INTEGER NOT NULL, body BLOB NOT NULL, PRIMARY KEY (source,ref));`)
	return err
}

func LoadPreferences(ctx context.Context, db *sql.DB) (Preferences, error) {
	p := Preferences{Hardcover: Supported(Hardcover), Goodreads: Supported(Goodreads)}
	rows, err := db.QueryContext(ctx, "SELECT source,fields FROM metadata_settings")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var f Fields
		if err = rows.Scan(&key, &f); err != nil {
			return nil, err
		}
		p[key] = f & Supported(key)
	}
	return p, rows.Err()
}
func (p Preferences) Set(ctx context.Context, db *sql.DB, source string, f Fields) error {
	if Supported(source) == 0 || !Supported(source).Has(f) {
		return errors.New("unsupported selection")
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO metadata_settings(source,fields) VALUES(?,?)
        ON CONFLICT(source) DO UPDATE SET fields=excluded.fields`, source, f); err != nil {
		return err
	}
	p[source] = f
	return nil
}

func Read(ctx context.Context, db *sql.DB) (Cache, error) {
	rows, err := db.QueryContext(ctx, "SELECT source,ref,fields,checked,body FROM metadata_cache")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := Cache{}
	for rows.Next() {
		var key Key
		var entry Entry
		var raw []byte
		if err = rows.Scan(&key.Source, &key.Ref, &entry.Fields, &entry.Checked, &raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &entry.Book); err != nil {
			return nil, err
		}
		out[key] = entry
	}
	return out, rows.Err()
}

// Save updates only the fields requested in this refresh. The previous values
// for disabled fields stay dormant, with no new freshness credit.
func Save(ctx context.Context, tx *sql.Tx, key Key, fields Fields, b Book) (Entry, error) {
	var body []byte
	var old Book
	err := tx.QueryRowContext(ctx, "SELECT body FROM metadata_cache WHERE source=? AND ref=?", key.Source, key.Ref).Scan(&body)
	if err == nil {
		if err = json.Unmarshal(body, &old); err != nil {
			return Entry{}, err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return Entry{}, err
	}
	if fields.Has(Ratings) {
		old.Stars = Stars(b.Stars)
		old.RatingCount = max(0, b.RatingCount)
	}
	if fields.Has(Reviews) {
		old.Reviews = b.Reviews
		old.ReviewCount = max(0, b.ReviewCount)
		if !fields.Has(Ratings) {
			for i := range old.Reviews {
				old.Reviews[i].Stars = 0
			}
		}
	}
	if fields.Has(Descriptions) {
		old.Summary = b.Summary
	}
	if fields.Has(Series) {
		old.Series, old.Number = b.Series, b.Number
	}
	if b.GoodreadsID > 0 {
		old.GoodreadsID = b.GoodreadsID
	}
	body, err = json.Marshal(old)
	if err != nil {
		return Entry{}, err
	}
	now := time.Now().Unix()
	_, err = tx.ExecContext(ctx, `INSERT INTO metadata_cache(source,ref,fields,checked,body) VALUES(?,?,?,?,?)
        ON CONFLICT(source,ref) DO UPDATE SET fields=excluded.fields,checked=excluded.checked,body=excluded.body`, key.Source, key.Ref, fields, now, body)
	return Entry{old, fields, now}, err
}

var markup = regexp.MustCompile(`</?[a-zA-Z!][^>]*>`)

func Plain(s string, n int) string {
	return Trim(html.UnescapeString(markup.ReplaceAllString(s, " ")), n)
}
func Trim(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	v := string([]rune(s)[:n])
	if idx := strings.LastIndexByte(v, ' '); idx > len(v)*3/4 {
		v = v[:idx]
	}
	return strings.TrimRight(v, ".,:; …") + "…"
}
func Stars(v float64) float64 {
	if v > 0 && v <= 5 {
		return math.Round(v*100) / 100
	}
	return 0
}
