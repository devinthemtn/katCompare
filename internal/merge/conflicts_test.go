package merge

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"katcompare/internal/differ"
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

	// An outside edit ends the session's chain, so it gets a backup of its own,
	// beside the first rather than over it.
	write("edited")
	report, err := tr.SaveConflicts(path, "edited", "fourth")
	if err != nil {
		t.Fatal(err)
	}
	if report.Backup != path+".1.orig" || read(report.Backup) != "edited" {
		t.Errorf("backup after an outside edit = %q holding %q", report.Backup, read(report.Backup))
	}
	if got := read(path + ".orig"); got != "first" {
		t.Errorf("the first backup was replaced: %q", got)
	}

	// Nothing to write: no new backup and no record.
	write("same")
	fresh := NewTracker()
	r, err := fresh.SaveConflicts(path, "same", "same")
	if err != nil || r.Backup != "" || fresh.StatusOf(path) != nil || read(path+".1.orig") != "edited" {
		t.Errorf("no-op save: %+v %v", r, err)
	}
}

// mergeInto saves a merge that makes path hold want, the way the apps do.
func mergeInto(t *testing.T, tr *Tracker, path, want string) *SaveReport {
	t.Helper()
	old, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	diff := differ.New().CompareStrings("l", "r", string(old), want)
	report, err := tr.SaveMerged(path, New().ApplyToLeft(diff, NewChangeSelection(diff)))
	if err != nil {
		t.Fatal(err)
	}
	tr.Record(path, &Record{Report: report, Kind: KindMerge})
	if got, _ := os.ReadFile(path); string(got) != want {
		t.Fatalf("saved %q, want %q", got, want)
	}
	return report
}

func TestSaveMergedKeepsTheSessionsFirstBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("original\n"), 0644); err != nil {
		t.Fatal(err)
	}
	tr := NewTracker()

	first := mergeInto(t, tr, path, "first\n")
	second := mergeInto(t, tr, path, "second\n")
	if second.Backup != first.Backup {
		t.Errorf("second save's backup = %q, want the first's, %q", second.Backup, first.Backup)
	}
	if got, _ := os.ReadFile(first.Backup); string(got) != "original\n" {
		t.Errorf("backup after two saves = %q, want the original", got)
	}
	if len(second.Issues) != 0 {
		t.Errorf("issues = %v", second.Issues)
	}

	// After an outside edit the session's saves are forgotten, so the edited
	// version gets a backup of its own, beside the first.
	if err := os.WriteFile(path, []byte("edited\n"), 0644); err != nil {
		t.Fatal(err)
	}
	third := mergeInto(t, tr, path, "third\n")
	if third.Backup == first.Backup {
		t.Fatal("a save after an outside edit replaced the earlier backup")
	}
	if got, _ := os.ReadFile(first.Backup); string(got) != "original\n" {
		t.Errorf("first backup = %q, want the original", got)
	}
	if got, _ := os.ReadFile(third.Backup); string(got) != "edited\n" {
		t.Errorf("new backup = %q, want the edited version", got)
	}
}

func TestSavesNeverReplaceAnExistingOrig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("old\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".orig", []byte("the user's\n"), 0644); err != nil {
		t.Fatal(err)
	}

	report, err := SaveVerified(path, "new")
	if err != nil {
		t.Fatal(err)
	}
	if report.Backup != path+".1.orig" {
		t.Errorf("backup = %q, want the next free name", report.Backup)
	}
	if got, _ := os.ReadFile(path + ".orig"); string(got) != "the user's\n" {
		t.Errorf("existing .orig = %q, was replaced", got)
	}
	if got, _ := os.ReadFile(report.Backup); string(got) != "old\n" {
		t.Errorf("backup = %q", got)
	}
}

func TestSaveConflictsKeepsAMergesBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(path, []byte("original\n"), 0644); err != nil {
		t.Fatal(err)
	}
	tr := NewTracker()
	first := mergeInto(t, tr, path, "<<<<<<< a\nx\n=======\ny\n>>>>>>> b\n")
	report, err := tr.SaveConflicts(path, "<<<<<<< a\nx\n=======\ny\n>>>>>>> b\n", "x\n")
	if err != nil {
		t.Fatal(err)
	}
	if report.Backup != first.Backup {
		t.Errorf("backup = %q, want the merge's, %q", report.Backup, first.Backup)
	}
	if got, _ := os.ReadFile(report.Backup); string(got) != "original\n" {
		t.Errorf("backup = %q, want the original", got)
	}
}
