package hardcover

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"kavita/internal/catalog"
	"kavita/internal/metadata"
)

// Hardcover shows a literary type followed by ranked genre chips. Use the
// supplied order, including ties, without splitting compound tags or inferring
// genres from the author, series, EPUB subjects or other library books.
type tagBook struct {
	Slug   string
	Type   int `json:"literary_type_id"`
	Genres []struct{ Tag string }
}

func (b tagBook) labels() []string {
	labels := make([]string, 0, 3)
	switch b.Type {
	case 1:
		labels = append(labels, "Fiction")
	case 2:
		labels = append(labels, "Nonfiction")
	}
	for _, g := range b.Genres {
		name := strings.TrimSpace(g.Tag)
		if name == "" || slices.ContainsFunc(labels, func(v string) bool { return strings.EqualFold(v, name) }) {
			continue
		}
		labels = append(labels, name)
		if len(labels) == 3 {
			break
		}
	}
	return labels
}

// Tags is independent of the optional write-only progress and quote export.
type Tags struct {
	ranked  map[string][]string
	matches map[string]string
}

func (tags Tags) Apply(items []catalog.Item) {
	for i, b := range items {
		if b.Kind != "book" {
			continue
		}
		if b.Hardcover == "" && len(tags.matches) > 0 {
			b.Hardcover = tags.matches[matchKey(b)]
			items[i].Hardcover = b.Hardcover
		}
		if labels, ok := tags.ranked[b.Hardcover]; ok && b.Hardcover != "" {
			items[i].Genres = labels
		}
	}
}

func CachedTags(ctx context.Context, db *sql.DB) (Tags, error) {
	if err := metadata.Init(ctx, db); err != nil {
		return Tags{}, err
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS hardcover_tags (
        slug TEXT PRIMARY KEY, labels TEXT, checked INTEGER NOT NULL);
        CREATE TABLE IF NOT EXISTS hardcover_tag_matches (
        fingerprint TEXT PRIMARY KEY, slug TEXT NOT NULL, checked INTEGER NOT NULL)`); err != nil {
		return Tags{}, err
	}
	rows, err := db.QueryContext(ctx, "SELECT slug,labels FROM hardcover_tags WHERE labels IS NOT NULL")
	if err != nil {
		return Tags{}, err
	}
	defer rows.Close()
	tags := Tags{ranked: map[string][]string{}, matches: map[string]string{}}
	for rows.Next() {
		var slug string
		var raw []byte
		if err := rows.Scan(&slug, &raw); err != nil {
			return Tags{}, err
		}
		var labels []string
		if json.Unmarshal(raw, &labels) == nil && len(labels) <= 3 {
			tags.ranked[slug] = labels
		}
	}
	if err = rows.Err(); err != nil {
		return Tags{}, err
	}
	rows, err = db.QueryContext(ctx, "SELECT fingerprint,slug FROM hardcover_tag_matches WHERE slug<>''")
	if err != nil {
		return Tags{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, slug string
		if err = rows.Scan(&key, &slug); err != nil {
			return Tags{}, err
		}
		tags.matches[key] = slug
	}
	return tags, rows.Err()
}

// ImportConnection copies only read settings. Publishing reading activity
// requires separate consent in Quilt.
func ImportConnection(ctx context.Context, legacy string) (string, bool, error) {
	source, err := catalog.OpenLegacy(legacy)
	if err != nil {
		return "", false, err
	}
	defer source.Close()
	var token string
	var shelf bool
	err = source.QueryRowContext(ctx, `SELECT json_extract(Value,'$.ApiKey'),
        coalesce(json_extract(Value,'$.SyncWantToRead'),0) FROM ServerSetting WHERE "Key"=1001`).Scan(&token, &shelf)
	if err != nil || token == "" {
		return "", false, errors.New("Hardcover metadata key unavailable")
	}
	return omitBearer(token), shelf, nil
}
func omitBearer(token string) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(token), "Bearer "))
}
func Verify(ctx context.Context, token string) (int, error) {
	c := client{url: apiURL, token: omitBearer(token)}
	var data struct{ Me []struct{ ID int } }
	if err := c.query(ctx, "query QuiltConnection { me { id } }", vars{}, &data); err != nil || len(data.Me) != 1 || data.Me[0].ID <= 0 {
		return 0, errors.New("could not verify Hardcover account")
	}
	return data.Me[0].ID, nil
}
