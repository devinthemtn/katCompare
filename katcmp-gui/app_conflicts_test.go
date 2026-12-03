package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"katcompare/internal/gitload"
)

func loadConflictRepo(t *testing.T) (*App, string) {
	t.Helper()
	dir := conflictRepo(t)
	a := NewApp(nil)
	result, err := a.LoadGitComparison("HEAD", "")
	if err != nil {
		t.Fatal(err)
	}
	if result.Conflicts != 1 || result.Operation.Continue != "git merge --continue" {
		t.Fatalf("result = %+v", result)
	}
	return a, dir
}

func TestConflictDetails(t *testing.T) {
	a, _ := loadConflictRepo(t)
	dto, err := a.GetConflicts("f.txt")
	if err != nil {
		t.Fatal(err)
	}
	b := dto.Blocks[0]
	if !b.HasBase || len(b.Base) != 1 || b.Base[0] != "base1" || len(b.Rows) != 1 || !b.Rows[0].HasTheirs {
		t.Errorf("block = %+v", b)
	}
}

func TestCustomResultAndFinish(t *testing.T) {
	a, dir := loadConflictRepo(t)
	dto, _ := a.GetConflicts("f.txt")
	res, err := a.SaveConflicts(ConflictSaveRequest{RelPath: "f.txt", Hash: dto.Hash,
		Choices: []string{"custom", "theirs"}, Custom: []string{"by hand\nin two lines", ""}, MarkResolved: true})
	if err != nil || res.Command != "git merge --continue" {
		t.Fatalf("res = %+v, %v", res, err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "f.txt"))
	if want := "a\nby hand\nin two lines\nb\nc\nd\ne\nother2\nf\n"; string(got) != want {
		t.Errorf("file = %q", got)
	}
}

func TestSaveConflictsRefusesOutsideEdit(t *testing.T) {
	a, dir := loadConflictRepo(t)
	path := filepath.Join(dir, "f.txt")
	dto, _ := a.GetConflicts("f.txt")
	content, _ := os.ReadFile(path)
	edited := "edited\n" + string(content) // the same number of conflicts
	if err := os.WriteFile(path, []byte(edited), 0644); err != nil {
		t.Fatal(err)
	}
	res, err := a.SaveConflicts(ConflictSaveRequest{RelPath: "f.txt", Hash: dto.Hash, Choices: []string{"ours", "ours"}})
	if err != nil || !res.Changed {
		t.Errorf("res = %+v, %v", res, err)
	}
	if got, _ := os.ReadFile(path); string(got) != edited {
		t.Errorf("file = %q", got)
	}
}

func TestLeftoverMarkersNeedConfirming(t *testing.T) {
	a, dir := loadConflictRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("a\n<<<<<<< HEAD\nx\n"), 0644); err != nil {
		t.Fatal(err)
	}
	dto, _ := a.GetConflicts("f.txt")
	req := ConflictSaveRequest{RelPath: "f.txt", Hash: dto.Hash, MarkResolved: true}
	if res, err := a.SaveConflicts(req); err != nil || res.MarkerLine != 2 {
		t.Fatalf("res = %+v, %v", res, err)
	}
	req.AllowMarkers = true
	if res, err := a.SaveConflicts(req); err != nil || res.Finish == "" {
		t.Fatalf("res = %+v, %v", res, err)
	}
}

func TestResolveWholeFile(t *testing.T) {
	dir := conflictRepo(t)
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		cmd.Run() //nolint:errcheck // conflicts are expected
	}
	run("merge", "--abort")
	run("rm", "-q", "f.txt")
	run("commit", "-qm", "delete")
	run("merge", "-q", "other")

	a := NewApp(nil)
	if _, err := a.LoadGitComparison("HEAD", ""); err != nil {
		t.Fatal(err)
	}
	dto, err := a.GetConflicts("f.txt")
	if err != nil || !dto.Whole || dto.HasOurs || !dto.HasTheirs {
		t.Fatalf("dto = %+v, %v", dto, err)
	}
	if diff, err := a.GetDiff("f.txt"); err != nil || diff.CanMerge {
		t.Errorf("a whole-file conflict has no lines to merge: %v", err)
	}
	res, err := a.ResolveWholeFile("f.txt", "ours")
	if err != nil || !strings.Contains(res.Message, "Deleted") || res.Finish == "" {
		t.Fatalf("res = %+v, %v", res, err)
	}
	// Nothing differs from HEAD now, which mustn't be an error.
	if result, err := a.LoadGitComparison("HEAD", ""); err != nil || len(result.Files) != 0 || result.Conflicts != 0 {
		t.Errorf("reload = %+v, %v", result, err)
	}
}

func TestMergetoolMode(t *testing.T) {
	dir := conflictRepo(t)
	local := filepath.Join(t.TempDir(), "local")
	if err := os.WriteFile(local, []byte("a\nmain1\nb\nc\nd\ne\nmain2\nf\n"), 0644); err != nil {
		t.Fatal(err)
	}
	tool, err := gitload.NewMergetool([]string{"", local, local, "f.txt"})
	if err != nil {
		t.Fatal(err)
	}
	a := NewApp(nil)
	a.mergetool = tool
	result, err := a.LoadGitComparison("", "")
	if err != nil || !result.Mergetool || len(result.Files) != 1 || !result.Files[0].Conflicted {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if a.exitCode() != 1 {
		t.Error("closing early should exit 1")
	}
	if a.OpenInDiffTool("f.txt") == nil || a.ResolveConflict("f.txt") == nil {
		t.Error("other tools should be refused")
	}
	if diff, err := a.GetDiff("f.txt"); err != nil || diff.LeftEditable || !diff.RightEditable {
		t.Errorf("diff = %+v, %v", diff, err)
	}
	res, err := saveConflicts(t, a, []string{"ours", "theirs"}, true)
	if err != nil || !res.Quit || a.exitCode() != 0 {
		t.Fatalf("res = %+v, %v, exit %d", res, err, a.exitCode())
	}
	if out, _ := exec.Command("git", "-C", dir, "ls-files", "-u").Output(); len(out) == 0 {
		t.Error("staging is git's job as a merge tool")
	}

	if _, err := gitload.NewMergetool([]string{"a", "b"}); err == nil {
		t.Error("missing arguments should fail")
	}
}
