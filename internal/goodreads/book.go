package goodreads

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
	"kavita/internal/catalog"
	"kavita/internal/metadata"
)

var (
	bookID      = regexp.MustCompile(`^/book/show/([1-9][0-9]*)(?:[.-][^/]*)?/?$`)
	bookISBN    = regexp.MustCompile(`^(?:[0-9]{9}[0-9X]|[0-9]{13})$`)
	ratingLabel = regexp.MustCompile(`(?i)(\d(?:\.\d+)?) (?:out of 5|stars?)`)
	errBook     = errors.New("Goodreads book unavailable")
)

// Only known edition identifiers or ISBNs leave the server. Neither arbitrary
// URLs nor reader-supplied search strings are accepted.
func Reference(b catalog.Item) string {
	if b.Goodreads > 0 {
		return "/book/show/" + strconv.Itoa(b.Goodreads)
	}
	for _, isbn := range []string{b.ISBN, b.GoodreadsISBN} {
		number := strings.NewReplacer("-", "", " ", "").Replace(strings.ToUpper(isbn))
		if bookISBN.MatchString(number) {
			return "/book/isbn/" + number
		}
	}
	return ""
}

func canonicalID(u *url.URL) int {
	if u == nil || u.Scheme != "https" || u.Host != "www.goodreads.com" || u.User != nil || u.RawPath != "" {
		return 0
	}
	m := bookID.FindStringSubmatch(u.Path)
	if m == nil {
		return 0
	}
	id, err := strconv.Atoi(m[1])
	if err != nil {
		return 0
	}
	return id
}

var publicBookClient = &http.Client{
	Timeout: 12 * time.Second,
	CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) > 3 || canonicalID(r.URL) == 0 {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

func Lookup(ctx context.Context, b catalog.Item, fields metadata.Fields) (metadata.Book, error) {
	ref := Reference(b)
	if ref == "" || fields&metadata.Supported(metadata.Goodreads) == 0 {
		return metadata.Book{}, errBook
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.goodreads.com"+ref, nil)
	if err != nil {
		return metadata.Book{}, errBook
	}
	req.Header.Set("User-Agent", "Quilt/1.0 (personal library)")
	req.Header.Set("Accept", "text/html")
	resp, err := publicBookClient.Do(req)
	if err != nil {
		return metadata.Book{}, errBook
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return metadata.Book{}, errBook
	}
	return parseBook(io.LimitReader(resp.Body, 4<<20), fields, canonicalID(resp.Request.URL))
}

func hasClass(n *html.Node, class string) bool {
	return n != nil && slices.Contains(strings.Fields(attr(n, "class")), class)
}

func byClass(n *html.Node, class string) *html.Node {
	if n != nil {
		for child := range n.Descendants() {
			if hasClass(child, class) {
				return child
			}
		}
	}
	return nil
}

func formatted(n *html.Node) string {
	root := byClass(n, "Formatted")
	if root == nil {
		return ""
	}
	var buf strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.TextNode {
			buf.WriteString(node.Data)
			return
		}
		if node.Type != html.ElementNode {
			return
		}
		switch node.Data {
		case "script", "noscript", "style", "template", "button":
			return
		}
		if attr(node, "aria-hidden") == "true" || strings.Contains(strings.ToLower(attr(node, "class")), "spoiler") {
			return
		}
		for _, a := range node.Attr {
			if a.Key == "hidden" {
				return
			}
		}
		if node.Data == "br" || node.Data == "p" {
			buf.WriteByte(' ')
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return buf.String()
}

func parseBook(src io.Reader, fields metadata.Fields, id int) (metadata.Book, error) {
	doc, err := html.Parse(src)
	if err != nil {
		return metadata.Book{}, errBook
	}
	var out metadata.Book
	var schema struct {
		Type            string `json:"@type"`
		Name            string
		AggregateRating struct {
			RatingValue              float64
			RatingCount, ReviewCount int
		}
	}
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		if n.Data == "link" && attr(n, "rel") == "canonical" {
			if u, err := url.Parse(attr(n, "href")); err == nil && canonicalID(u) > 0 {
				id = canonicalID(u)
			}
		}
		if n.Data == "script" && attr(n, "type") == "application/ld+json" && n.FirstChild != nil && schema.Type != "Book" {
			if json.Unmarshal([]byte(n.FirstChild.Data), &schema) != nil {
				schema.Type = ""
			}
		}
		if fields.Has(metadata.Descriptions) && attr(n, "data-testid") == "description" {
			out.Summary = metadata.Trim(formatted(n), 6000)
		}
		if !fields.Has(metadata.Reviews) || len(out.Reviews) >= 2 || n.Data != "article" || !hasClass(n, "ReviewCard") {
			continue
		}
		var review metadata.Review
		review.Author = metadata.Trim(text(byClass(n, "ReviewerProfile__name")), 72)
		content := byClass(n, "ReviewText__content")
		if content == nil || review.Author == "" || strings.Contains(strings.ToLower(text(content)), "spoiler") {
			continue
		}
		review.Text = metadata.Trim(formatted(content), 340)
		if review.Text == "" {
			continue
		}
		if fields.Has(metadata.Ratings) {
			if m := ratingLabel.FindStringSubmatch(attr(byClass(n, "RatingStars"), "aria-label")); m != nil {
				stars, _ := strconv.ParseFloat(m[1], 64)
				review.Stars = metadata.Stars(stars)
			}
		}
		out.Reviews = append(out.Reviews, review)
	}
	if schema.Type != "Book" || schema.Name == "" || id <= 0 {
		return metadata.Book{}, errBook
	}
	out.GoodreadsID = id
	if fields.Has(metadata.Ratings) {
		out.Stars = metadata.Stars(schema.AggregateRating.RatingValue)
		out.RatingCount = schema.AggregateRating.RatingCount
	}
	if fields.Has(metadata.Reviews) {
		out.ReviewCount = schema.AggregateRating.ReviewCount
	}
	return out, nil
}
