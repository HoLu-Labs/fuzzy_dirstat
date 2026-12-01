package pages

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HoLu-Labs/fuzzy_dirstat/pagination"
)

func TestMain(m *testing.M) {
	DispatchWorker()
	os.Exit(m.Run())
}

func TestWorkerRestartsAfterProcessLoss(t *testing.T) {
	w, err := NewWorker(pagination.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	if err := w.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(path, []byte("one page"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Count(path); err == nil || !strings.Contains(err.Error(), "worker stopped") {
		t.Fatalf("lost worker: %v", err)
	}
	got, err := w.Count(path)
	if err != nil || got.Pages != 1 {
		t.Fatalf("next count: %+v, %v", got, err)
	}
	// A reused worker could have died while idle or retained memory
	// from a previous file. Retry this file once in a clean process.
	if err := w.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	got, err = w.Count(path)
	if err != nil || got.Pages != 1 {
		t.Fatalf("retry: %+v, %v", got, err)
	}

}
