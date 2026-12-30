package hardcover

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
	"kavita/internal/catalog"
)

// Supplemental matches are for display only. They never supply a trusted
// HardcoverID for reading activity, even when the ISBN agrees.
func matchKey(b catalog.Item) string {
	sum := sha256.Sum256([]byte(b.Title + "\x00" + b.Author + "\x00" + b.ISBN))
	return hex.EncodeToString(sum[:])
}

var editionSuffix = regexp.MustCompile(`(?i)(?:,?\s+|\s*\()(?:\d+(?:st|nd|rd|th)|first|second|third|fourth) edition\)?$`)

func mainTitle(title string) string {
	title, _, _ = strings.Cut(title, ": ")
	return strings.TrimSpace(editionSuffix.ReplaceAllString(title, ""))
}
func canonical(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, norm.NFD.String(s))
}
func isbn(b catalog.Item) string {
	v := strings.NewReplacer("-", "", " ", "").Replace(strings.ToUpper(b.ISBN))
	if len(v) != 10 && len(v) != 13 {
		return ""
	}
	for i, r := range v {
		if (r < '0' || r > '9') && !(len(v) == 10 && i == 9 && r == 'X') {
			return ""
		}
	}
	return v
}

type candidate struct {
	tagBook
	Title         string
	Contributions []struct{ Author struct{ Name string } }
}
type tagEdition struct {
	ISBN10 string `json:"isbn_10"`
	ISBN13 string `json:"isbn_13"`
	Book   candidate
}
type matches struct {
	Editions []tagEdition
	Books    []candidate
}

func (m matches) selectBook(item catalog.Item) *tagBook {
	title := canonical(mainTitle(item.Title))
	if title == "" {
		return nil
	}
	var match *tagBook
	consider := func(b candidate) bool {
		if b.Slug == "" || canonical(mainTitle(b.Title)) != title {
			return true
		}
		if match != nil && match.Slug != b.Slug {
			return false
		}
		match = &b.tagBook
		return true
	}
	if n := isbn(item); n != "" {
		for _, e := range m.Editions {
			if (n == e.ISBN13 || n == e.ISBN10) && !consider(e.Book) {
				return nil
			}
		}
		if match != nil {
			return match
		}
	}
	author, rest, _ := strings.Cut(item.Author, ", ")
	if !knownAuthor(author) {
		return nil
	}
	for _, b := range m.Books {
		for _, p := range b.Contributions {
			name := canonical(p.Author.Name)
			if name == canonical(author) || (rest != "" && name == canonical(rest+" "+author)) {
				if !consider(b) {
					return nil
				}
				break
			}
		}
	}
	return match
}

func knownAuthor(author string) bool {
	switch canonical(author) {
	case "", "unknown", "anonymous", "various", "zamzar":
		return false
	default:
		return true
	}
}

const findTags = `query FindLibraryTags($numbers:[String!]!, $titles:[String!]!) {
    editions(where:{_or:[{isbn_13:{_in:$numbers}},{isbn_10:{_in:$numbers}}]},limit:500){
        isbn_13 isbn_10 book {title slug literary_type_id genres:cached_tags(path:"Genre")}
    }
    books(where:{title:{_in:$titles}},limit:500,order_by:{users_count:desc}){
        title slug literary_type_id genres:cached_tags(path:"Genre")
        contributions(limit:5){author{name}}
    }
}`

func (c *client) matchTags(ctx context.Context, db *sql.DB, items []catalog.Item, cutoff int64, pullGenres bool) error {
	// Send only public bibliographic identifiers and titles. Compare authors
	// locally and skip private filenames with no identifying metadata.
	pending := []catalog.Item{}
	seen := map[string]bool{}
	for _, b := range items {
		if b.Kind != "book" || b.Hardcover != "" || b.Title == "" ||
			(isbn(b) == "" && !knownAuthor(b.Author)) {
			continue
		}
		key := matchKey(b)
		if seen[key] {
			continue
		}
		seen[key] = true
		var recent bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM hardcover_tag_matches
            WHERE fingerprint=? AND checked>?)`, key, cutoff).Scan(&recent); err != nil {
			return err
		}
		if !recent {
			pending = append(pending, b)
		}
	}
	query := findTags
	if !pullGenres {
		query = strings.ReplaceAll(query, ` literary_type_id genres:cached_tags(path:"Genre")`, "")
	}
	for batch := range slices.Chunk(pending, 15) {
		numbers, titles := []string{}, []string{}
		for _, b := range batch {
			if n := isbn(b); n != "" {
				numbers = append(numbers, n)
			}
			if knownAuthor(b.Author) {
				titles = append(titles, b.Title)
				if short := mainTitle(b.Title); short != "" && short != b.Title {
					titles = append(titles, short)
				}
			}
		}
		var result matches
		if err := c.query(ctx, query, vars{"numbers": numbers, "titles": titles}, &result); err != nil {
			return err
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		for _, b := range batch {
			slug := ""
			if best := result.selectBook(b); best != nil {
				slug = best.Slug
				if pullGenres {
					labels, _ := json.Marshal(best.labels())
					_, err = tx.ExecContext(ctx, `INSERT INTO hardcover_tags(slug,labels,checked) VALUES(?,?,unixepoch())
                    ON CONFLICT(slug) DO UPDATE SET labels=excluded.labels,checked=excluded.checked`, slug, string(labels))
					if err != nil {
						tx.Rollback()
						return err
					}
				}
			}
			_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO hardcover_tag_matches VALUES(?,?,unixepoch())`, matchKey(b), slug)
			if err != nil {
				tx.Rollback()
				return err
			}
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
