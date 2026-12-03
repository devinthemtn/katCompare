package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"katcompare/internal/gitload"
)

// gitIn runs git in dir, isolated from the user's config. Failures are ignored
// unless must is set, since merges here are meant to conflict.
func gitIn(t *testing.T, dir string, must bool, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_EDITOR=true",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if must && err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// mergeRepo merges two branches holding the given files over base, and changes
// into the repository. A nil-valued file ("\x00del") is deleted on that branch.
const deleted = "\x00del"

func mergeRepo(t *testing.T, base, ours, theirs map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	apply := func(files map[string]string) {
		for name, content := range files {
			if content == deleted {
				os.Remove(filepath.Join(dir, name)) //nolint:errcheck
				continue
			}
			writeTree(t, dir, map[string]string{name: content})
		}
		gitIn(t, dir, true, "add", "-A")
	}
	gitIn(t, dir, true, "init", "-q", "-b", "main")
	writeTree(t, dir, map[string]string{"keep.md": "k\n"})
	apply(base)
	gitIn(t, dir, true, "commit", "-qm", "base")
	gitIn(t, dir, true, "checkout", "-qb", "other")
	apply(theirs)
	gitIn(t, dir, true, "commit", "-qm", "theirs")
	gitIn(t, dir, true, "checkout", "-q", "main")
	apply(ours)
	gitIn(t, dir, true, "commit", "-qm", "ours")
	gitIn(t, dir, false, "merge", "-q", "other")
	t.Chdir(dir)
	return dir
}

func loadGit(t *testing.T) *Model {
	t.Helper()
	m := New()
	m.windowWidth, m.windowHeight = 120, 40
	if err := m.LoadGitComparison("HEAD", ""); err != nil {
		t.Fatal(err)
	}
	m.ShowFileList()
	return m
}

func openConflict(t *testing.T, m *Model, name string) {
	t.Helper()
	m.selectedFile = name
	m.loadDiff()
	m.viewMode = ViewModeDiff
	press(t, m, "m")
	if m.viewMode != ViewModeConflict {
		t.Fatalf("no conflict view for %s: view=%v err=%q", name, m.viewMode, m.errorMsg)
	}
}

func TestEveryConflictedFileIsListed(t *testing.T) {
	mergeRepo(t,
		map[string]string{"with space.txt": "b\n", "café.txt": "b\n", "they-deleted.txt": "b\n", "we-deleted.txt": "b\n", "pic.bin": "\x00b"},
		map[string]string{"with space.txt": "o\n", "café.txt": "o\n", "they-deleted.txt": "o\n", "we-deleted.txt": deleted, "pic.bin": "\x00o", "both-added.txt": "o\n"},
		map[string]string{"with space.txt": "t\n", "café.txt": "t\n", "they-deleted.txt": deleted, "we-deleted.txt": "t\n", "pic.bin": "\x00t", "both-added.txt": "t\n"})
	m := loadGit(t)
	for _, name := range []string{"with space.txt", "café.txt", "they-deleted.txt", "we-deleted.txt", "pic.bin", "both-added.txt"} {
		if m.allFiles[name] == nil || !m.conflicts[name] {
			t.Errorf("%s isn't listed as conflicted", name)
		}
	}
}

func TestOutsideEditIsNotOverwritten(t *testing.T) {
	dir := conflictRepo(t)
	t.Chdir(dir)
	m := loadGit(t)
	openConflict(t, m, "f.txt")
	press(t, m, "o", "o")
	path := filepath.Join(dir, "f.txt")
	edited := "EDITED\n" + readFile(t, path)
	writeTree(t, dir, map[string]string{"f.txt": edited})
	press(t, m, "s")
	if got := readFile(t, path); got != edited {
		t.Errorf("the save replaced an outside edit: %q", got)
	}
}

func TestLeftoverMarkersAreNotStaged(t *testing.T) {
	dir := conflictRepo(t)
	t.Chdir(dir)
	// No closing marker, so there's no complete block to resolve.
	writeTree(t, dir, map[string]string{"f.txt": "a\n<<<<<<< HEAD\nx\n=======\ny\n"})
	m := loadGit(t)
	openConflict(t, m, "f.txt")
	press(t, m, "A")
	if out := gitIn(t, dir, true, "ls-files", "-u"); out == "" {
		t.Error("a file with markers in it was staged")
	}
}

func TestBackupOfConflictedVersionIsKept(t *testing.T) {
	dir := conflictRepo(t)
	t.Chdir(dir)
	before := readFile(t, filepath.Join(dir, "f.txt"))
	m := loadGit(t)
	openConflict(t, m, "f.txt")
	press(t, m, "O", "s", "A")
	if got := readFile(t, filepath.Join(dir, "f.txt.orig")); got != before {
		t.Errorf("backup = %q, want the conflicted version", got)
	}
}

func TestChoicesSurviveLeavingTheView(t *testing.T) {
	t.Chdir(conflictRepo(t))
	m := loadGit(t)
	openConflict(t, m, "f.txt")
	press(t, m, "o", "esc", "m")
	if !strings.Contains(m.View(), "1/2 resolved") {
		t.Errorf("choice lost after Esc and m:\n%s", m.View())
	}
}

func TestWholeFileConflicts(t *testing.T) {
	dir := mergeRepo(t,
		map[string]string{"they-deleted.txt": "b\n", "we-deleted.txt": "b\n", "pic.bin": "\x00b"},
		map[string]string{"they-deleted.txt": "o\n", "we-deleted.txt": deleted, "pic.bin": "\x00o"},
		map[string]string{"they-deleted.txt": deleted, "we-deleted.txt": "t\n", "pic.bin": "\x00t"})
	m := loadGit(t)

	openConflict(t, m, "pic.bin")
	press(t, m, "A")
	if m.errorMsg == "" || len(m.conflicts) != 3 {
		t.Fatalf("A with nothing chosen: err=%q conflicts=%v", m.errorMsg, m.conflicts)
	}
	press(t, m, "t", "A") // theirs, then on to the next file
	if got := readFile(t, filepath.Join(dir, "pic.bin")); got != "\x00t" {
		t.Errorf("pic.bin = %q", got)
	}
	if m.viewMode != ViewModeConflict || m.selectedFile != "they-deleted.txt" {
		t.Fatalf("next file: view=%v file=%q err=%q", m.viewMode, m.selectedFile, m.errorMsg)
	}
	press(t, m, "t", "A")
	if _, err := os.Stat(filepath.Join(dir, "they-deleted.txt")); !os.IsNotExist(err) {
		t.Errorf("the deletion wasn't taken: %v", err)
	}
	if m.selectedFile != "we-deleted.txt" {
		t.Fatalf("next file = %q", m.selectedFile)
	}
	press(t, m, "t", "A")
	if got := readFile(t, filepath.Join(dir, "we-deleted.txt")); got != "t\n" {
		t.Errorf("we-deleted.txt = %q", got)
	}
	if out := gitIn(t, dir, true, "ls-files", "-u"); out != "" {
		t.Errorf("still unmerged: %s", out)
	}
	if !strings.Contains(m.statusMsg, "git merge --continue") {
		t.Errorf("status = %q, want how to finish", m.statusMsg)
	}
}

func TestFinishingWhenNothingDiffers(t *testing.T) {
	mergeRepo(t, map[string]string{"gone.txt": "b\n"}, map[string]string{"gone.txt": deleted}, map[string]string{"gone.txt": "t\n"})
	m := loadGit(t)
	openConflict(t, m, "gone.txt")
	press(t, m, "o", "A") // our deletion: nothing differs from HEAD any more
	if m.errorMsg != "" || !strings.Contains(m.statusMsg, "git merge --continue") || len(m.conflicts) != 0 {
		t.Errorf("err=%q status=%q conflicts=%v", m.errorMsg, m.statusMsg, m.conflicts)
	}
	m.View()
}

func TestMovesToTheNextConflictedFile(t *testing.T) {
	mergeRepo(t,
		map[string]string{"a.txt": "b\n", "m.txt": "b\n", "z.txt": "b\n", "0clean.txt": "b\n"},
		map[string]string{"a.txt": "o\n", "m.txt": "o\n", "z.txt": "o\n"},
		map[string]string{"a.txt": "t\n", "m.txt": "t\n", "z.txt": "t\n", "0clean.txt": "t\n"})
	m := loadGit(t)
	if files := m.getSortedFiles(); files[0] != "a.txt" || files[len(files)-1] != "0clean.txt" {
		t.Errorf("order = %v, want conflicts first", files)
	}
	m.selectedFile = "m.txt"
	press(t, m, "enter")
	if m.viewMode != ViewModeConflict {
		t.Fatalf("Enter on a conflicted file: view = %v", m.viewMode)
	}
	press(t, m, "o", "n", "o", "p") // choices are kept while moving between files
	if m.selectedFile != "m.txt" || !strings.Contains(m.View(), "1/1 resolved") {
		t.Errorf("file=%q:\n%s", m.selectedFile, m.View())
	}
	press(t, m, "A")
	if m.selectedFile != "z.txt" || !strings.Contains(m.statusMsg, "2 conflicted files left") {
		t.Errorf("file=%q status=%q", m.selectedFile, m.statusMsg)
	}
	if !strings.Contains(m.View(), "1/1 resolved") {
		t.Error("z.txt's choice was lost by the save")
	}
}

func TestQuitWarnsAboutChoices(t *testing.T) {
	t.Chdir(conflictRepo(t))
	m := loadGit(t)
	openConflict(t, m, "f.txt")
	press(t, m, "o")
	if _, cmd := m.Update(keyMsg("q")); cmd != nil {
		t.Fatal("q quit with unsaved choices")
	}
	press(t, m, "j")
	if _, cmd := m.Update(keyMsg("q")); cmd != nil {
		t.Fatal("another key in between should start the warning again")
	}
	if _, cmd := m.Update(keyMsg("q")); cmd == nil {
		t.Fatal("a second q should quit")
	}
}

func TestRebaseSaysWhichSideIsWhich(t *testing.T) {
	dir := conflictRepo(t)
	t.Chdir(dir)
	gitIn(t, dir, true, "merge", "--abort")
	gitIn(t, dir, false, "rebase", "other")
	m := loadGit(t)
	openConflict(t, m, "f.txt")
	if view := m.View(); !strings.Contains(view, "branch being rebased onto") {
		t.Errorf("no explanation of ours:\n%s", view)
	}
	press(t, m, "T", "A")
	if !strings.Contains(m.statusMsg, "git rebase --continue") {
		t.Errorf("status = %q", m.statusMsg)
	}
}

func TestLongConflictScrolls(t *testing.T) {
	mergeRepo(t, map[string]string{"a.txt": "b\n"},
		map[string]string{"a.txt": strings.Repeat("ours line\n", 80)},
		map[string]string{"a.txt": strings.Repeat("theirs line\n", 79) + "theirs LAST\n"})
	m := loadGit(t)
	for _, width := range []int{70, 160} { // stacked, then side by side
		m.windowWidth = width
		openConflict(t, m, "a.txt")
		for i := 0; i < 20; i++ {
			press(t, m, "pgdown")
		}
		if !strings.Contains(m.View(), "theirs LAST") {
			t.Errorf("width %d: can't reach the end:\n%s", width, m.View())
		}
	}
	press(t, m, "v")
	if !strings.Contains(m.View(), "ommon ancestor") {
		t.Errorf("no ancestor:\n%s", m.View())
	}
}

func TestEditOneConflict(t *testing.T) {
	dir := conflictRepo(t)
	t.Chdir(dir)
	m := loadGit(t)
	openConflict(t, m, "f.txt")
	press(t, m, "o") // keep this choice through the edit of the next one
	edit := func(text string) {
		t.Helper()
		m.Update(keyMsg("e"))
		if m.editing == nil {
			t.Fatalf("no edit started: %q", m.errorMsg)
		}
		temp := m.editing.temp
		if err := os.WriteFile(temp, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		m.Update(externalDoneMsg{kind: "conflict"})
		if _, err := os.Stat(temp); !os.IsNotExist(err) {
			t.Error("temporary file left behind")
		}
	}
	edit("<<<<<<< still\n")
	if m.errorMsg == "" {
		t.Error("a result with markers was taken")
	}
	edit("by hand\n")
	press(t, m, "A")
	if got := readFile(t, filepath.Join(dir, "f.txt")); got != "a\nmain1\nb\nc\nd\ne\nby hand\nf\n" {
		t.Errorf("f.txt = %q (err %q)", got, m.errorMsg)
	}
}

func TestLeftoverMarkersCanBeOverridden(t *testing.T) {
	dir := conflictRepo(t)
	t.Chdir(dir)
	writeTree(t, dir, map[string]string{"f.txt": "a\n<<<<<<< HEAD\nx\n"})
	m := loadGit(t)
	openConflict(t, m, "f.txt")
	press(t, m, "A", "A")
	if out := gitIn(t, dir, true, "ls-files", "-u"); out != "" {
		t.Errorf("a second A should resolve it: %q %s", m.errorMsg, out)
	}
}

func TestMergetool(t *testing.T) {
	dir := conflictRepo(t)
	t.Chdir(dir)
	versions := t.TempDir()
	writeTree(t, versions, map[string]string{
		"base": gitIn(t, dir, true, "show", ":1:f.txt"), "local": gitIn(t, dir, true, "show", ":2:f.txt"), "remote": gitIn(t, dir, true, "show", ":3:f.txt")})
	open := func(base string) *Model {
		t.Helper()
		tool, err := gitload.NewMergetool([]string{base, filepath.Join(versions, "local"), filepath.Join(versions, "remote"), "f.txt"})
		if err != nil {
			t.Fatal(err)
		}
		m := New()
		m.windowWidth, m.windowHeight = 120, 40
		if err := m.OpenMergetool(tool); err != nil {
			t.Fatal(err)
		}
		if m.viewMode != ViewModeConflict || len(m.conflictChoices) != 2 {
			t.Fatalf("view=%v choices=%d err=%q", m.viewMode, len(m.conflictChoices), m.errorMsg)
		}
		return m
	}

	m := open("") // no common ancestor
	press(t, m, "v", "R")
	if m.errorMsg == "" || m.ExitCode() != 1 {
		t.Errorf("R as a merge tool: err=%q code=%d", m.errorMsg, m.ExitCode())
	}

	m = open(filepath.Join(versions, "base"))
	if b := m.conflictFile.Blocks[0].Base; len(b) != 1 || b[0] != "base1" {
		t.Errorf("ancestor = %q", b)
	}
	press(t, m, "o", "s")
	if m.ExitCode() != 1 {
		t.Error("a partial save should exit 1")
	}
	press(t, m, "t")
	_, cmd := m.Update(keyMsg("A"))
	if cmd == nil || m.ExitCode() != 0 {
		t.Fatalf("A should finish: err=%q code=%d", m.errorMsg, m.ExitCode())
	}
	if got := readFile(t, "f.txt"); got != "a\nmain1\nb\nc\nd\ne\nother2\nf\n" {
		t.Errorf("f.txt = %q", got)
	}
	if out := gitIn(t, dir, true, "ls-files", "-u"); out == "" {
		t.Error("staging is git's job as a merge tool")
	}
}
