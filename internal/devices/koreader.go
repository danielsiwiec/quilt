package devices

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"kavita/internal/catalog"
)

// Hash reproduces KOReader's partial_md5_checksum content identifier. This is
// an interoperability field, never an integrity check or access credential.
func Hash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	var block [1024]byte
	for i := 0; i <= 10; i++ {
		var offset int64
		if i != 0 {
			offset = 1024 << (2 * (i - 1))
		}
		n, err := f.ReadAt(block[:], offset)
		h.Write(block[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *server) document(hash string) (catalog.Item, bool) {
	if len(hash) != 32 {
		return catalog.Item{}, false
	}
	if _, err := hex.DecodeString(hash); err != nil {
		return catalog.Item{}, false
	}
	return s.lib.DeviceItem(strings.ToLower(hash))
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(value)
}

func decode(w http.ResponseWriter, r *http.Request, limit int64, value any) bool {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil || json.Unmarshal(data, value) != nil {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return false
	}
	return true
}

var (
	fragment = regexp.MustCompile(`^/body/DocFragment\[([0-9]+)\](?:\.[0-9]+|/body/(.*))?$`)
	anchor   = regexp.MustCompile(`^#_doc_fragment_?([0-9]+)`)
	offset   = regexp.MustCompile(`\.[0-9]+$`)
)

// Both readers use 1-based spine positions. Retain the full position for
// progress sync and the containing element for anchoring highlighted text.
func parsePosition(raw string) catalog.Progress {
	if match := fragment.FindStringSubmatch(raw); match != nil {
		page, _ := strconv.Atoi(match[1])
		p := catalog.Progress{Page: page}
		if path := match[2]; path != "" {
			p.XPath = "//body/" + path
			element, _, _ := strings.Cut(p.XPath, "/text()")
			if !strings.Contains(element, "id(") {
				p.Location = offset.ReplaceAllString(element, "")
			}
		}
		return p
	}
	if match := anchor.FindStringSubmatch(raw); match != nil {
		raw = match[1]
	}
	page, err := strconv.Atoi(raw)
	if err != nil {
		return catalog.Progress{}
	}
	return catalog.Progress{Page: page}
}

func devicePosition(it catalog.Item) string {
	p := it.State.Progress
	page := max(p.Page, 1)
	if it.Pages > 0 {
		page = min(page, it.Pages)
		if p.Fraction == 1 {
			page = it.Pages
		}
	}
	if it.Format != "epub" {
		return strconv.Itoa(page)
	}
	base := fmt.Sprintf("/body/DocFragment[%d]", page)
	xpath := p.XPath
	if xpath == "" {
		xpath = p.Location
	}
	if !strings.HasPrefix(xpath, "//body/") || strings.Contains(xpath, "id(") || p.Fraction == 1 {
		return base + ".0"
	}
	target := base + strings.TrimPrefix(xpath, "/")
	if !offset.MatchString(target) {
		target += ".0"
	}
	return target
}

func (s *server) getProgress(w http.ResponseWriter, r *http.Request) {
	hash := r.PathValue("document")
	it, ok := s.document(hash)
	if !ok {
		http.Error(w, "Unknown document", http.StatusBadRequest)
		return
	}
	p := it.State.Progress
	writeJSON(w, map[string]any{
		"document": hash, "device": "Quilt", "device_id": s.deviceID, "timestamp": p.Updated,
		"progress": devicePosition(it), "percentage": p.Fraction,
	})
}

func (s *server) saveProgress(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Document   string
		Progress   string
		Percentage float64
	}
	if !decode(w, r, 16<<10, &req) {
		return
	}
	it, ok := s.document(req.Document)
	if !ok {
		http.Error(w, "Unknown document", http.StatusBadRequest)
		return
	}
	p := parsePosition(req.Progress)
	if p.Page < 1 || p.Page > 1_000_000 || req.Percentage < 0 || req.Percentage > 1 {
		http.Error(w, "Invalid position", http.StatusBadRequest)
		return
	}
	// Do not estimate percentage from the spine. KOReader counts text length,
	// and will prompt for a spurious jump if the reported percentage changes.
	p.Fraction = req.Percentage
	p.Updated = time.Now().Unix()
	if p.Location != "" && strings.Contains(p.XPath, "/text()") {
		p.Location = p.XPath
	}
	if it.Pages > 0 && (p.Fraction == 1 || p.Page > it.Pages) {
		p.Page = it.Pages
		p.Location, p.XPath = "", ""
	}
	if err := s.lib.UpdateProgress(it.ID, p); err != nil {
		http.Error(w, "Cannot save progress", http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"document": req.Document, "timestamp": p.Updated})
}

// The Kindle plugin uploads a delta when KOReader closes a book. Device IDs
// are unique within a book only, and requests may be retried after a timeout.
func (s *server) saveHighlights(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Document   string
		Highlights []struct {
			ID, Start, Text, Note string
			NoteChanged           bool
			Created               float64
		}
		Deleted []string
	}
	if !decode(w, r, 2<<20, &req) {
		return
	}
	it, ok := s.document(req.Document)
	if !ok || it.Format != "epub" {
		http.Error(w, "Unknown EPUB", http.StatusBadRequest)
		return
	}
	for _, h := range req.Highlights {
		if h.ID == "" || len(h.ID) > 256 {
			http.Error(w, "Invalid highlight identifier", http.StatusBadRequest)
			return
		}
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	existing := make(map[string]catalog.Note)
	for _, n := range s.lib.Notes() {
		if n.ItemID == it.ID {
			existing[n.ID] = n
		}
	}
	saved, deleted, unplaced := 0, 0, 0
	for _, deviceID := range req.Deleted {
		id := catalog.KOReaderNoteID(it.ID, deviceID)
		if _, found := existing[id]; !found {
			continue
		}
		if err := s.lib.DeleteNote(id); err != nil {
			http.Error(w, "Cannot delete highlight", http.StatusInternalServerError)
			return
		}
		delete(existing, id)
		deleted++
	}
	now := time.Now().Unix()
	for _, h := range req.Highlights {
		if strings.TrimSpace(h.Text) == "" {
			continue
		}
		id := catalog.KOReaderNoteID(it.ID, h.ID)
		p := parsePosition(h.Start)
		if p.Page < 1 || (it.Pages > 0 && p.Page > it.Pages) {
			p.Page = 1
			p.Location = ""
			unplaced++
		}
		n := catalog.Note{ID: id, ItemID: it.ID, Page: p.Page, Location: p.Location, Text: h.Text, Comment: h.Note, Updated: now}
		if old, found := existing[id]; found {
			if !h.NoteChanged {
				n.Comment = old.Comment
			}
			n.Updated = old.Updated
			if n == old {
				continue
			}
			n.Updated = now
		} else if h.Created > 0 && h.Created < float64(now) {
			n.Updated = int64(h.Created)
		}
		if err := s.lib.AddNote(n); err != nil {
			http.Error(w, "Cannot save highlight", http.StatusInternalServerError)
			return
		}
		existing[id] = n
		saved++
	}
	writeJSON(w, map[string]int{"saved": saved, "deleted": deleted, "notInText": unplaced})
}
