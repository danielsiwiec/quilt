package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	_ "github.com/mattn/go-sqlite3"
)

type lookup struct {
	Lookups map[int]struct {
		Book struct {
			ID     int
			Slug   string
			Rating float64
			ISBN   string
			Genres []struct{ Name string }
		}
	}
}
type bookProgress map[string]struct {
	PagesRead    int
	BookScrollId string
	Percentage   float64
}

func readOptional(path string, out any) error {
	if regular(path) == nil {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = json.NewDecoder(io.LimitReader(f, 64<<20)).Decode(out); err != nil {
		return fmt.Errorf("parse %s: %w", filepath.Base(path), err)
	}
	return nil
}

// OpenLegacy always uses a read-only connection. Readers never migrate, update
// or create the original Kavita database.
func OpenLegacy(dir string) (*sql.DB, error) {
	if dir == "" {
		return nil, errors.New("legacy directory not configured")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	dbPath := filepath.Join(dir, "kavita.db")
	if regular(dbPath) == nil {
		return nil, fmt.Errorf("missing Kavita database at %s", dbPath)
	}
	// Immutable mode lets SQLite read a snapshot on a read-only mount without
	// creating sidecars. When there's a live WAL, SQLite must read it as well.
	u := url.URL{Scheme: "file", Path: dbPath, RawQuery: "mode=ro&_query_only=1&_busy_timeout=3000"}
	if regular(dbPath+"-wal") == nil {
		u.RawQuery += "&immutable=1"
	}
	return sql.Open("sqlite3", u.String())
}

func importLegacy(ctx context.Context, cfg Config, lib *Library) error {
	dir, err := filepath.Abs(cfg.Legacy)
	if err != nil {
		return err
	}
	db, err := OpenLegacy(dir)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var hc lookup
	// Only use the matched Goodreads edition and its rating. Genres always
	// come from Hardcover. An optional lookup being rewritten must not
	// make a scan fail.
	var gr lookup
	if err := readOptional(filepath.Join(dir, "goodreads-sync.json"), &gr); err != nil {
		gr = lookup{}
	}
	var positions bookProgress
	if err := readOptional(filepath.Join(dir, "hardcover-sync.json"), &hc); err != nil {
		return err
	}
	if err := readOptional(filepath.Join(dir, "book-progress.json"), &positions); err != nil {
		return err
	}
	shelf, err := hardcoverShelf(ctx, tx, cfg.UserID)
	if err != nil {
		return err
	}

	covers := filepath.Join(dir, "covers")
	if info, err := os.Lstat(covers); err != nil || !info.IsDir() {
		covers = ""
	}
	rows, err := tx.QueryContext(ctx, legacyQuery, cfg.UserID)
	if err != nil {
		return err
	}
	defer rows.Close()
	chapters := map[int]int{}
	candidates := map[int]int{}
	matched := map[int]bool{}
	for rows.Next() {
		var item Item
		var file, directory, title, series, cover, author string
		var chapterID, seriesID, fileCount, page int
		var number, rating float64
		var wanted bool
		p := &item.State.Progress
		err := rows.Scan(&file, &directory, &item.Bytes, &item.Added, &item.Modified, &item.Hash, &item.Pages,
			&chapterID, &seriesID, &item.Legacy.Volume, &item.Legacy.Library, &fileCount, &title, &series, &number, &author, &rating, &item.Year,
			&item.ISBN, &item.Summary, &cover, &wanted, &page, &p.Location, &p.KoboSpan, &p.Updated)
		if err != nil {
			return err
		}

		var kind string
		switch strings.ToLower(filepath.Base(directory)) {
		case "books":
			kind = "book"
		case "magazines":
			kind = "magazine"
		case "comics":
			kind = "comic"
		default:
			continue
		}
		rel, ok := strings.CutPrefix(file, strings.TrimSuffix(directory, "/")+"/")
		if !ok {
			continue
		}
		base := fromPath(kind, rel)
		if base.Format == "" {
			continue
		}
		item.Kind, item.Format, item.ID = kind, base.Format, base.ID
		item.Series, item.Author = series, author
		if kind != "book" && item.Series == "" {
			item.Series = base.Series
		}
		item.Number = math.Round(number*1000) / 1000
		if item.Number <= 0 || item.Number >= 100000 {
			item.Number = base.Number
		}
		if item.Year < 1000 {
			item.Year = base.Year
		}
		item.Title = base.Title
		if kind == "book" {
			if title != "" {
				item.Title = title
			} else if series != "" {
				item.Title = series
			}
			if item.Author == "" {
				item.Author = base.Author
			}
		}
		item.Summary = plainText(item.Summary)
		if covers != "" && cover != "" && cover == filepath.Base(cover) {
			path := filepath.Join(covers, cover)
			if regular(path) != nil {
				item.Cover = path
			}
		}
		book := hc.Lookups[chapterID].Book
		item.Hardcover = book.Slug
		// Read Hardcover's original ranked genre list, never the fork's
		// reweighted ChapterGenre values or a series-wide union.
		if kind == "book" && book.Slug != "" {
			for _, tag := range book.Genres {
				if name := strings.TrimSpace(tag.Name); name != "" {
					item.Genres = append(item.Genres, name)
					if len(item.Genres) == 3 {
						break
					}
				}
			}
		}
		if fileCount == 1 {
			item.HardcoverID = book.ID
		}
		if rating == 0 {
			rating = book.Rating
		}
		item.setRating(rating)
		item.Hash = strings.ToLower(item.Hash)

		// Some old "chapters" combine unrelated Calibre books. Give each file
		// its own identity. Only the matching one inherits chapter-specific data.
		if fileCount > 1 && !strings.EqualFold(item.Title, base.Title) {
			item.Title = base.Title
			item.Cover, item.Summary, item.ISBN, item.Hardcover = "", "", "", ""
			item.Rating, item.Stars, item.Year, item.Genres = 0, 0, base.Year, nil
			item.State = State{}
			item.Legacy = LegacyIDs{}
		} else {
			item.Legacy.Chapter, item.Legacy.Series = chapterID, seriesID
			if kind == "book" && book.Rating > 0 && book.Rating <= 5 {
				item.HardcoverStars = math.Round(book.Rating*100) / 100
			}
			if g := gr.Lookups[chapterID].Book; kind == "book" && g.ID > 0 {
				item.Goodreads = g.ID
				item.GoodreadsISBN = g.ISBN
				if g.Rating > 0 && g.Rating <= 5 {
					item.GoodreadsStars = math.Round(g.Rating*100) / 100
				}
			}
			chapters[chapterID] = len(lib.Items)
			if p.Updated > 0 {
				p.Page = page
				if item.Pages > 0 {
					p.Fraction = min(1, max(0, float64(page)/float64(item.Pages)))
				}
				if item.Format == "epub" {
					p.Page = min(page+1, max(1, item.Pages))
					key := fmt.Sprintf("%d-%d", cfg.UserID, chapterID)
					if pos, ok := positions[key]; ok && pos.PagesRead == page && pos.BookScrollId == p.Location && pos.Percentage > 0 && pos.Percentage <= 1 {
						p.Fraction = pos.Percentage
					}
					p.XPath = p.Location
				}
			}
			if wanted {
				if shelf[seriesID][book.ID] {
					item.State.Wanted, matched[seriesID] = true, true
				}
				// Without an exact Hardcover match, carry the old series flag
				// to one book in reading order, preferring unfinished books.
				index, ok := candidates[seriesID]
				if !ok || (lib.Items[index].State.Progress.Fraction == 1 && p.Fraction < 1) {
					candidates[seriesID] = len(lib.Items)
				}
			}
		}
		lib.Items = append(lib.Items, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for series, index := range candidates {
		if !matched[series] {
			lib.Items[index].State.Wanted = true
		}
	}
	if err := readNotes(ctx, tx, cfg.UserID, lib, chapters); err != nil {
		return err
	}
	rows, err = tx.QueryContext(ctx, `
        SELECT g.Title FROM AppUserDashboardStream d JOIN Genre g ON d.Name = g.Title COLLATE NOCASE
        WHERE d.AppUserId=? AND d.Visible=1 AND d.StreamType=4 ORDER BY d."Order"`, cfg.UserID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var genre string
		if err := rows.Scan(&genre); err != nil {
			return err
		}
		lib.Genres = append(lib.Genres, genre)
	}
	return rows.Err()
}

// The shelf stores individual Hardcover IDs even though the old UI stored
// Want to Read at series level. Only read that setting, never credentials.
func hardcoverShelf(ctx context.Context, tx *sql.Tx, user int) (map[int]map[int]bool, error) {
	shelf := map[int]map[int]bool{}
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='ServerSetting')`).Scan(&exists); err != nil || !exists {
		return shelf, err
	}
	var data string
	err := tx.QueryRowContext(ctx, `SELECT Value FROM ServerSetting WHERE "Key"=1003`).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && data == "") {
		return shelf, nil
	}
	if err != nil {
		return nil, err
	}
	var value struct {
		KavitaUserID int
		Books        []struct{ SeriesID, BookID int }
	}
	if err := json.Unmarshal([]byte(data), &value); err != nil {
		return nil, err
	}
	if value.KavitaUserID == user {
		for _, book := range value.Books {
			if shelf[book.SeriesID] == nil {
				shelf[book.SeriesID] = map[int]bool{}
			}
			shelf[book.SeriesID][book.BookID] = true
		}
	}
	return shelf, nil
}

func readNotes(ctx context.Context, tx *sql.Tx, user int, lib *Library, chapters map[int]int) error {
	rows, err := tx.QueryContext(ctx, `
        SELECT Id,ChapterId,PageNumber,coalesce(XPath,''),coalesce(SelectedText,''),
            coalesce(CommentPlainText,Comment,''),coalesce(KoboId,''),coalesce(unixepoch(LastModifiedUtc),0)
        FROM AppUserAnnotation WHERE AppUserId=? ORDER BY Id`, user)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var n Note
		var id, chapterID int
		var device string
		if err := rows.Scan(&id, &chapterID, &n.Page, &n.Location, &n.Text, &n.Comment, &device, &n.Updated); err != nil {
			return err
		}
		index, ok := chapters[chapterID]
		if !ok {
			continue
		}
		item := lib.Items[index]
		n.ItemID = item.ID
		n.ID = "legacy-" + strconv.Itoa(id)
		if key, ok := strings.CutPrefix(device, "koreader-"); ok && key != "" {
			n.ID = KOReaderNoteID(item.ID, key)
		}
		if item.Format == "epub" {
			n.Page++
		}
		n.Page = max(1, n.Page)
		if item.Pages > 0 {
			n.Page = min(n.Page, item.Pages)
		}
		lib.Notes = append(lib.Notes, n)
	}
	return rows.Err()
}

const legacyQuery = `
WITH writers AS (
    SELECT cp.ChapterId,group_concat(p.Name, ', ' ORDER BY cp.OrderWeight, p.Id) AS names
    FROM ChapterPeople cp JOIN Person p ON p.Id=cp.PersonId WHERE cp.Role=3 GROUP BY cp.ChapterId
), genres AS (
    SELECT cg.ChaptersId,group_concat(g.Title, '|' ORDER BY g.Title) AS names
    FROM ChapterGenre cg JOIN Genre g ON g.Id=cg.GenresId GROUP BY cg.ChaptersId
)
SELECT m.FilePath,f.Path,m.Bytes,coalesce(unixepoch(m.CreatedUtc),0),
       coalesce(unixepoch(substr(m.FileLastWriteTimeUtc,1,19)),0),coalesce(m.KoreaderHash,''),m.Pages,
       c.Id,s.Id,v.Id,s.LibraryId,count(*) OVER (PARTITION BY c.Id),coalesce(c.TitleName,''),s.Name,
       CASE WHEN v.MinNumber>0 AND v.MinNumber<100000 THEN v.MinNumber ELSE c.MinNumber END,
       coalesce(writers.names,''),
       coalesce(cr.Rating,CASE WHEN count(*) OVER (PARTITION BY s.Id)=1 THEN r.Rating END,0),coalesce(cast(substr(c.ReleaseDate,1,4) AS integer),0),
       coalesce(c.ISBN,''),coalesce(nullif(c.Summary,''),CASE WHEN count(*) OVER (PARTITION BY s.Id)=1 THEN sm.Summary END,''),coalesce(i.FileName,''),
       w.Id IS NOT NULL,coalesce(p.PagesRead,0),coalesce(p.BookScrollId,''),coalesce(p.KoboSpan,''),coalesce(unixepoch(p.LastModifiedUtc),0)
FROM MangaFile m
JOIN Chapter c ON m.ChapterId=c.Id
JOIN Volume v ON c.VolumeId=v.Id
JOIN Series s ON v.SeriesId=s.Id
JOIN FolderPath f ON f.LibraryId=s.LibraryId AND substr(m.FilePath,1,length(f.Path)+1)=f.Path||'/'
LEFT JOIN ImageFile i ON i.Id=c.CoverImageFileId
LEFT JOIN SeriesMetadata sm ON sm.SeriesId=s.Id
LEFT JOIN writers ON writers.ChapterId=c.Id
LEFT JOIN AppUserChapterRating cr ON cr.ChapterId=c.Id AND cr.AppUserId=?1 AND cr.HasBeenRated=1
LEFT JOIN AppUserRating r ON r.SeriesId=s.Id AND r.AppUserId=?1 AND r.HasBeenRated=1
LEFT JOIN AppUserWantToRead w ON w.SeriesId=s.Id AND w.AppUserId=?1
LEFT JOIN AppUserProgresses p ON p.ChapterId=c.Id AND p.AppUserId=?1
ORDER BY s.Id,v.MinNumber,c.MinNumber,m.Id`
