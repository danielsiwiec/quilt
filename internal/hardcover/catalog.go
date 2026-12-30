package hardcover

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"kavita/internal/catalog"
	"kavita/internal/metadata"
)

// All projections are selected from constants. No titles, author names or
// slugs are interpolated into the GraphQL document.
func projection(fields metadata.Fields) string {
	query := "slug"
	if fields.Has(metadata.Genres) {
		query += ` literary_type_id genres:cached_tags(path:"Genre")`
	}
	if fields.Has(metadata.Ratings) {
		query += " rating ratings_count"
	}
	if fields.Has(metadata.Descriptions) {
		query += " description"
	}
	if fields.Has(metadata.Series) {
		query += " featured_book_series {position series {name}}"
	}
	if fields.Has(metadata.Reviews) {
		query += ` reviews_count user_books(where:{privacy_setting_id:{_eq:1},has_review:{_eq:true},review_has_spoilers:{_eq:false}},order_by:[{likes_count:desc_nulls_last},{id:asc}],limit:3) {review_raw user {username}`
		if fields.Has(metadata.Ratings) {
			query += " rating"
		}
		query += " }"
	}
	return query
}

type catalogBook struct {
	tagBook
	Description string
	Rating      float64
	Ratings     int `json:"ratings_count"`
	Reviews     int `json:"reviews_count"`
	Featured    struct {
		Position float64
		Series   struct{ Name string }
	} `json:"featured_book_series"`
	Mappings []struct {
		ID string `json:"external_id"`
	} `json:"book_mappings"`
	Readers []struct {
		Raw    string `json:"review_raw"`
		User   struct{ Username string }
		Rating float64
	} `json:"user_books"`
}

func (b catalogBook) info() metadata.Book {
	out := metadata.Book{Stars: metadata.Stars(b.Rating), RatingCount: b.Ratings, ReviewCount: b.Reviews,
		Summary: metadata.Plain(b.Description, 6000), Series: metadata.Plain(b.Featured.Series.Name, 160)}
	if p := b.Featured.Position; p > 0 && p < 100000 {
		out.Number = p
	}
	if len(b.Mappings) > 0 {
		if n, err := strconv.Atoi(b.Mappings[0].ID); err == nil && n > 0 {
			out.GoodreadsID = n
		}
	}
	for _, r := range b.Readers {
		text := metadata.Plain(r.Raw, 340)
		author := metadata.Trim(r.User.Username, 72)
		if text == "" || author == "" || strings.Contains(strings.ToLower(text), "spoiler") {
			continue
		}
		out.Reviews = append(out.Reviews, metadata.Review{Author: author, Stars: metadata.Stars(r.Rating), Text: text})
		if len(out.Reviews) == 2 {
			break
		}
	}
	return out
}

// Only the catalog fields use a bulk refresh. Reviews are loaded on demand.
func RefreshCatalog(ctx context.Context, db *sql.DB, items []catalog.Item, token string, fields metadata.Fields, linkGoodreads, force bool) error {
	if fields == 0 {
		return nil
	}
	if token == "" {
		return errors.New("Hardcover metadata key unavailable")
	}
	c := client{url: apiURL, token: omitBearer(token)}
	return c.refreshCatalog(ctx, db, items, fields, linkGoodreads, force)
}
func (c *client) refreshTags(ctx context.Context, db *sql.DB, items []catalog.Item) error {
	return c.refreshCatalog(ctx, db, items, metadata.Genres, false, false)
}

func (c *client) refreshCatalog(ctx context.Context, db *sql.DB, items []catalog.Item, fields metadata.Fields, linkGoodreads, force bool) error {
	cutoff := time.Now().Add(-metadata.Lifetime).Unix()
	if force {
		cutoff = time.Now().Unix() + 1
	}
	if err := c.matchTags(ctx, db, items, cutoff, fields.Has(metadata.Genres)); err != nil {
		return err
	}
	fields &^= metadata.Reviews
	if fields == 0 {
		return nil
	}
	tags, err := CachedTags(ctx, db)
	if err != nil {
		return err
	}
	items = slices.Clone(items)
	tags.Apply(items)

	// An updated selection should fill newly requested fields immediately,
	// even when the last automatic refresh was less than a week ago.
	fresh := map[string]metadata.Fields{}
	rows, err := db.QueryContext(ctx, `SELECT slug,? FROM hardcover_tags WHERE checked>?
        UNION ALL SELECT ref,fields FROM metadata_cache WHERE source=? AND checked>?`,
		metadata.Genres, cutoff, metadata.Hardcover, cutoff)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var slug string
		var f metadata.Fields
		if err = rows.Scan(&slug, &f); err != nil {
			return err
		}
		fresh[slug] |= f
	}
	if err = rows.Err(); err != nil {
		return err
	}
	var pending []string
	for _, b := range items {
		if b.Kind == "book" && b.Hardcover != "" && !fresh[b.Hardcover].Has(fields) {
			pending = append(pending, b.Hardcover)
			fresh[b.Hardcover] = fields
		}
	}
	columns := projection(fields)
	if linkGoodreads {
		columns += ` book_mappings(where:{platform_id:{_eq:1},verified:{_eq:true}},order_by:{id:asc},limit:1){external_id}`
	}
	for slugs := range slices.Chunk(pending, 40) {
		var result struct{ Books []catalogBook }
		if err = c.query(ctx, `query QuiltCatalog($slugs:[String!]!) {
            books(where:{slug:{_in:$slugs}}) { `+columns+` }
        }`, vars{"slugs": slugs}, &result); err != nil {
			return err
		}
		if err = saveBatch(ctx, db, slugs, result.Books, fields); err != nil {
			return err
		}
	}
	return nil
}

func saveBatch(ctx context.Context, db *sql.DB, slugs []string, books []catalogBook, fields metadata.Fields) error {
	found := map[string]catalogBook{}
	for _, b := range books {
		found[b.Slug] = b
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, slug := range slugs {
		b, ok := found[slug]
		if fields.Has(metadata.Genres) {
			var raw []byte
			if ok {
				raw, _ = json.Marshal(b.labels())
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO hardcover_tags(slug,labels,checked)
                VALUES(?,?,unixepoch()) ON CONFLICT(slug) DO UPDATE
                SET labels=COALESCE(excluded.labels,labels),checked=excluded.checked`, slug, raw); err != nil {
				return err
			}
		}
		// Missing responses never erase a previous successful lookup.
		if f := fields &^ metadata.Genres; f != 0 && ok {
			if _, err = metadata.Save(ctx, tx, metadata.Key{Source: metadata.Hardcover, Ref: slug}, f, b.info()); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func Reviews(ctx context.Context, token, slug string, fields metadata.Fields) (metadata.Book, error) {
	if token == "" || slug == "" || !fields.Has(metadata.Reviews) {
		return metadata.Book{}, errors.New("Hardcover reviews unavailable")
	}
	c := client{url: apiURL, token: omitBearer(token)}
	var data struct{ Books []catalogBook }
	q := `query QuiltReviews($slug:String!){ books(where:{slug:{_eq:$slug}},limit:1){ ` + projection(fields&(metadata.Ratings|metadata.Reviews)) + ` }}`
	if err := c.query(ctx, q, vars{"slug": slug}, &data); err != nil {
		return metadata.Book{}, err
	}
	if len(data.Books) != 1 || data.Books[0].Slug != slug {
		return metadata.Book{}, errors.New("Hardcover book missing")
	}
	return data.Books[0].info(), nil
}
