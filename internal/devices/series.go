package devices

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"kavita/internal/catalog"
)

// The same publication name can exist in multiple libraries. Keep the
// single-issue publications and omit standalone books, as in the browser.
type publication struct{ kind, name string }

func publications(items []catalog.Item) ([]shelf, map[string]publication) {
	seen := map[publication]bool{}
	var groups []publication
	for _, it := range items {
		key := publication{it.Kind, it.Series}
		if it.Series != "" && !seen[key] {
			seen[key] = true
			groups = append(groups, key)
		}
	}
	slices.SortFunc(groups, func(a, b publication) int {
		return cmp.Or(strings.Compare(searchable(a.name), searchable(b.name)), strings.Compare(a.name, b.name), strings.Compare(a.kind, b.kind))
	})
	byPath := make(map[string]publication, len(groups))
	var sections []shelf
	for _, group := range groups {
		hash := sha256.Sum256([]byte(group.kind + "\x00" + group.name))
		// Use the high end of the nine-digit range accepted by the proxy,
		// leaving the original Kavita series addresses available as aliases.
		for n := binary.BigEndian.Uint32(hash[:]); ; n++ {
			path := "series/" + strconv.Itoa(900_000_000+int(n%100_000_000))
			if _, used := byPath[path]; !used {
				byPath[path] = group
				sections = append(sections, shelf{path, group.name})
				break
			}
		}
	}
	return sections, byPath
}

var issueDate = regexp.MustCompile(`\b((?:19|20)\d\d)-(\d\d)(?:-(\d\d))?\b`)

func publicationDate(b catalog.Item) int {
	if match := issueDate.FindStringSubmatch(b.Title); match != nil {
		day := cmp.Or(match[3], "01")
		n, _ := strconv.Atoi(match[1] + match[2] + day)
		return n
	}
	if b.Kind == "magazine" && b.Added > 0 {
		n, _ := strconv.Atoi(time.Unix(b.Added, 0).UTC().Format("20060102"))
		return n
	}
	return b.Year * 10000
}

// These addresses always return direct acquisitions, even for an old
// bookmark that referred to a volume containing a single standalone title.
func seriesItems(items []catalog.Item, path string) (string, []catalog.Item) {
	_, byPath := publications(items)
	group, found := byPath[path]
	series, volume, hasVolume := strings.Cut(strings.TrimPrefix(path, "series/"), "/volume/")
	seriesID, err := strconv.Atoi(series)
	if err != nil || seriesID <= 0 {
		return "", nil
	}
	volumeID, err := strconv.Atoi(volume)
	if hasVolume && (err != nil || volumeID <= 0) {
		return "", nil
	}
	var result []catalog.Item
	for _, it := range items {
		if found && !hasVolume {
			if it.Kind != group.kind || it.Series != group.name {
				continue
			}
		} else if it.Legacy.Series != seriesID || (hasVolume && it.Legacy.Volume != volumeID) {
			continue
		}
		result = append(result, it)
	}
	if len(result) == 0 {
		return "", nil
	}
	slices.SortFunc(result, func(a, b catalog.Item) int {
		if a.Kind == "book" {
			return cmp.Or(cmp.Compare(a.Number, b.Number), strings.Compare(a.Title, b.Title), strings.Compare(a.ID, b.ID))
		}
		return cmp.Or(cmp.Compare(publicationDate(b), publicationDate(a)), cmp.Compare(b.Number, a.Number), cmp.Compare(b.Added, a.Added), strings.Compare(b.Title, a.Title))
	})
	return cmp.Or(result[0].Series, result[0].Title), result
}
