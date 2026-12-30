package goodreads

import (
	"kavita/internal/catalog"
	"kavita/internal/metadata"
	"net/url"
	"strings"
	"testing"
)

func TestPublicBook(t *testing.T) {
	const page = `<html><head>
    <link href="https://www.goodreads.com/book/show/123-Clock" rel="canonical">
    <script type="application/ld+json">{"@type":"Book","name":"Clock","aggregateRating":{"ratingValue":4.268,"ratingCount":100,"reviewCount":32}}</script></head>
    <body>
    <div data-testid="description"><span class="Formatted">Tea &amp; cake.<br>Good <b>company</b>.<script>secret</script></span></div>
    <article class="ReviewCard"><div class="ReviewerProfile__name">Reader 1</div>
       <span class="RatingStars" aria-label="Rating 4 out of 5"></span>
       <div class="ReviewText__content"><span class="Formatted">Loved <i>all</i> of it.<span hidden>hidden</span></span></div>
    </article>
    <article class="ReviewCard"><div class="ReviewerProfile__name">Ghost</div>
       <div class="ReviewText__content"><span class="Formatted">Contains spoilers</span></div></article>
    <article class="ReviewCard"><div class="ReviewerProfile__name">Friend</div>
       <div class="ReviewText__content"><span class="Formatted">Lovely.</span></div></article>
    </body></html>`
	b, err := parseBook(strings.NewReader(page), metadata.Supported(metadata.Goodreads), 90)
	if err != nil || b.GoodreadsID != 123 || b.Stars != 4.27 || b.RatingCount != 100 || b.ReviewCount != 32 || b.Summary != "Tea & cake. Good company." || len(b.Reviews) != 2 || b.Reviews[0].Stars != 4 || b.Reviews[0].Text != "Loved all of it." || b.Reviews[1].Author != "Friend" {
		t.Fatalf("%+v: %v", b, err)
	}
	limited, err := parseBook(strings.NewReader(page), metadata.Reviews, 123)
	if err != nil || limited.Summary != "" || limited.Stars != 0 || limited.RatingCount != 0 || limited.Reviews[0].Stars != 0 {
		t.Fatalf("disabled fields parsed: %+v", limited)
	}
	ratings, err := parseBook(strings.NewReader(page), metadata.Ratings, 123)
	if err != nil || ratings.Stars != 4.27 || len(ratings.Reviews) != 0 || ratings.ReviewCount != 0 {
		t.Fatalf("review data leaked: %+v", ratings)
	}
	if _, err = parseBook(strings.NewReader("<html>temporary response</html>"), metadata.Ratings, 123); err == nil {
		t.Error("empty page should not replace the last good result")
	}
}
func TestBookReferences(t *testing.T) {
	if Reference(catalog.Item{Goodreads: 123, ISBN: "9781234567890"}) != "/book/show/123" || Reference(catalog.Item{ISBN: "0-123-45678-X"}) != "/book/isbn/012345678X" {
		t.Error("identifier mismatch")
	}
	for _, bad := range []string{"02", "1111/../../", "https://www.example.org", "123456789X?key=e"} {
		if Reference(catalog.Item{ISBN: bad}) != "" {
			t.Error("unsafe identifier")
		}
	}
	for _, bad := range []string{"https://127.0.0.1/book/show/1", "https://www.goodreads.com/review/list/1", "https://www.goodreads.com:8080/book/show/1", "https://user@www.goodreads.com/book/show/1", "http://www.goodreads.com/book/show/1", "https://www.goodreads.com/book/show/123%2Fevil"} {
		u, _ := url.Parse(bad)
		if canonicalID(u) != 0 {
			t.Error("off-site or mismatched redirect")
		}
	}
}
