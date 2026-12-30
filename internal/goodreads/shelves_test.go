package goodreads

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func widget(shelf string, start, count int) string {
	var b strings.Builder
	fmt.Fprintf(&b, `var widget_code = '<div class="gr_custom_header_7"><a href="https://www.goodreads.com/review/list/7?sort=added&amp;shelf=%s">Reading</a></div>\n`, shelf)
	for i := start; i < start+count; i++ {
		fmt.Fprintf(&b, `<div class="gr_custom_each_container_7">
        <div class="gr_custom_book_container_7"><a><img src="https:\/\/images.example.org\/books\/12345s\/%d.jpg"></a></div>
        <div class="gr_custom_title_7"><a href="/review/show/%d">A \u201cBook\u201d &amp; Someone\'s Story</a></div>
        <div class="gr_custom_author_7">by <a>John Doe</a></div>
        </div>`, i, i)
	}
	return b.String() + "'; document.write(widget_code)"
}

func TestPublicWidget(t *testing.T) {
	entries, incomplete, err := parse(widget("to-read", 123, 1), "to-read")
	if err != nil || incomplete || len(entries) != 1 || entries[0].ID != 123 || entries[0].Title != "A “Book” & Someone's Story" || entries[0].Shelf != "to-read" || entries[0].Author != "John Doe" {
		t.Fatalf("invalid entries %+v, %v", entries, err)
	}
	_, incomplete, err = parse(strings.ReplaceAll(widget("read", 3, 1), "review/show", "bad"), "read")
	if err != nil || !incomplete {
		t.Fatal("unrecognizable item must cause partial result")
	}
	for _, bad := range []string{widget("to-read", 1, 1), "not a widget", "var widget_code = '<p>blocked</p>'"} {
		if _, _, err := parse(bad, "read"); err == nil {
			t.Fatal("unexpected response should not create matches")
		}
	}
}
func TestShelfLimitsAndOverlap(t *testing.T) {
	visits := 0
	result, err := read(t.Context(), func(_ context.Context, shelf, order string) (string, error) {
		visits++
		switch shelf {
		case "currently-reading":
			return widget(shelf, 201, 2), nil
		case "read":
			if order == "a" {
				return widget(shelf, 51, 100), nil
			}
		case "to-read":
			if order == "a" {
				return widget(shelf, 101, 100), nil
			}
		}
		return widget(shelf, 1, 100), nil
	})
	if err != nil || visits != 5 || len(result.Books) != 352 || len(result.Incomplete) != 1 || result.Incomplete[0] != "to-read" {
		t.Fatalf("unexpected result %v %d %d %v", err, visits, len(result.Books), result.Incomplete)
	}
}
