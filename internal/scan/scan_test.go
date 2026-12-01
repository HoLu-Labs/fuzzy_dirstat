package scan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoLu-Labs/fuzzy_dirstat/internal/pages"
)

func TestMain(m *testing.M) {
	pages.DispatchWorker()
	os.Exit(m.Run())
}

// buildTree creates a small fixture tree:
//
//	root/
//	  a.txt
//	  bad.pdf            (corrupt)
//	  .hidden.txt
//	  .secrets/deep.txt
//	  sub1/b.txt
//	  sub1/nested/c.jpg
//	  sub2/old.doc       (legacy: pages unknown)
func buildTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"a.txt":             "hello",
		"bad.pdf":           "%PDF-1.4 invalid",
		".hidden.txt":       "x",
		".secrets/deep.txt": "x",
		"sub1/b.txt":        "world",
		"sub1/nested/c.jpg": "ordinary text despite its extension",
		"sub2/old.doc":      "%PDF-1.4 invalid legacy filename",
	}
	for rel, content := range files {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func typeStats(sum *Summary, label string) *TypeStats {
	for i := range sum.Types {
		if sum.Types[i].Label == label {
			return &sum.Types[i]
		}
	}
	return nil
}

func TestRun(t *testing.T) {
	root := buildTree(t)
	progress := new(Progress)
	sum, err := Run(root, Options{ByDir: true, Progress: progress})
	if err != nil {
		t.Fatal(err)
	}

	if found, processed, walked := progress.Snapshot(); found != 5 || processed != 5 || !walked {
		t.Errorf("progress = (%d, %d, %t), want (5, 5, true)", found, processed, walked)
	}
	if sum.Documents != 5 {
		t.Errorf("documents = %d, want 5 (hidden files excluded)", sum.Documents)
	}
	if sum.Folders != 3 {
		t.Errorf("folders = %d, want 3 (sub1, sub1/nested, sub2; .secrets excluded)", sum.Folders)
	}
	// Three files contain plain text. Both malformed PDFs have unknown counts.
	if sum.Pages != 3 {
		t.Errorf("pages = %d, want 3", sum.Pages)
	}
	if sum.UnknownPages != 2 {
		t.Errorf("unknownPages = %d, want 2 (bad.pdf, old.doc)", sum.UnknownPages)
	}
	if len(sum.Errors) != 2 {
		t.Errorf("errors = %v, want both corrupt PDFs", sum.Errors)
	}

	if ts := typeStats(sum, "Text"); ts == nil || ts.Files != 3 {
		t.Errorf("Text stats = %+v, want 2 files", ts)
	}
	if ts := typeStats(sum, "PDF"); ts == nil || ts.Files != 2 || ts.UnknownPages != 2 {
		t.Errorf("PDF stats = %+v, want 1 file with unknown pages", ts)
	}

	dirs := map[string]DirStats{}
	for _, d := range sum.Dirs {
		dirs[d.Name] = d
	}
	if d := dirs["(root)"]; d.Files != 2 {
		t.Errorf("(root) files = %d, want 2", d.Files)
	}
	if d := dirs["sub1"]; d.Files != 2 || d.Pages != 2 {
		t.Errorf("sub1 = %+v, want 2 files 2 pages", d)
	}
	if d := dirs["sub2"]; d.Files != 1 || d.UnknownPages != 1 {
		t.Errorf("sub2 = %+v, want 1 file with unknown pages", d)
	}
}

func TestNestedFolderRollups(t *testing.T) {
	root := buildTree(t)
	if err := os.MkdirAll(filepath.Join(root, "sub1", "nested", "empty"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub1", "nested", "bad.pdf"), []byte("%PDF-1.4 invalid"), 0644); err != nil {
		t.Fatal(err)
	}
	sum, err := Run(root, Options{ByDir: true, NestedDirs: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(sum.Dirs) != 3 || sum.Dirs[0].Name != "(root)" || sum.Dirs[0].Files != 2 {
		t.Fatalf("top-level rows = %+v", sum.Dirs)
	}
	parent := sum.Dirs[1]
	if parent.Name != "sub1" || parent.Files != 3 || parent.Pages != 2 || parent.UnknownPages != 1 || len(parent.Children) != 1 {
		t.Fatalf("parent = %+v", parent)
	}
	nested := parent.Children[0]
	if nested.Name != "nested" || nested.Files != 2 || nested.Pages != 1 || nested.UnknownPages != 1 || parent.Bytes != nested.Bytes+int64(len("world")) {
		t.Fatalf("nested = %+v", nested)
	}
	if len(nested.Children) != 1 || nested.Children[0].Name != "empty" || nested.Children[0].Files != 0 {
		t.Fatalf("empty folder missing from %+v", nested.Children)
	}
	var files, pages, unknown, bytes int64
	for _, d := range sum.Dirs {
		files += d.Files
		pages += d.Pages
		unknown += d.UnknownPages
		bytes += d.Bytes
	}
	if files != sum.Documents || pages != sum.Pages || unknown != sum.UnknownPages || bytes != sum.Bytes {
		t.Fatal("top-level folder totals do not match the inventory")
	}
}

func TestRunHidden(t *testing.T) {
	root := buildTree(t)
	sum, err := Run(root, Options{Hidden: true, Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if sum.Documents != 7 {
		t.Errorf("documents = %d, want 7 with hidden included", sum.Documents)
	}
	if sum.Folders != 4 {
		t.Errorf("folders = %d, want 4 with .secrets included", sum.Folders)
	}
}

func TestOversizedBufferedFileStaysInInventory(t *testing.T) {
	root := t.TempDir()
	f, err := os.Create(filepath.Join(root, "large.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString("%PDF-1.7\n"); err != nil {
		t.Fatal(err)
	}
	const size = 512<<20 + 1
	if err = f.Truncate(size); err != nil {
		f.Close()
		t.Skipf("sparse file unavailable: %v", err)
	}
	f.Close()
	if err := os.WriteFile(filepath.Join(root, "note.txt"), []byte("one page"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := Run(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got.Documents != 2 || got.Pages != 1 || got.UnknownPages != 1 || got.Bytes != size+8 || len(got.Errors) != 1 || !strings.Contains(got.Errors[0].Err, "buffer limit") {
		t.Fatalf("incomplete inventory: %+v", got)
	}
}
