// Package hardcover reads book metadata and optionally exports local reading changes.
package hardcover

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"kavita/internal/catalog"
)

// Sync is opt-in. The token enables progress export, while sharing private
// highlight text requires an additional explicit switch. Comments stay local.
func Sync(ctx context.Context, db *sql.DB, items []catalog.Item, token string, highlights bool) error {
	token = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(token), "Bearer "))
	if token == "" {
		return nil
	}
	c := client{url: apiURL, token: token, interval: 1100 * time.Millisecond}
	return c.sync(ctx, db, items, highlights)
}

type change struct {
	percent int // tenths of a percent, 1000 only for finished books
	notes   []catalog.Note
}

func progressKey(book int) string    { return fmt.Sprintf("book:%d", book) }
func quoteKey(n catalog.Note) string { return "note:" + n.ID }

// Only local overrides create outbound work. This prevents a first run from
// uploading the entire imported library or an existing Kindle highlights dump.
func pending(ctx context.Context, db *sql.DB, items []catalog.Item, highlights bool) (map[int]*change, error) {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS hardcover_exports (key TEXT PRIMARY KEY, sent INTEGER NOT NULL)`); err != nil {
		return nil, err
	}
	done := map[string]int{}
	// Page turns are frequent. Keep the progress receipts small and let
	// SQLite exclude already shared quotes before reading their text.
	rows, err := db.QueryContext(ctx, "SELECT key,sent FROM hardcover_exports WHERE key GLOB 'book:*'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var value int
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		done[key] = value
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	books := make(map[string]*catalog.Item, len(items))
	for i := range items {
		item := &items[i]
		if item.Kind == "book" && item.HardcoverID > 0 {
			books[item.ID] = item
		}
	}
	jobs := map[int]*change{}
	job := func(id int) *change {
		if jobs[id] == nil {
			jobs[id] = new(change)
		}
		return jobs[id]
	}
	rows, err = db.QueryContext(ctx, "SELECT id,progress FROM reading WHERE progress IS NOT NULL")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var data []byte
		if err := rows.Scan(&id, &data); err != nil {
			return nil, err
		}
		b, ok := books[id]
		var p catalog.Progress
		if !ok || json.Unmarshal(data, &p) != nil || p.Updated < b.State.Progress.Updated || p.Fraction < .01 || p.Fraction > 1 {
			continue
		}
		percent := min(999, int(math.Round(p.Fraction*1000)))
		if p.Fraction == 1 {
			percent = 1000
		}
		if percent > done[progressKey(b.HardcoverID)] {
			j := job(b.HardcoverID)
			j.percent = max(j.percent, percent)
		}
	}
	if err := rows.Err(); err != nil || !highlights {
		return jobs, err
	}
	rows, err = db.QueryContext(ctx, `SELECT body FROM notes WHERE body IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM hardcover_exports WHERE key = 'note:' || notes.id AND sent != 0)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var n catalog.Note
		if json.Unmarshal(data, &n) != nil || n.ID == "" || strings.TrimSpace(n.Text) == "" {
			continue
		}
		if b, ok := books[n.ItemID]; ok {
			j := job(b.HardcoverID)
			j.notes = append(j.notes, n)
		}
	}
	return jobs, rows.Err()
}

func (c *client) sync(ctx context.Context, db *sql.DB, items []catalog.Item, highlights bool) error {
	jobs, err := pending(ctx, db, items, highlights)
	if err != nil {
		return err
	}
	mark := func(key string, value int) error {
		_, err := db.ExecContext(ctx, "INSERT OR REPLACE INTO hardcover_exports(key,sent) VALUES(?,?)", key, value)
		return err
	}
	// Progress goes first so a missing journal permission cannot block it.
	for _, book := range slices.Sorted(maps.Keys(jobs)) {
		j := jobs[book]
		if j.percent == 0 {
			continue
		}
		if err := c.progress(ctx, book, j.percent); err != nil {
			return err
		}
		if err := mark(progressKey(book), j.percent); err != nil {
			return err
		}
	}
	for book, j := range jobs {
		if len(j.notes) == 0 {
			continue
		}
		if err := c.quotes(ctx, book, j.notes, mark); err != nil {
			return err
		}
	}
	return nil
}
