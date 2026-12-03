package merge

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestTrackerSaveConflicts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.txt")
	write := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0644); err != nil {
			t.Fatal(err)
		}
	}
	read := func(p string) string {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	write("first")
	tr := NewTracker()
	if _, err := tr.SaveConflicts(path, "first", "second"); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.SaveConflicts(path, "second", "third"); err != nil {
		t.Fatal(err)
	}
	if got := read(path + ".orig"); got != "first" || read(path) != "third" {
		t.Errorf("backup = %q, file = %q", got, read(path))
	}
	if _, err := tr.SaveConflicts(path, "stale", "x"); !errors.Is(err, ErrChangedOnDisk) || read(path) != "third" {
		t.Errorf("err = %v, file = %q", err, read(path))
	}

	// An outside edit ends the session's chain, so it gets a backup of its own.
	write("edited")
	if _, err := tr.SaveConflicts(path, "edited", "fourth"); err != nil {
		t.Fatal(err)
	}
	if got := read(path + ".orig"); got != "edited" {
		t.Errorf("backup after an outside edit = %q", got)
	}

	// Nothing to write: no new backup and no record.
	write("same")
	fresh := NewTracker()
	r, err := fresh.SaveConflicts(path, "same", "same")
	if err != nil || r.Backup != "" || fresh.StatusOf(path) != nil || read(path+".orig") != "edited" {
		t.Errorf("no-op save: %+v %v", r, err)
	}
}
