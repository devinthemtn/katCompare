package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestCopyFilesKeepsAFileThatAppeared(t *testing.T) {
	left, right := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(left, "new.txt"), "from left\n")
	writeFile(t, filepath.Join(left, "both.txt"), "x\n")
	writeFile(t, filepath.Join(right, "both.txt"), "y\n")
	a := NewApp(nil)
	if _, err := a.LoadComparison(left, right); err != nil {
		t.Fatal(err)
	}

	// Someone creates the file on the right after the comparison was loaded.
	writeFile(t, filepath.Join(right, "new.txt"), "made since\n")
	msg, err := a.CopyFiles([]string{"new.txt"}, "to-right")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "Copied 0 file(s)") || !strings.Contains(msg, "already exists") {
		t.Errorf("message = %q, want it to say the file already exists", msg)
	}
	if got, _ := os.ReadFile(filepath.Join(right, "new.txt")); string(got) != "made since\n" {
		t.Errorf("the file that appeared was replaced: %q", got)
	}
}

func TestSaveMergeTwiceKeepsTheOriginal(t *testing.T) {
	left, right := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(left, "f.txt"), "a\nb\n")
	writeFile(t, filepath.Join(right, "f.txt"), "A\nB\n")
	a := NewApp(nil)
	if _, err := a.LoadComparison(left, right); err != nil {
		t.Fatal(err)
	}

	// Two saves, each taking one change from the right.
	for range 2 {
		diff, err := a.GetDiff("f.txt")
		if err != nil {
			t.Fatal(err)
		}
		req := MergeSaveRequest{RelPath: "f.txt", Target: "left", Token: diff.Token}
		for i, l := range diff.Lines {
			if l.Type == "delete" {
				req.SelectedDeletions = append(req.SelectedDeletions, i)
			}
			if l.Type == "insert" {
				req.SelectedInsertions = append(req.SelectedInsertions, i)
				break
			}
		}
		if _, err := a.SaveMerge(req); err != nil {
			t.Fatal(err)
		}
		if _, err := a.LoadComparison(left, right); err != nil {
			t.Fatal(err)
		}
	}

	if got, _ := os.ReadFile(filepath.Join(left, "f.txt.orig")); string(got) != "a\nb\n" {
		t.Errorf("backup after two saves = %q, want the original", got)
	}
	if _, err := os.Stat(filepath.Join(left, "f.txt.1.orig")); err == nil {
		t.Error("the second save made a second backup")
	}
}

// TestOverlappingCalls makes the page's calls overlap, as they can when a load
// is slow. Run with -race, which reports any unguarded access.
func TestOverlappingCalls(t *testing.T) {
	fakeTools(t, "meld") // or it opens the real diff tool, over and over
	left, right := t.TempDir(), t.TempDir()
	for i := range 20 {
		writeFile(t, filepath.Join(left, fmt.Sprintf("f%d.txt", i)), "a\nleft\n")
		writeFile(t, filepath.Join(right, fmt.Sprintf("f%d.txt", i)), "a\nright\n")
	}
	writeFile(t, filepath.Join(left, "only-left.txt"), "x\n")
	a := NewApp(nil)
	if _, err := a.LoadComparison(left, right); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	call := func(f func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				f()
			}
		}()
	}
	call(func() { a.LoadComparison(left, right) })               //nolint:errcheck
	call(func() { a.GetDiff("f1.txt") })                         //nolint:errcheck
	call(func() { a.CheckTargetOnDisk("f2.txt", "left") })       //nolint:errcheck
	call(func() { a.CopyFiles([]string{"f3.txt"}, "to-right") }) //nolint:errcheck
	call(func() { a.OpenDirsInDiffTool() })                      //nolint:errcheck
	wg.Wait()

	if _, err := os.Stat(filepath.Join(right, "only-left.txt")); err == nil {
		t.Error("a copy that wasn't asked for happened")
	}
}
