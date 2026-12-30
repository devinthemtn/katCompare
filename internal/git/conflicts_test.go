package git

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_EDITOR=true",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	cmd.Run() //nolint:errcheck // conflicts are expected
}

func put(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestUnmergedKindsAndTakeSide(t *testing.T) {
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main")
	for _, n := range []string{"both é.txt", "we deleted.txt", "they-deleted.txt"} {
		put(t, dir, n, "base\n")
	}
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-qm", "base")
	gitRun(t, dir, "checkout", "-qb", "other")
	put(t, dir, "both é.txt", "t\n")
	put(t, dir, "we deleted.txt", "t\n")
	put(t, dir, "added.txt", "t\n")
	os.Remove(filepath.Join(dir, "they-deleted.txt")) //nolint:errcheck
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-qm", "t")
	gitRun(t, dir, "checkout", "-q", "main")
	put(t, dir, "both é.txt", "o\n")
	put(t, dir, "they-deleted.txt", "o\n")
	put(t, dir, "added.txt", "o\n")
	os.Remove(filepath.Join(dir, "we deleted.txt")) //nolint:errcheck
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-qm", "o")
	gitRun(t, dir, "merge", "-q", "other")

	got, err := Unmerged(dir)
	want := map[string]Kind{"both é.txt": BothModified, "we deleted.txt": DeletedByUs, "they-deleted.txt": DeletedByThem, "added.txt": BothAdded}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Unmerged = %v, %v", got, err)
	}

	if err := TakeSide(dir, "we deleted.txt", DeletedByUs, "ours"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "we deleted.txt")); !os.IsNotExist(err) {
		t.Error("our deletion wasn't kept")
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "we deleted.txt.orig")); string(data) != "t\n" {
		t.Errorf("backup = %q", data)
	}
	if err := TakeSide(dir, "they-deleted.txt", DeletedByThem, "ours"); err != nil {
		t.Fatal(err)
	}
	if err := TakeSide(dir, "both é.txt", BothModified, "theirs"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "both é.txt")); string(data) != "t\n" {
		t.Errorf("theirs = %q", data)
	}
	if err := TakeSide(dir, "added.txt", BothAdded, "neither"); err == nil {
		t.Error("an unknown side should fail")
	}
	if got, _ := Unmerged(dir); len(got) != 1 {
		t.Errorf("left = %v", got)
	}
}

func TestChangedFilesOddNames(t *testing.T) {
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q", "-b", "main")
	names := []string{"with space.txt", "café.txt", "q\"uote.txt"}
	for _, n := range names {
		put(t, dir, n, "a\n")
	}
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-qm", "base")
	for _, n := range names {
		put(t, dir, n, "b\n")
	}
	files, err := ChangedFiles(dir, "HEAD", "")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, f := range files {
		seen[f.Path] = true
	}
	for _, n := range names {
		if !seen[n] {
			t.Errorf("%q missing from %+v", n, files)
		}
	}
	b := NewBatch(dir)
	defer b.Close()
	if _, _, ok := b.File("HEAD", "missing one.txt"); ok {
		t.Error("found a file that isn't there")
	}
	again := map[string]func() (string, error){}
	for _, n := range names { // still in step after a missing file
		got, read, ok := b.File("HEAD", n)
		if !ok || got != "a\n" {
			t.Fatalf("%q = %q, %v", n, got, ok)
		}
		again[n] = read
	}
	// Reading it again gives the same version once HEAD has moved.
	gitRun(t, dir, "commit", "-qam", "changed")
	for n, read := range again {
		if got, err := read(); err != nil || got != "a\n" {
			t.Errorf("%q read again = %q, %v", n, got, err)
		}
	}
}

func TestParseNameStatusRename(t *testing.T) {
	got := parseNameStatus("R100\x00old name\x00new name\x00D\x00gone\x00")
	want := []FileStatus{{Path: "new name", Status: 'M'}, {Path: "gone", Status: 'D'}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestCurrentOperation(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"merge", []string{"merge", "-q", "other"}},
		{"rebase", []string{"rebase", "other"}},
		{"cherry-pick", []string{"cherry-pick", "other"}},
		{"revert", []string{"revert", "--no-edit", "HEAD~1"}},
	} {
		dir := conflictRepo(t)
		gitRun(t, dir, "merge", "--abort")
		if tc.name == "revert" {
			put(t, dir, "conflict.txt", "main again\n")
			gitRun(t, dir, "commit", "-qam", "again")
		}
		gitRun(t, dir, tc.args...)
		op := CurrentOperation(dir)
		if op.Name != tc.name || !strings.Contains(op.Continue, tc.name) || op.Ours == "" {
			t.Errorf("%s: %+v", tc.name, op)
		}
		gitRun(t, dir, tc.name, "--abort")
		if op := CurrentOperation(dir); op.Name != "" || op.Continue != "" {
			t.Errorf("after aborting the %s: %+v", tc.name, op)
		}
	}

	// A linked worktree keeps its state elsewhere.
	dir := conflictRepo(t)
	gitRun(t, dir, "merge", "--abort")
	linked := filepath.Join(t.TempDir(), "linked")
	gitRun(t, dir, "worktree", "add", "-q", "-b", "third", linked, "main")
	gitRun(t, linked, "merge", "-q", "other")
	if op := CurrentOperation(linked); op.Name != "merge" {
		t.Errorf("worktree: %+v", op)
	}
	if op := CurrentOperation(dir); op.Name != "" {
		t.Errorf("main worktree: %+v", op)
	}
}
