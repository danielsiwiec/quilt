package catalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func runMonitor(t *testing.T, m *Monitor, scan func(context.Context) error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx, scan) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("monitor did not stop")
		}
	})
}

func nextScan(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(4 * time.Second):
		t.Fatal("media change missed")
	}
}

func TestWatchRecursiveAndAtomicChanges(t *testing.T) {
	root := t.TempDir()
	cfg := Config{Books: filepath.Join(root, "Books"), Magazines: filepath.Join(root, "Magazines"), Comics: filepath.Join(root, "Comics")}
	for _, dir := range cfg.roots() {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	m := NewMonitor(t.Context(), cfg)
	m.quiet = 30 * time.Millisecond
	// This test exercises native delivery without a poll masking a lost event.
	if m.watcher == nil || m.incomplete {
		if m.watcher != nil {
			m.watcher.Close()
		}
		t.Skip("native notifications unavailable")
	}
	m.check = time.Hour
	scans := make(chan struct{}, 32)
	runMonitor(t, m, func(context.Context) error { scans <- struct{}{}; return nil })
	for _, name := range []string{".hidden.pdf", "__MACOSX/bad.pdf", "@eaDir/ignored.epub", ".trash/a.cbz", "readme.txt", "book.epub.part"} {
		write(t, filepath.Join(cfg.Books, name), "not on the shelf")
	}
	if err := os.Symlink(filepath.Join(cfg.Books, ".hidden.pdf"), filepath.Join(cfg.Books, "link.pdf")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-scans:
		t.Fatal("temporary files triggered reindex")
	case <-time.After(4 * m.quiet):
	}
	incoming := filepath.Join(root, "incoming")
	write(t, filepath.Join(incoming, "Nested", "First.EPUB"), "first")
	dest := filepath.Join(cfg.Books, "Author")
	if err := os.Rename(incoming, dest); err != nil {
		t.Fatal(err)
	}
	nextScan(t, scans)
	// A second addition proves that the new subtree itself was subscribed.
	for _, file := range []string{"Next.epub", "metadata.opf", "cover.jpg"} {
		write(t, filepath.Join(dest, "Nested", file), "more")
		nextScan(t, scans)
	}
	write(t, filepath.Join(cfg.Magazines, "New Issue.PDF"), "issue")
	nextScan(t, scans)
	write(t, filepath.Join(cfg.Comics, "New.cbz"), "comic")
	nextScan(t, scans)
	if err := os.RemoveAll(dest); err != nil {
		t.Fatal(err)
	}
	nextScan(t, scans)
}

func TestMonitorReconcilesMissedEventsAndRetriesBusyScan(t *testing.T) {
	root := t.TempDir()
	m := &Monitor{roots: []string{root}, quiet: 10 * time.Millisecond, check: 15 * time.Millisecond}
	var err error
	if m.indexed, err = m.snapshot(t.Context()); err != nil {
		t.Fatal(err)
	}
	scans := make(chan struct{}, 8)
	// No event source. The directory check alone must discover this change.
	write(t, filepath.Join(root, "Series", "Issue.cbr"), "archive")
	busy := true
	runMonitor(t, m, func(context.Context) error {
		scans <- struct{}{}
		if busy {
			busy = false
			return errors.New("already scanning")
		}
		return nil
	})
	nextScan(t, scans)
	nextScan(t, scans)
	select {
	case <-scans:
		t.Fatal("idle library rescanned")
	case <-time.After(150 * time.Millisecond):
	}
	if err := os.RemoveAll(filepath.Join(root, "Series")); err != nil {
		t.Fatal(err)
	}
	nextScan(t, scans)
}

func TestMonitorCoalescesWritesAndDetectsRepair(t *testing.T) {
	dir := t.TempDir()
	m := &Monitor{roots: []string{dir}, quiet: 45 * time.Millisecond, check: 10 * time.Millisecond, incomplete: true}
	scans := make(chan struct{}, 8)
	runMonitor(t, m, func(context.Context) error { scans <- struct{}{}; return nil })
	p := filepath.Join(dir, "book.epub")
	for _, s := range []string{"", "part", "final"} {
		write(t, p, s)
	}
	nextScan(t, scans)
	select {
	case <-scans:
		t.Fatal("duplicate scan for same inputs")
	case <-time.After(125 * time.Millisecond):
	}
	write(t, p, "replaced in place")
	nextScan(t, scans)
}
