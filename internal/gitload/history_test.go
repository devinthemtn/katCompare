package gitload

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"katcompare/internal/file"
	"katcompare/internal/git"
)

// repo is a temporary repository to build a history in.
type repo struct {
	t   *testing.T
	dir string
}

func newRepo(t *testing.T) repo {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := repo{t, dir}
	r.git("init", "-q", "-b", "main")
	return r
}

func (r repo) git(args ...string) {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", r.dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Ann", "GIT_AUTHOR_EMAIL=a@a", "GIT_COMMITTER_NAME=Ann", "GIT_COMMITTER_EMAIL=a@a")
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (r repo) write(name, content string) {
	r.t.Helper()
	path := filepath.Join(r.dir, name)
	os.MkdirAll(filepath.Dir(path), 0755) //nolint:errcheck
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		r.t.Fatal(err)
	}
}

func (r repo) commit(subject string) {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-qm", subject)
}

func (r repo) history(name string, working bool) *History {
	r.t.Helper()
	target, err := TargetForFiles(context.Background(), filepath.Join(r.dir, name))
	if err != nil {
		r.t.Fatal(err)
	}
	h, err := LoadHistory(context.Background(), target, working)
	if err != nil {
		r.t.Fatal(err)
	}
	return h
}

// text returns a side's text, or "-" when the file isn't on that side.
func text(t *testing.T, fi *file.FileInfo) string {
	t.Helper()
	if fi == nil {
		return "-"
	}
	s, err := fi.Text()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// describe is each row as "status subject: left > right".
func describe(t *testing.T, h *History) string {
	t.Helper()
	var rows []string
	for _, r := range h.Rows {
		c := h.All[r.Key]
		rows = append(rows, string(rune(r.Status))+" "+r.Subject+": "+text(t, c.LeftFile)+" > "+text(t, c.RightFile))
	}
	return strings.Join(rows, "\n")
}

func expect(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

const body = "1\n2\n3\n4\n5\n6\n7\n8\n"

func TestHistoryFollowsAFile(t *testing.T) {
	r := newRepo(t)
	r.write("sub/old né.txt", body)
	r.commit("one")
	r.write("other.txt", "x")
	r.commit("unrelated")
	r.git("mv", "sub/old né.txt", "sub/new [a].txt")
	r.write("sub/new [a].txt", body+"9\n")
	r.commit("rename")
	r.write("sub/new [a].txt", body+"10\n")

	h := r.history("sub/new [a].txt", false)
	expect(t, describe(t, h), "M Uncommitted changes: "+body+"9\n > "+body+"10\n\n"+
		"R rename: "+body+" > "+body+"9\n\nA one: - > "+body)
	if row := h.Rows[1]; row.OldPath != "sub/old né.txt" || row.Author != "Ann" || len(row.Date) != 10 {
		t.Errorf("row = %+v", row)
	}
	if c := h.All[h.Rows[1].Key]; !strings.HasPrefix(c.LeftFile.Path, "git:") || !strings.HasPrefix(c.RightFile.Path, "git:") {
		t.Errorf("committed sides should be git paths: %q, %q", c.LeftFile.Path, c.RightFile.Path)
	}

	h = h.Against(true)
	expect(t, describe(t, h), "M Uncommitted changes: "+body+"9\n > "+body+"10\n\n"+
		"R rename: "+body+"9\n > "+body+"10\n\nA one: "+body+" > "+body+"10\n")
}

// The refs handed to an external diff tool have to give the same change.
func TestHistoryRefs(t *testing.T) {
	r := newRepo(t)
	r.write("a.txt", body)
	r.commit("one")
	r.git("mv", "a.txt", "b.txt")
	r.write("b.txt", body+"9\n")
	r.commit("rename")
	h := r.history("b.txt", false)
	diff := func(h *History, key string) string {
		left, right, oldPath, newPath, err := h.Refs(key)
		if err != nil {
			t.Fatal(err)
		}
		args := []string{"-C", r.dir, "diff", "-M", "--name-status", left}
		if right != "" {
			args = append(args, right)
		}
		out, err := exec.Command("git", append(args, "--", oldPath, newPath)...).Output()
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	if got := diff(h, h.Rows[0].Key); !strings.HasPrefix(got, "R") || strings.Count(got, "\n") != 1 {
		t.Errorf("rename: %q", got)
	}
	expect(t, diff(h, h.Rows[1].Key), "A\ta.txt\n")
	h = h.Against(true)
	if got := diff(h, h.Rows[1].Key); !strings.HasPrefix(got, "R") {
		t.Errorf("against the working copy: %q", got)
	}
}

func TestHistoryOfDeletedFile(t *testing.T) {
	r := newRepo(t)
	r.write("keep.txt", "k")
	r.write("gone/f.txt", "a\n")
	r.commit("add")
	r.git("rm", "-q", "gone/f.txt")
	r.commit("delete")
	// Its folder is gone too.
	h := r.history("gone/f.txt", false)
	expect(t, describe(t, h), "D delete: a\n > -\nA add: - > a\n")
	h = h.Against(true)
	expect(t, describe(t, h), "D delete: - > -\nA add: a\n > -")

	r.write("gone/f.txt", "b\n")
	r.git("add", "-A")
	expect(t, describe(t, r.history("gone/f.txt", false)), "A Uncommitted changes: - > b\n\nD delete: a\n > -\nA add: - > a\n")
	r.commit("again")
	expect(t, describe(t, r.history("gone/f.txt", false)), "A again: - > b\n\nD delete: a\n > -\nA add: - > a\n")

	os.Remove(filepath.Join(r.dir, "gone/f.txt"))
	if got := describe(t, r.history("gone/f.txt", false)); !strings.HasPrefix(got, "D Uncommitted changes: b\n > -\n") {
		t.Errorf("deleted, not committed: %s", got)
	}
}

func TestHistoryLimit(t *testing.T) {
	r := newRepo(t)
	for _, s := range []string{"1", "2", "3"} {
		r.write("f.txt", s)
		r.commit(s)
	}
	for limit, wantMore := range map[int]bool{2: true, 3: false} {
		versions, more, err := git.FileHistory(context.Background(), r.dir, "HEAD", "f.txt", limit)
		if err != nil || len(versions) != limit || more != wantMore || versions[0].Subject != "3" {
			t.Errorf("limit %d: %d versions, more=%v, err=%v", limit, len(versions), more, err)
		}
	}
}

func TestHistoryFromRefs(t *testing.T) {
	r := newRepo(t)
	r.write("f.txt", "main")
	r.commit("base")
	r.git("checkout", "-qb", "feature")
	r.write("only.txt", "x")
	r.write("f.txt", "feature")
	r.commit("on feature")
	r.git("checkout", "-q", "main")
	r.write("f.txt", "edited")

	h, err := LoadHistory(context.Background(), TargetForRefs(context.Background(), r.dir, "main", "feature", "f.txt"), false)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, describe(t, h), "M on feature: main > feature\nA base: - > main")
	// A file only the left side has.
	if got := TargetForRefs(context.Background(), r.dir, "feature", "main", "only.txt"); got.Ref != "feature" {
		t.Errorf("ref = %q, want the left one", got.Ref)
	}
}

func TestHistoryErrors(t *testing.T) {
	r := newRepo(t)
	r.write("b.bin", "a\x00b")
	r.write("was.dat", "a\x00b")
	r.commit("one")
	r.write("was.dat", "text\n")
	r.commit("two")
	r.write("new.txt", "x")

	refused := func(want string, paths ...string) {
		t.Helper()
		target, err := TargetForFiles(context.Background(), paths...)
		if err == nil {
			_, err = LoadHistory(context.Background(), target, false)
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: err = %v, want %q", paths, err, want)
		}
	}
	outside := filepath.Join(t.TempDir(), "f.txt")
	refused("is binary", filepath.Join(r.dir, "b.bin"))
	refused("no commits of a file", filepath.Join(r.dir, "new.txt"))
	refused("is a folder", r.dir)
	refused("isn't in a git repository", outside)
	refused("isn't on disk")
	r.write("dir/a.txt", "a")
	r.write("dir/b.txt", "b")
	r.commit("folder")
	r.git("rm", "-qr", "dir")
	r.commit("no folder")
	refused("no commits of a file", filepath.Join(r.dir, "dir"))

	// A file outside a repository doesn't hide the other side's history.
	if target, err := TargetForFiles(context.Background(), outside, filepath.Join(r.dir, "was.dat")); err != nil || target.Path != "was.dat" {
		t.Errorf("target = %+v, %v", target, err)
	}
	// Only the version that was binary can't be shown.
	h := r.history("was.dat", false)
	if _, err := h.All[h.Rows[1].Key].RightFile.Text(); !errors.Is(err, file.ErrBinary) {
		t.Errorf("binary version: err = %v", err)
	}
}

// The newest commit listed can be from a merged branch, so it doesn't say whether
// HEAD has the file.
func TestUncommittedRowAfterAMergeKeptTheFile(t *testing.T) {
	r := newRepo(t)
	r.write("f.txt", "base\n")
	r.commit("base")
	r.git("checkout", "-qb", "side")
	r.git("rm", "-q", "f.txt")
	r.commit("side deletes")
	r.git("checkout", "-q", "main")
	r.write("f.txt", "main\n")
	r.commit("main edits")
	exec.Command("git", "-C", r.dir, "merge", "-q", "side").Run() //nolint:errcheck // conflicts
	r.write("f.txt", "main\n")
	r.commit("merge keeps it")
	r.write("f.txt", "main\nmore\n")
	row := r.history("f.txt", false)
	if got := row.Rows[0]; got.Status != 'M' {
		t.Errorf("status = %c", got.Status)
	}
	expect(t, text(t, row.All[WorkingKey].LeftFile), "main\n")
}

func TestHistoryWhenTheDiskCantBeCompared(t *testing.T) {
	r := newRepo(t)
	r.write("a.dat", "text\n")
	r.write("foo/a.txt", "a\n")
	r.commit("one")
	r.git("rm", "-qr", "foo")
	r.write("foo", "now a file\n")
	r.write("a.dat", "a\x00b")

	h := r.history("a.dat", false)
	if _, err := h.All[WorkingKey].RightFile.Text(); !errors.Is(err, file.ErrBinary) {
		t.Errorf("binary working copy: err = %v", err)
	}
	expect(t, text(t, h.All[h.Rows[1].Key].RightFile), "text\n")

	// A folder that's now a file.
	h, err := LoadHistory(context.Background(), HistoryTarget{Root: r.dir, Path: "foo/a.txt"}, false)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, describe(t, h), "D Uncommitted changes: a\n > -\nA one: - > a\n")
}

// A path that was a folder once has only its own commits as a file.
func TestHistoryOfAFileThatReplacedAFolder(t *testing.T) {
	r := newRepo(t)
	r.write("foo/a.txt", "a\n")
	r.commit("folder")
	r.git("rm", "-qr", "foo")
	r.write("foo", "a file with other text\n")
	r.commit("file")
	expect(t, describe(t, r.history("foo", false)), "A file: - > a file with other text\n")
}

func TestHistoryOfAnUncommittedRename(t *testing.T) {
	r := newRepo(t)
	r.write("a.txt", body)
	r.commit("one")
	r.git("mv", "a.txt", "n.txt")
	h := r.history("n.txt", false)
	expect(t, describe(t, h), "R Uncommitted changes: "+body+" > "+body+"\nA one: - > "+body)
	if left, _, oldPath, newPath, _ := h.Refs(WorkingKey); left != "HEAD" || oldPath != "a.txt" || newPath != "n.txt" {
		t.Errorf("refs = %s %s %s", left, oldPath, newPath)
	}
	target := TargetForRefs(context.Background(), r.dir, "HEAD", "", "n.txt")
	if _, err := LoadHistory(context.Background(), target, true); err != nil {
		t.Errorf("from git mode: %v", err)
	}
}

func TestHistoryOfACopy(t *testing.T) {
	r := newRepo(t)
	r.write("x.txt", body)
	r.commit("one")
	r.write("y.txt", body)
	r.commit("copy")
	if row := r.history("y.txt", false).Rows[0]; row.Status != 'C' || row.OldPath != "x.txt" {
		t.Errorf("row = %c from %q", row.Status, row.OldPath)
	}
}

func TestHistoryConvertsLineEndings(t *testing.T) {
	r := newRepo(t)
	r.git("config", "core.autocrlf", "true")
	r.write("f.txt", "a\r\nb\r\n")
	r.commit("one")
	h := r.history("f.txt", true)
	expect(t, describe(t, h), "A one: a\r\nb\r\n > a\r\nb\r\n")
	// An editor that writes LF.
	r.write("f.txt", "a\nb\nc\n")
	expect(t, describe(t, r.history("f.txt", false)), "M Uncommitted changes: a\nb\n > a\nb\nc\n\nA one: - > a\nb\n")
}

func TestHistoryCanBeCancelled(t *testing.T) {
	r := newRepo(t)
	r.write("f.txt", "a")
	r.commit("one")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := LoadHistory(ctx, HistoryTarget{Root: r.dir, Path: "f.txt"}, false); !errors.Is(err, context.Canceled) {
		t.Errorf("LoadHistory: %v", err)
	}
	if _, err := TargetForFiles(ctx, filepath.Join(r.dir, "f.txt")); !errors.Is(err, context.Canceled) {
		t.Errorf("TargetForFiles: %v", err)
	}
}
