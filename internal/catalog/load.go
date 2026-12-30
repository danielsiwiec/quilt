package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// Load reads a migration source only for the one-time import command.
func Load(ctx context.Context, cfg Config, previous []Item) (Library, error) {
	if err := ctx.Err(); err != nil {
		return Library{}, err
	}
	var lib Library
	if cfg.Legacy != "" {
		if cfg.UserID == 0 {
			cfg.UserID = 1
		}
		if err := importLegacy(ctx, cfg, &lib); err != nil {
			return Library{}, fmt.Errorf("read Kavita catalog: %w", err)
		}
	}
	return Scan(ctx, cfg, previous, lib)
}

// Scan overlays the library's own records on the media folders. Only files
// still present under those roots belong on the shelves.
func Scan(ctx context.Context, cfg Config, previous []Item, lib Library) (Library, error) {
	if err := ctx.Err(); err != nil {
		return Library{}, err
	}
	imported := make(map[string]Item, len(lib.Items))
	for _, item := range lib.Items {
		imported[item.ID] = item
	}
	cache := make(map[string]*Item, len(previous))
	for i := range previous {
		cache[previous[i].ID] = &previous[i]
	}
	roots := cfg.roots()
	lib.Items = slices.DeleteFunc(lib.Items, func(item Item) bool { return cfg.Legacy == "" || roots[item.Kind] != "" })
	for kind, dir := range roots {
		if dir == "" {
			continue
		}
		root, err := filepath.Abs(dir)
		if err != nil {
			return Library{}, err
		}
		info, err := os.Lstat(root)
		if err != nil {
			return Library{}, err
		}
		if !info.IsDir() {
			return Library{}, fmt.Errorf("expected %s directory: %s", kind, root)
		}
		err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if entry.IsDir() {
				if path != root && ignoredDir(entry.Name()) {
					return filepath.SkipDir
				}
				return nil
			}
			if !entry.Type().IsRegular() || strings.HasPrefix(entry.Name(), ".") {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			base := fromPath(kind, filepath.ToSlash(rel))
			if base.Format == "" {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() || info.Size() == 0 {
				return nil
			}
			item, ok := imported[base.ID]
			if !ok {
				item = base
			}
			item.File = path
			old := cache[item.ID]
			item.scan = metadata(ctx, item, info, old)
			item.scan.apply(&item, !ok || item.Bytes != info.Size() || item.Modified != info.ModTime().Unix())
			if !ok && item.Format == "epub" && item.Pages == 0 {
				lib.UnreadableEPUBs = append(lib.UnreadableEPUBs, item.Title)
				log.Printf("skipping %q: missing or unreadable EPUB spine", path)
				return nil
			}
			if old != nil && old.scan == item.scan && item.Hash == "" {
				item.Hash = old.Hash
			}
			lib.Items = append(lib.Items, item)
			return ctx.Err()
		})
		if err != nil {
			return Library{}, fmt.Errorf("scan %s: %w", kind, err)
		}
	}
	finalize(&lib)
	return lib, nil
}

func finalize(lib *Library) {
	GroupSeries(lib.Items)
	present := map[string]bool{}
	for _, item := range lib.Items {
		present[item.ID] = true
	}
	lib.Notes = slices.DeleteFunc(lib.Notes, func(n Note) bool { return !present[n.ItemID] })
	slices.SortFunc(lib.Items, func(a, b Item) int { return strings.Compare(a.ID, b.ID) })
}

// GroupSeries also applies to metadata filled in after a background refresh.
func GroupSeries(items []Item) {
	// A comic or magazine still has a publication with only one issue on disk.
	// Different editions of a single book don't make a series.
	first := map[string]string{}
	groups := map[string]bool{}
	for _, item := range items {
		if item.Series == "" {
			continue
		}
		key := item.Kind + "\x00" + item.Series
		if title, ok := first[key]; ok && title != item.Title {
			groups[key] = true
		}
		first[key] = item.Title
	}
	for i := range items {
		item := &items[i]
		if item.Kind == "book" && !groups[item.Kind+"\x00"+item.Series] {
			item.Series, item.Number = "", 0
		} else if item.Kind != "book" && item.Series == "" {
			item.Series = item.Title
		}
		if item.Genres == nil {
			item.Genres = []string{}
		}
	}

}

func stableID(namespace, key string) string {
	digest := sha256.Sum256([]byte(namespace + "\x00" + key))
	return hex.EncodeToString(digest[:16])
}

// KOReaderNoteID is shared by migration and device sync so re-sending the same
// highlight from a reader updates the original entry.
func KOReaderNoteID(itemID, deviceID string) string {
	return "ko-" + stableID(itemID, deviceID)
}

var (
	calibreSuffix = regexp.MustCompile(` \([0-9]+\)$`)
	issue         = regexp.MustCompile(`^\s*#?([0-9]+(?:\.[0-9]+)?)(?:\s|$)`)
	comicTitle    = regexp.MustCompile(`^(.+?)\s+#?\d{1,3}(?:\.\d+)?(?:\s|$)`)
	issueDate     = regexp.MustCompile(`^(.+?)\s+\(?[12]\d{3}(?:-\d\d(?:-\d\d)?)?\)?$`)
	yearPattern   = regexp.MustCompile(`\b([12][0-9]{3})\b`)
)

// Use the relative filename for identity. The Mac filesystem can yield NFD
// names for the same NFC path stored by Kavita inside its Linux container.
func fromPath(kind, rel string) Item {
	rel = norm.NFC.String(rel)
	if !fs.ValidPath(rel) || strings.Contains(rel, "\\") {
		return Item{}
	}
	ext := filepath.Ext(rel)
	format := mediaFormat(rel)
	if format == "" {
		return Item{}
	}
	title := strings.TrimSuffix(filepath.Base(rel), ext)
	item := Item{ID: stableID(kind, rel), Kind: kind, Format: format, Title: title}
	parts := strings.Split(rel, "/")
	if kind == "book" {
		if len(parts) >= 3 {
			item.Author = parts[len(parts)-3]
			folder := parts[len(parts)-2]
			if calibreSuffix.MatchString(folder) || strings.HasSuffix(title, " - "+item.Author) {
				item.Title = strings.ReplaceAll(calibreSuffix.ReplaceAllString(folder, ""), "_ ", ": ")
			}
		}
		return item
	}
	if len(parts) > 1 {
		item.Series = parts[len(parts)-2]
	} else if name := comicTitle.FindStringSubmatch(title); kind == "comic" && name != nil {
		item.Series = name[1]
	} else if name, _, ok := strings.Cut(title, " - "); ok {
		item.Series = name
	} else if name := issueDate.FindStringSubmatch(title); name != nil {
		item.Series = name[1]
	}
	item.Year, _ = strconv.Atoi(yearPattern.FindString(title))
	if kind == "comic" {
		if match := issue.FindStringSubmatch(strings.TrimPrefix(title, item.Series)); match != nil {
			item.Number, _ = strconv.ParseFloat(match[1], 64)
		}
	}
	return item
}

func (cfg Config) roots() map[string]string {
	return map[string]string{"book": cfg.Books, "comic": cfg.Comics, "magazine": cfg.Magazines}
}

func ignoredDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "__MACOSX" || strings.EqualFold(name, "@eaDir")
}

func mediaFormat(name string) string {
	switch format := strings.ToLower(strings.TrimPrefix(filepath.Ext(name), ".")); format {
	case "epub", "pdf", "cbz", "cbr":
		return format
	}
	return ""
}

func regular(path string) fs.FileInfo {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	return info
}
