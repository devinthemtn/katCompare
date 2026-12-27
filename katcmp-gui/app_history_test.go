package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"katcompare/internal/gitload"
)

// historyApp compares HEAD with the working tree in a repository where f.txt has
// two commits and an edit.
func historyApp(t *testing.T) (*App, string) {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=Ann", "GIT_AUTHOR_EMAIL=a@a", "GIT_COMMITTER_NAME=Ann", "GIT_COMMITTER_EMAIL=a@a")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(s string) {
		if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte(s), 0644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q", "-b", "main")
	for _, v := range []string{"one", "two"} {
		write(v + "\n")
		run("add", ".")
		run("commit", "-qm", v)
	}
	write("edited\n")
	orig, _ := os.Getwd()
	t.Cleanup(func() { os.Chdir(orig) }) //nolint:errcheck
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	a := NewApp(nil)
	if _, err := a.LoadGitComparison("HEAD", ""); err != nil {
		t.Fatal(err)
	}
	return a, dir
}

func TestLoadHistory(t *testing.T) {
	a, _ := historyApp(t)
	target, err := a.HistoryTarget("f.txt")
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.LoadHistory(target, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.History == nil || res.History.Path != "f.txt" || len(res.Files) != 3 {
		t.Fatalf("result = %+v", res)
	}
	top, second := res.Files[0], res.Files[1]
	if top.RelPath != gitload.WorkingKey || second.Version.Subject != "two" || second.Version.Author != "Ann" || second.Version.Status != "M" {
		t.Errorf("rows = %+v, %+v", top, second.Version)
	}

	diff, err := a.GetDiff(second.RelPath)
	if err != nil {
		t.Fatal(err)
	}
	if diff.Lines[0].Content != "one" || diff.Lines[1].Content != "two" || diff.CanMerge || diff.LeftEditable || diff.RightEditable {
		t.Errorf("diff = %+v", diff)
	}
	if _, err := a.SaveMerge(MergeSaveRequest{RelPath: top.RelPath, Target: "right"}); err != errHistory {
		t.Errorf("SaveMerge: err = %v", err)
	}
	if _, err := a.HistoryTarget(top.RelPath); err == nil {
		t.Error("a version has no history of its own")
	}

	if res, err = a.LoadHistory(target, true); err != nil || !res.History.AgainstWorking {
		t.Fatalf("against the working copy: %+v, %v", res, err)
	}
	if diff, err = a.GetDiff(second.RelPath); err != nil || diff.Lines[1].Content != "edited" || !diff.RightEditable || diff.CanMerge {
		t.Errorf("against the working copy: %+v, %v", diff, err)
	}

	// Going back is loading the comparison again.
	if res, err = a.LoadGitComparison("HEAD", ""); err != nil || res.History != nil || res.Files[0].RelPath != "f.txt" {
		t.Fatalf("going back: %+v, %v", res, err)
	}
	if diff, err = a.GetDiff("f.txt"); err != nil || !diff.CanMerge {
		t.Errorf("after going back: %+v, %v", diff, err)
	}
}

// A history that can't be shown leaves the open file as it was, so that its
// merge can still be saved.
func TestFailedHistoryKeepsTheComparison(t *testing.T) {
	a, left := mergeDirs(t)
	diff, err := a.GetDiff("f.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.HistoryTarget("f.txt"); err == nil {
		t.Fatal("there's no repository here")
	}
	if _, err := a.LoadHistory(gitload.HistoryTarget{Path: filepath.Join(left, "f.txt")}, false); err == nil {
		t.Fatal("there's no repository here")
	}
	if _, err := a.SaveMerge(MergeSaveRequest{RelPath: "f.txt", Target: "left", Token: diff.Token}); err != nil {
		t.Errorf("the open file can't be saved any more: %v", err)
	}
}

func TestHistoryFromAPath(t *testing.T) {
	_, dir := historyApp(t)
	if err := os.Chdir(os.TempDir()); err != nil {
		t.Fatal(err)
	}
	a := NewApp(nil)
	res, err := a.LoadHistory(gitload.HistoryTarget{Path: filepath.Join(dir, "f.txt")}, false)
	if err != nil || len(res.Files) != 3 {
		t.Fatalf("%+v, %v", res, err)
	}
	if res, err := a.LoadComparison(dir, dir); err != nil || res.History != nil || a.history != nil {
		t.Errorf("comparing folders should leave the history: %v", err)
	}
}

// A newer load calls off a history that's still reading git, so that the history
// can't replace what was asked for last.
func TestNewerLoadCallsOffHistory(t *testing.T) {
	a, _ := historyApp(t)
	ctx := a.startLoad()
	if _, err := a.LoadGitComparison("HEAD", ""); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() == nil {
		t.Error("a comparison should call off the history")
	}
	ctx = a.startLoad()
	a.CancelHistory()
	if ctx.Err() == nil {
		t.Error("not cancelled")
	}
}

func TestUnreadableVersionSaysWhichOne(t *testing.T) {
	a, dir := historyApp(t)
	if err := os.WriteFile(filepath.Join(dir, "d.dat"), []byte("a\x00b"), 0644); err != nil {
		t.Fatal(err)
	}
	commit := func(subject string) {
		for _, args := range [][]string{{"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", subject}} {
			if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("%s", out)
			}
		}
	}
	commit("binary one")
	if err := os.WriteFile(filepath.Join(dir, "d.dat"), []byte("text\n"), 0644); err != nil {
		t.Fatal(err)
	}
	commit("text one")
	res, err := a.LoadHistory(gitload.HistoryTarget{Path: filepath.Join(dir, "d.dat")}, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.GetDiff(res.Files[1].RelPath)
	if err == nil || !strings.Contains(err.Error(), "binary one") || strings.Contains(err.Error(), "Compare again") {
		t.Errorf("err = %v", err)
	}
}
