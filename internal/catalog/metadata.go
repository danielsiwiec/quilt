package catalog

import (
	"archive/zip"
	"context"
	"encoding/xml"
	"html"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nwaples/rardecode/v2"
)

var markup = regexp.MustCompile(`</?[a-zA-Z!][^>]*>`)

func plainText(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(markup.ReplaceAllString(s, " "))), " ")
}

func (item *Item) setRating(stars float64) {
	if stars > 0 && stars <= 5 {
		item.Stars = math.Round(stars*100) / 100
		item.Rating = int(math.Round(item.Stars * 20))
	}
}

type mediaMetadata struct {
	path                                       string
	size, modified, opfModified, coverModified int64
	pages                                      int
	cover                                      string
	opf                                        packageDocument
}

func metadata(ctx context.Context, item Item, info fs.FileInfo, previous *Item) *mediaMetadata {
	m := &mediaMetadata{path: item.File, size: info.Size(), modified: info.ModTime().UnixNano()}
	dir := filepath.Dir(item.File)
	opf := filepath.Join(dir, "metadata.opf")
	// A matching imported file already has its metadata. Do not open hundreds
	// of large network files just to rebuild the same information.
	if item.Pages > 0 && item.Bytes == info.Size() && item.Modified == info.ModTime().Unix() && item.Cover != "" {
		return m
	}
	if item.Kind == "book" {
		if sidecar := regular(opf); sidecar != nil {
			m.opfModified = sidecar.ModTime().UnixNano()
		}
		if cover := regular(filepath.Join(dir, "cover.jpg")); cover != nil {
			m.cover = filepath.Join(dir, "cover.jpg")
			m.coverModified = cover.ModTime().UnixNano()
		}
	}
	if previous != nil && previous.scan != nil {
		old := previous.scan
		if old.path == m.path && old.modified == m.modified && old.size == m.size && old.opfModified == m.opfModified && old.cover == m.cover && old.coverModified == m.coverModified {
			return old
		}
	}
	switch item.Format {
	case "epub", "cbz":
		z, err := zip.OpenReader(item.File)
		if err == nil {
			defer z.Close()
			if item.Format == "epub" {
				var container struct {
					Files []struct {
						Path string `xml:"full-path,attr"`
					} `xml:"rootfiles>rootfile"`
				}
				if readXML(z, "META-INF/container.xml", &container) && len(container.Files) > 0 && readXML(z, container.Files[0].Path, &m.opf) {
					m.pages = len(m.opf.Spine)
				}
			} else {
				for _, file := range z.File {
					if IsPage(file.Name) {
						m.pages++
					}
				}
			}
		}
	case "cbr":
		if files, err := rardecode.List(item.File, rardecode.MaxDictionarySize(64<<20)); err == nil {
			for _, f := range files {
				if !f.IsDir && f.LinkType == 0 && IsPage(f.Name) {
					m.pages++
				}
			}
		}
	case "pdf":
		if item.Pages == 0 || item.Bytes != info.Size() || item.Modified != info.ModTime().Unix() {
			deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if out, err := exec.CommandContext(deadline, "pdfinfo", item.File).Output(); err == nil {
				for line := range strings.SplitSeq(string(out), "\n") {
					if v, ok := strings.CutPrefix(line, "Pages:"); ok {
						m.pages, _ = strconv.Atoi(strings.TrimSpace(v))
						break
					}
				}
			}
		}
	}
	if m.opfModified != 0 {
		var sidecar packageDocument
		if readXML(os.DirFS(dir), "metadata.opf", &sidecar) {
			m.opf = sidecar
		}
	}
	return m
}

func readXML(root fs.FS, name string, dst any) bool {
	f, err := root.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	return xml.NewDecoder(io.LimitReader(f, 4<<20)).Decode(dst) == nil
}

type packageDocument struct {
	Title    string `xml:"metadata>title"`
	Creators []struct {
		Role string `xml:"role,attr"`
		Name string `xml:",chardata"`
	} `xml:"metadata>creator"`
	Date        string `xml:"metadata>date"`
	Summary     string `xml:"metadata>description"`
	Identifiers []struct {
		Scheme string `xml:"scheme,attr"`
		Value  string `xml:",chardata"`
	} `xml:"metadata>identifier"`
	Meta []struct {
		Name     string `xml:"name,attr"`
		Content  string `xml:"content,attr"`
		Property string `xml:"property,attr"`
		Text     string `xml:",chardata"`
	} `xml:"metadata>meta"`
	Spine []struct{} `xml:"spine>itemref"`
}

// Keep imported user data and replace stale file-specific fields only.
func (m *mediaMetadata) apply(item *Item, changed bool) {
	item.Bytes, item.Modified = m.size, m.modified/int64(time.Second)
	if item.Added <= 0 {
		item.Added = item.Modified
	}
	if changed {
		item.Hash = ""
		item.HardcoverID = 0 // a replacement file may be a different book
		item.Cover = ""
		item.CoverVersion = ""
		item.Pages = 0
	}
	if m.pages > 0 {
		item.Pages = m.pages
	}
	if item.Cover == "" {
		item.Cover = m.cover
		if m.coverModified != 0 {
			item.CoverVersion = strconv.FormatInt(m.coverModified, 36)
		}
	}
	if !changed && item.Title != "" && item.Summary != "" && item.Author != "" {
		return
	}
	opf := &m.opf
	if title := strings.TrimSpace(opf.Title); title != "" && (changed || item.Title == "") {
		item.Title = title
	}
	if changed || item.Author == "" {
		var names []string
		for _, person := range opf.Creators {
			if name := strings.TrimSpace(person.Name); name != "" && (person.Role == "" || person.Role == "aut") {
				names = append(names, name)
			}
		}
		if len(names) > 0 {
			item.Author = strings.Join(names, ", ")
		}
	}
	if opf.Summary != "" && (changed || item.Summary == "") {
		item.Summary = plainText(opf.Summary)
	}
	if item.Year == 0 {
		item.Year, _ = strconv.Atoi(yearPattern.FindString(opf.Date))
	}
	for _, id := range opf.Identifiers {
		if strings.EqualFold(id.Scheme, "goodreads") || strings.HasPrefix(id.Value, "goodreads:") {
			if n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(id.Value, "goodreads:"))); err == nil && n > 0 && (changed || item.Goodreads == 0) {
				item.Goodreads = n
			}
		}
		if strings.EqualFold(id.Scheme, "ISBN") || strings.HasPrefix(id.Value, "urn:isbn:") {
			item.ISBN = strings.TrimPrefix(id.Value, "urn:isbn:")
		}
	}
	for _, meta := range opf.Meta {
		k, v := meta.Name, meta.Content
		if k == "" {
			k, v = meta.Property, meta.Text
		}
		switch k {
		case "calibre:series", "belongs-to-collection":
			if changed || item.Series == "" {
				item.Series = strings.TrimSpace(v)
			}
		case "calibre:series_index", "group-position":
			if n, err := strconv.ParseFloat(v, 64); err == nil && n > 0 && n < 100000 {
				item.Number = n
			}
		case "calibre:rating":
			if rating, err := strconv.ParseFloat(v, 64); err == nil && item.Rating == 0 {
				item.setRating(rating / 2)
			}
		}
	}
}

// IsPage matches the image entries the archive reader can display.
func IsPage(name string) bool {
	if strings.HasPrefix(name, "__MACOSX/") || strings.HasPrefix(filepath.Base(name), ".") {
		return false
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".webp":
		return true
	}
	return false
}
