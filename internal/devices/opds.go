package devices

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"kavita/internal/catalog"
)

const (
	navigation  = "application/atom+xml;profile=opds-catalog;kind=navigation"
	acquisition = "application/atom+xml;profile=opds-catalog;kind=acquisition"
	searchType  = "application/opensearchdescription+xml"
	pageSize    = 25
)

type atomLink struct {
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr,omitempty"`
	Href string `xml:"href,attr"`
}

type atomEntry struct {
	ID      string      `xml:"id"`
	Title   string      `xml:"title"`
	Updated string      `xml:"updated"`
	Author  *atomAuthor `xml:"author,omitempty"`
	Summary string      `xml:"summary,omitempty"`
	Tags    []atomTag   `xml:"category"`
	Links   []atomLink  `xml:"link"`
}

type atomTag struct {
	Term string `xml:"term,attr"`
}

type atomAuthor struct {
	Name string `xml:"name"`
}

type atomFeed struct {
	XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	ID      string      `xml:"id"`
	Title   string      `xml:"title"`
	Updated string      `xml:"updated"`
	Author  atomAuthor  `xml:"author"`
	Links   []atomLink  `xml:"link"`
	Entries []atomEntry `xml:"entry"`
}

func searchDescription(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", searchType)
	// Registration accepts only ASCII alphanumerics or a canonical GUID.
	fmt.Fprintf(w, xml.Header+`<OpenSearchDescription xmlns="http://a9.com/-/spec/opensearch/1.1/">
	<ShortName>Quilt</ShortName><Description>Search your library</Description>
	<Url type="%s" template="/api/opds/%s/series?query={searchTerms}"/>
</OpenSearchDescription>`, acquisition, r.PathValue("key"))
}

// The existing proxy accepts only three decimal segments of up to nine
// digits each. Convert the opaque item ID into one stable lookup token.
func lookupPath(id string) string {
	d := sha256.Sum256([]byte(id))
	number := func(offset int) uint32 { return binary.BigEndian.Uint32(d[offset:]) % 1_000_000_000 }
	return fmt.Sprintf("/series/%d/volume/%d/chapter/%d", number(0), number(4), number(8))
}

// Build one lookup table at scan time. Covers, downloads and progress
// requests do not need to copy or search the entire library.
func Index(items []catalog.Item) map[string]int {
	index := make(map[string]int, 3*len(items))
	add := func(ref string, i int) {
		if old, exists := index[ref]; exists && old != i {
			index[ref] = -1 // no update or download if a reference is ambiguous
		} else {
			index[ref] = i
		}
	}
	for i, it := range items {
		add(lookupPath(it.ID), i)
		if it.Hash != "" {
			add(strings.ToLower(it.Hash), i)
		}
		if ref := it.Legacy; ref.Chapter > 0 {
			add(fmt.Sprintf("/series/%d/volume/%d/chapter/%d", ref.Series, ref.Volume, ref.Chapter), i)
		}
	}
	return index
}

func (s *server) serveItem(w http.ResponseWriter, r *http.Request) {
	target := "/series/" + r.PathValue("a") + "/volume/" + r.PathValue("b") + "/chapter/" + r.PathValue("c")
	it, ok := s.lib.DeviceItem(target)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.PathValue("filename") == "" {
		if it.Legacy.Chapter > 0 && target != lookupPath(it.ID) {
			// Old chapter bookmarks point to an acquisition feed. Only the
			// generated Quilt links use this path to request a thumbnail.
			root := "/api/opds/" + r.PathValue("key")
			out := atomFeed{ID: "urn:kavita:chapter:" + r.PathValue("c"), Title: it.Title, Updated: time.Now().UTC().Format(time.RFC3339),
				Author: atomAuthor{"Quilt"}, Entries: []atomEntry{bookEntry(root, it)}}
			writeFeed(w, r, root, acquisition, &out)
			return
		}
		s.lib.ServeCover(w, r, it.ID)
	} else {
		// The proxy replaces the requested filename with "book".
		// Never use a client-provided filename to look up a file.
		s.lib.ServeFile(w, r, it.ID)
	}
}

var formats = map[string]string{
	"epub": "application/epub+zip", "pdf": "application/pdf",
	"cbz": "application/vnd.comicbook+zip", "cbr": "application/vnd.comicbook-rar",
}

func bookEntry(root string, it catalog.Item) atomEntry {
	path := root + lookupPath(it.ID)
	file := filepath.Base(it.File)
	if file == "." || file == "/" {
		file = it.Title + "." + it.Format
	}
	summary := []rune(it.Summary)
	if len(summary) > 400 {
		summary = append(summary[:400], '…')
	}
	entry := atomEntry{
		ID: "urn:kavita:item:" + it.ID, Title: it.Title,
		Updated: time.Unix(max(it.Modified, it.Added), 0).UTC().Format(time.RFC3339),
		Summary: string(summary),
		Links: []atomLink{
			{"http://opds-spec.org/acquisition/open-access", formats[it.Format], path + "/download/" + url.PathEscape(strings.ReplaceAll(file, "/", "_"))},
			{"http://opds-spec.org/image/thumbnail", "image/jpeg", path},
		},
	}
	if it.Author != "" {
		entry.Author = &atomAuthor{it.Author}
	}
	for _, tag := range it.Genres {
		entry.Tags = append(entry.Tags, atomTag{Term: tag})
	}
	return entry
}

type shelf struct {
	path, title string
}

// Keep the same shelf addresses as the original device catalog, while
// linking each search result or list entry straight to its readable file.
var mainShelves = []shelf{
	{"on-deck", "Currently reading"},
	{"want-to-read", "Want to read"},
	{"recently-added", "Recently added"},
	{"smart-filters/19", "Best rated"},
	{"series", "Series"},
	{"libraries", "Libraries"},
	{"smart-filters", "Genres"},
}

var libraries = []shelf{
	{"libraries/6", "Books"},
	{"libraries/5", "Magazines"},
	{"libraries/7", "Comics"},
}

func genreShelves(items []catalog.Item, preferred []string) []shelf {
	genres := map[string]bool{}
	for _, it := range items {
		for _, g := range it.Genres {
			genres[g] = true
		}
	}
	var sections []shelf
	for genre := range genres {
		hash := sha256.Sum256([]byte(genre))
		id := 1000 + binary.BigEndian.Uint32(hash[:])%999_999_000
		sections = append(sections, shelf{fmt.Sprintf("smart-filters/%d", id), genre})
	}
	priority := make(map[string]int, len(preferred))
	for i, genre := range preferred {
		priority[genre] = len(preferred) - i
	}
	slices.SortFunc(sections, func(a, b shelf) int {
		return cmp.Or(cmp.Compare(priority[b.title], priority[a.title]), cmp.Compare(a.title, b.title))
	})
	return sections
}

func pageOf[T any](out *atomFeed, items []T, page int, href, kind string) []T {
	start := min(len(items), (page-1)*pageSize)
	end := min(len(items), start+pageSize)
	base := href + "?pageNumber="
	if page > 1 {
		out.Links = append(out.Links, atomLink{"prev", kind, base + strconv.Itoa(page-1)})
	}
	if end < len(items) {
		out.Links = append(out.Links, atomLink{"next", kind, base + strconv.Itoa(page+1)})
	}
	return items[start:end]
}

func (s *server) feed(w http.ResponseWriter, r *http.Request) {
	root := "/api/opds/" + r.PathValue("key")
	path := r.PathValue("shelf")
	if section := r.PathValue("section"); section != "" {
		path += "/" + section
	}
	if volume := r.PathValue("volume"); volume != "" {
		path = "series" + path + "/volume/" + volume
	}
	now := time.Now().UTC().Format(time.RFC3339)
	out := atomFeed{ID: "urn:kavita:feed:" + path, Title: "Quilt", Updated: now, Author: atomAuthor{"Quilt"}}
	kind := navigation
	page, err := strconv.Atoi(r.URL.Query().Get("pageNumber"))
	if r.URL.Query().Has("pageNumber") && (err != nil || page < 1 || page > 99999) {
		http.Error(w, "Invalid page", http.StatusBadRequest)
		return
	}
	page = max(1, page)
	var sections []shelf
	switch path {
	case "":
		sections = mainShelves
	case "libraries":
		out.Title, sections = "Libraries", libraries
	case "smart-filters":
		out.Title = "Genres"
		sections = pageOf(&out, genreShelves(s.lib.Items(), s.lib.Genres()), page, root+"/"+path, kind)
	case "series":
		if strings.TrimSpace(r.URL.Query().Get("query")) == "" {
			out.Title = "Series"
			sections, _ = publications(s.lib.Items())
			break
		}
		fallthrough
	default:
		kind = acquisition
		query := strings.TrimSpace(r.URL.Query().Get("query"))
		name, items := selectItems(s.lib.Items(), path, query)
		if name == "" {
			http.NotFound(w, r)
			return
		}
		out.Title = name
		// The sync proxy preserves query alone for search, and pageNumber
		// alone elsewhere. Return all search matches in a single feed.
		if path != "series" && !strings.HasPrefix(path, "series/") {
			items = pageOf(&out, items, page, root+"/"+path, kind)
		}
		for _, it := range items {
			out.Entries = append(out.Entries, bookEntry(root, it))
		}
	}
	for _, section := range sections {
		targetType := acquisition
		if section.path == "libraries" || section.path == "smart-filters" || section.path == "series" {
			targetType = navigation
		}
		out.Entries = append(out.Entries, atomEntry{ID: "urn:kavita:feed:" + section.path, Title: section.title, Updated: now,
			Links: []atomLink{{"subsection", targetType, root + "/" + section.path}},
		})
	}
	writeFeed(w, r, root, kind, &out)
}

func writeFeed(w http.ResponseWriter, r *http.Request, root, kind string, out *atomFeed) {
	out.Links = append(out.Links, atomLink{"self", kind, r.URL.RequestURI()}, atomLink{"start", navigation, root}, atomLink{"search", searchType, root + "/search"})
	w.Header().Set("Content-Type", kind+";charset=utf-8")
	w.Write([]byte(xml.Header))
	xml.NewEncoder(w).Encode(out)
}

// Match the browser's accent-insensitive search, including Polish titles.
func searchable(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Diacritic, r):
			return -1
		case r == 'ł':
			return 'l'
		default:
			return r
		}
	}, norm.NFD.String(strings.ToLower(s)))
}

func selectItems(items []catalog.Item, path, query string) (string, []catalog.Item) {
	var title, genre, kind string
	rank := func(it catalog.Item) int64 { return 0 }
	match := func(it catalog.Item) bool { return true }
	switch path {
	case "libraries/5", "libraries/6", "libraries/7":
		switch path {
		case "libraries/5":
			title, kind = "Magazines", "magazine"
		case "libraries/6":
			title, kind = "Books", "book"
		case "libraries/7":
			title, kind = "Comics", "comic"
		}
		match = func(it catalog.Item) bool { return it.Kind == kind }
		if kind == "magazine" {
			rank = func(it catalog.Item) int64 { return it.Added }
		}
	case "on-deck", "smart-filters/25":
		title = "Currently reading"
		match = func(it catalog.Item) bool {
			p := it.State.Progress
			return (p.Page > 0 || p.Fraction > 0) && p.Fraction < 1
		}
		rank = func(it catalog.Item) int64 { return it.State.Progress.Updated }
	case "want-to-read":
		title = "Want to read"
		match = func(it catalog.Item) bool { return it.State.Wanted }
		rank = func(it catalog.Item) int64 { return int64(it.Rating) }
	case "recently-added":
		title = "Recently added"
		rank = func(it catalog.Item) int64 { return it.Added }
	case "recently-updated":
		title = "Recently updated"
		rank = func(it catalog.Item) int64 { return it.Modified }
	case "smart-filters/19":
		title = "Best rated"
		match = func(it catalog.Item) bool { return it.Rating > 0 }
		rank = func(it catalog.Item) int64 { return int64(it.Rating) }
	case "series":
		title = "Search results"
		if query == "" {
			return title, nil
		}
		words := strings.Fields(searchable(query))
		match = func(it catalog.Item) bool {
			text := searchable(it.Title + " " + it.Author + " " + it.Series + " " + it.ISBN + " " + it.Format + " " + strings.Join(it.Genres, " "))
			for _, word := range words {
				if !strings.Contains(text, word) {
					return false
				}
			}
			return true
		}
	default:
		if strings.HasPrefix(path, "series/") {
			return seriesItems(items, path)
		}
		if !strings.HasPrefix(path, "smart-filters/") {
			return "", nil
		}
		for _, section := range genreShelves(items, nil) {
			if section.path == path {
				genre = section.title
				break
			}
		}
		if genre == "" {
			return "", nil
		}
		title = genre
		match = func(it catalog.Item) bool { return slices.Contains(it.Genres, genre) }
		rank = func(it catalog.Item) int64 { return int64(it.Rating) }
	}
	var result []catalog.Item
	for _, it := range items {
		if match(it) {
			result = append(result, it)
		}
	}
	slices.SortFunc(result, func(a, b catalog.Item) int {
		if order := cmp.Compare(rank(b), rank(a)); order != 0 {
			return order
		}
		return cmp.Or(strings.Compare(a.Title, b.Title), strings.Compare(a.ID, b.ID))
	})
	return title, result
}
