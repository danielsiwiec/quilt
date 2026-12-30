// Package goodreads reads public shelf widgets without running their scripts
// or sending credentials. Private shelves can be imported from CSV in the UI.
package goodreads

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

type Book struct {
	ID     int    `json:"id,omitempty"`
	Title  string `json:"title"`
	Author string `json:"author"`
	Shelf  string `json:"shelf"`
	review string
}
type Shelves struct {
	Books      []Book   `json:"books"`
	Incomplete []string `json:"incomplete"`
}

var (
	widgetCode = regexp.MustCompile(`(?s)var\s+widget_code\s*=\s*'((?:[^'\\]|\\.)*)'`)
	escaped    = regexp.MustCompile(`\\(u[0-9a-fA-F]{4}|.)`)
	reviewID   = regexp.MustCompile(`/review/show/([0-9]+)`)
	coverID    = regexp.MustCompile(`/books/[0-9]+[a-z]*/([0-9]{1,10})\.`)
	ErrShelf   = errors.New("public shelf unavailable")
)

func attr(n *html.Node, key string) string {
	if n != nil {
		for _, a := range n.Attr {
			if a.Key == key {
				return a.Val
			}
		}
	}
	return ""
}
func child(n *html.Node, prefix, tag string) *html.Node {
	for outer := range n.Descendants() {
		if !strings.HasPrefix(attr(outer, "class"), prefix) {
			continue
		}
		for inner := range outer.Descendants() {
			if inner.Type == html.ElementNode && inner.Data == tag {
				return inner
			}
		}
	}
	return nil
}
func text(n *html.Node) string {
	if n == nil {
		return ""
	}
	var buf strings.Builder
	for c := range n.Descendants() {
		if c.Type == html.TextNode {
			buf.WriteString(c.Data)
		}
	}
	return strings.Join(strings.Fields(buf.String()), " ")
}

func parse(script, shelf string) ([]Book, bool, error) {
	match := widgetCode.FindStringSubmatch(script)
	if match == nil {
		return nil, false, ErrShelf
	}
	content := escaped.ReplaceAllStringFunc(match[1], func(s string) string {
		if len(s) == 6 {
			v, _ := strconv.ParseInt(s[2:], 16, 32)
			return string(rune(v))
		}
		if strings.Contains("nrt", s[1:]) {
			return " "
		}
		return s[1:]
	})
	root, err := html.Parse(strings.NewReader(content))
	if err != nil {
		return nil, false, ErrShelf
	}
	header, err := url.Parse(attr(child(root, "gr_custom_header_", "a"), "href"))
	if err != nil || header.Query().Get("shelf") != shelf {
		return nil, false, ErrShelf
	}
	var books []Book
	incomplete := false
	for el := range root.Descendants() {
		if !strings.HasPrefix(attr(el, "class"), "gr_custom_each_container_") {
			continue
		}
		link := child(el, "gr_custom_title_", "a")
		title := text(link)
		review := reviewID.FindStringSubmatch(attr(link, "href"))
		if title == "" || review == nil {
			incomplete = true
			continue
		}
		b := Book{Title: title, Author: text(child(el, "gr_custom_author_", "a")), Shelf: shelf, review: review[1]}
		if id := coverID.FindStringSubmatch(attr(child(el, "gr_custom_book_container_", "img"), "src")); id != nil {
			b.ID, _ = strconv.Atoi(id[1])
		}
		books = append(books, b)
	}
	return books, incomplete, nil
}

func Read(ctx context.Context, user int64) (Shelves, error) {
	client := &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var next time.Time
	return read(ctx, func(ctx context.Context, shelf, order string) (string, error) {
		if delay := time.Until(next); delay > 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(delay):
			}
		}
		next = time.Now().Add(1500 * time.Millisecond)
		// Only a numeric profile identifier reaches the fixed public endpoint.
		endpoint := fmt.Sprintf("https://www.goodreads.com/review/custom_widget/%d.quilt?shelf=%s&sort=date_added&order=%s&num_books=100&show_title=1&show_author=1&show_cover=1&cover_size=small&widget_id=%d", user, shelf, order, 100000000000+rand.Int64N(900000000000))
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return "", ErrShelf
		}
		req.Header.Set("User-Agent", "Quilt")
		resp, err := client.Do(req)
		if err != nil {
			return "", ErrShelf
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return "", ErrShelf
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		if err != nil {
			return "", ErrShelf
		}
		return string(body), nil
	})
}

func read(ctx context.Context, get func(context.Context, string, string) (string, error)) (Shelves, error) {
	result := Shelves{Books: []Book{}, Incomplete: []string{}}
	for _, shelf := range []string{"to-read", "currently-reading", "read"} {
		seen := map[string]bool{}
		incomplete := false
		for _, order := range []string{"d", "a"} {
			raw, err := get(ctx, shelf, order)
			if err != nil {
				return Shelves{}, err
			}
			entries, missing, err := parse(raw, shelf)
			if err != nil {
				return Shelves{}, err
			}
			incomplete = incomplete || missing
			overlap := 0
			for _, b := range entries {
				if seen[b.review] {
					overlap++
					continue
				}
				seen[b.review] = true
				result.Books = append(result.Books, b)
			}
			// A full widget may truncate a long shelf. Read the other end
			// too, and warn if there could still be a gap in the middle.
			if order == "a" && (overlap == 0 || overlap >= 100) {
				incomplete = true
			}
			if len(entries) < 100 {
				break
			}
		}
		if incomplete {
			result.Incomplete = append(result.Incomplete, shelf)
		}
	}
	return result, nil
}
