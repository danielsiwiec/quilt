// Package catalog describes readable items, independent of Kavita's series hierarchy.
package catalog

type Item struct {
	ID             string         `json:"id"`
	Kind           string         `json:"kind"` // book, magazine or comic
	Title          string         `json:"title"`
	Author         string         `json:"author"`
	Series         string         `json:"series,omitempty"` // optional reading order or publication
	Number         float64        `json:"number,omitempty"`
	Format         string         `json:"format"` // epub, pdf, cbz, cbr
	Pages          int            `json:"pages"`
	Bytes          int64          `json:"bytes"`
	Added          int64          `json:"added"` // Unix seconds
	Year           int            `json:"year,omitempty"`
	Genres         []string       `json:"genres"`
	Rating         int            `json:"rating,omitempty"` // 0-100
	Stars          float64        `json:"stars,omitempty"`  // 0-5
	Summary        string         `json:"summary,omitempty"`
	Hardcover      string         `json:"hardcover,omitempty"` // slug
	HardcoverStars float64        `json:"hardcoverStars,omitempty"`
	Goodreads      int            `json:"goodreads,omitempty"`
	GoodreadsStars float64        `json:"goodreadsStars,omitempty"`
	GoodreadsISBN  string         `json:"goodreadsIsbn,omitempty"`
	HardcoverID    int            `json:"-"` // trusted, unambiguous legacy match for shelf sync
	ISBN           string         `json:"isbn,omitempty"`
	File           string         `json:"-"` // absolute path
	CoverVersion   string         `json:"coverVersion,omitempty"`
	Cover          string         `json:"-"`        // absolute path
	Hash           string         `json:"-"`        // KOReader
	Legacy         LegacyIDs      `json:"-"`        // bridge for existing clients, never the item's identity
	Modified       int64          `json:"modified"` // Unix seconds
	State          State          `json:"state"`
	scan           *mediaMetadata // reuse parsed metadata across scans, without caching user state
}

// LegacyIDs are only set for the file that owns a Kavita chapter's state.
// The native library, reader, notes and bookmarks always use Item.ID.
type LegacyIDs struct {
	Library int `json:"libraryId"`
	Series  int `json:"seriesId"`
	Volume  int `json:"volumeId"`
	Chapter int `json:"chapterId"`
}

type State struct {
	Wanted   bool     `json:"wanted"`
	Progress Progress `json:"progress"`
}
type Progress struct {
	Page     int     `json:"page"`     // 1-based page or spine index
	Fraction float64 `json:"fraction"` // [0,1]
	XPath    string  `json:"xpath,omitempty"`
	Location string  `json:"location,omitempty"` // epub CFI or legacy XPath
	KoboSpan string  `json:"koboSpan,omitempty"`
	Updated  int64   `json:"updated"` // Unix seconds
}
type Note struct {
	ID       string `json:"id"`
	ItemID   string `json:"itemId"`
	Page     int    `json:"page"`
	Location string `json:"location,omitempty"`
	Text     string `json:"text"`
	Comment  string `json:"comment"`
	Updated  int64  `json:"updated"`
}
type Library struct {
	UnreadableEPUBs []string // Display titles only, never filesystem paths.
	Items           []Item
	Notes           []Note
	Genres          []string // preferred genres, from dashboard
}
type Config struct {
	Legacy                   string // optional Kavita config directory
	Books, Magazines, Comics string // local media roots
	UserID                   int
}
