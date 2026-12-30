package server

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwaples/rardecode/v2"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
	"kavita/internal/catalog"
)

const maxPage = 48 << 20

type entry struct {
	name string
	open func() (io.ReadCloser, error)
}

// Read archive entries in place. File names from the archive never become
// filesystem paths. Natural sort handles "2.jpg" before "10.jpg".
func archive(b catalog.Item, page int) (int, []byte, error) {
	var entries []entry
	if b.Format == "cbr" {
		files, err := rardecode.List(b.File, rardecode.MaxDictionarySize(64<<20))
		if err != nil {
			return 0, nil, err
		}
		for _, f := range files {
			if !f.IsDir && f.LinkType == 0 && catalog.IsPage(f.Name) {
				entries = append(entries, entry{f.Name, f.Open})
			}
		}
	} else {
		z, err := zip.OpenReader(b.File)
		if err != nil {
			return 0, nil, err
		}
		defer z.Close()
		for _, f := range z.File {
			if catalog.IsPage(f.Name) {
				entries = append(entries, entry{f.Name, f.Open})
			}
		}
	}
	n := len(entries)
	if n == 0 || page > n || page < 0 {
		return 0, nil, ErrMissing
	}
	if page == 0 {
		return n, nil, nil
	}
	cmp := collate.New(language.Und, collate.Numeric, collate.IgnoreCase)
	slices.SortStableFunc(entries, func(a, b entry) int { return cmp.CompareString(a.name, b.name) })
	if b.Format == "epub" {
		for i, e := range entries {
			if strings.Contains(strings.ToLower(path.Base(e.name)), "cover") {
				page = i + 1
				break
			}
		}
	}
	f, err := entries[page-1].open()
	if err != nil {
		return 0, nil, err
	}
	defer f.Close()
	body, err := io.ReadAll(io.LimitReader(f, maxPage+1))
	if err != nil || len(body) > maxPage || !strings.HasPrefix(http.DetectContentType(body), "image/") {
		return 0, nil, ErrInvalid
	}
	return n, body, nil
}

func (s *Server) pages(w http.ResponseWriter, r *http.Request) {
	b, ok := s.get(r.PathValue("id"))
	if !ok || b.File == "" || (b.Format != "cbz" && b.Format != "cbr") {
		http.NotFound(w, r)
		return
	}
	page := 0
	if value := r.PathValue("page"); value != "" {
		var err error
		page, err = strconv.Atoi(value)
		if err != nil || page < 1 {
			http.NotFound(w, r)
			return
		}
	}
	select {
	case s.workers <- struct{}{}:
	case <-r.Context().Done():
		return
	}
	count, data, err := archive(b, page)
	<-s.workers
	if err != nil {
		result(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private,max-age=3600")
	if page == 0 {
		jsonResponse(w, map[string]int{"pages": count})
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(data))
	http.ServeContent(w, r, "page", time.Unix(b.Modified, 0), bytes.NewReader(data))
}

func source(b catalog.Item) ([]byte, error) {
	if b.Cover != "" {
		if f, err := os.Open(b.Cover); err == nil {
			defer f.Close()
			return io.ReadAll(io.LimitReader(f, maxPage))
		}
	}
	if b.File == "" {
		return nil, ErrMissing
	}
	if b.Format == "pdf" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, "pdftoppm", "-f", "1", "-l", "1", "-scale-to", "640", "-singlefile", "-jpeg", b.File).Output()
	}
	_, buf, err := archive(b, 1)
	return buf, err
}

func renderCover(b catalog.Item, dest string) error {
	body, err := source(b)
	if err != nil {
		return err
	}
	conf, _, err := image.DecodeConfig(bytes.NewReader(body))
	if err != nil || conf.Width <= 0 || conf.Height <= 0 || int64(conf.Width)*int64(conf.Height) > 32000000 {
		return errors.New("invalid cover")
	}
	img, _, err := image.Decode(bytes.NewReader(body))
	if err != nil {
		return err
	}
	ratio := min(1.0, 420.0/float64(conf.Width), 640.0/float64(conf.Height))
	if ratio < 1 {
		thumb := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(conf.Width)*ratio)), max(1, int(float64(conf.Height)*ratio))))
		draw.ApproxBiLinear.Scale(thumb, thumb.Bounds(), img, img.Bounds(), draw.Src, nil)
		img = thumb
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".cover-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = jpeg.Encode(tmp, img, &jpeg.Options{Quality: 87})
	if closeErr := tmp.Close(); closeErr != nil {
		return closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dest)
}

func (s *Server) ServeCover(w http.ResponseWriter, r *http.Request, id string) {
	b, ok := s.get(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	version := b.Modified
	if info, err := os.Stat(b.Cover); err == nil {
		version = info.ModTime().UnixNano()
	}
	dest := filepath.Join(s.config.Data, "covers", fmt.Sprintf("%s-%d.jpg", b.ID, version))
	if _, err := os.Stat(dest); err != nil {
		_, err, _ = s.media.Do(dest, func() (any, error) {
			s.workers <- struct{}{}
			defer func() { <-s.workers }()
			return nil, renderCover(b, dest)
		})
		if err != nil {
			http.NotFound(w, r)
			return
		}
	}
	// A versioned API request may already require no-store.
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "private,max-age=86400")
	}
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeFile(w, r, dest)
}
