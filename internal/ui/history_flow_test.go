package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// historyRepo makes a repository where f.txt has three commits and an edit, and
// g.txt has an edit too, and changes into it for the test.
func historyRepo(t *testing.T) string {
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
	run("init", "-q", "-b", "main")
	for _, v := range []string{"first", "second", "third"} {
		writeTree(t, dir, map[string]string{"f.txt": "top\n" + v + "\nend\n", "g.txt": "g\n"})
		run("add", ".")
		run("commit", "-qm", v+" commit")
	}
	writeTree(t, dir, map[string]string{"f.txt": "top\nedited\nend\n", "g.txt": "g edited\n"})
	orig, _ := os.Getwd()
	t.Cleanup(func() { os.Chdir(orig) }) //nolint:errcheck
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

func gitModel(t *testing.T) *Model {
	t.Helper()
	m := New()
	m.windowWidth, m.windowHeight = 120, 40
	if err := m.LoadGitComparison("HEAD", ""); err != nil {
		t.Fatal(err)
	}
	m.ShowFileList()
	return m
}

// sides is the text on screen, as "left|right".
func sides(m *Model) string {
	m.ensureDiffLoaded()
	return m.openDiff.left + "|" + m.openDiff.right
}

func TestHistoryFromGitModeAndBack(t *testing.T) {
	historyRepo(t)
	m := gitModel(t)
	press(t, m, "j") // g.txt
	press(t, m, "k", "enter", "H")
	if m.history == nil || len(m.getSortedFiles()) != 4 || m.viewMode != ViewModeFileSelect {
		t.Fatalf("history not showing: %q", m.errorMsg)
	}
	view := m.View()
	for _, want := range []string{"History: f.txt", "4 versions · vs previous", "Versions 1/4", "Uncommitted changes", "third commit"} {
		if !strings.Contains(view, want) {
			t.Errorf("no %q in:\n%s", want, view)
		}
	}
	press(t, m, "enter", "n", "n")
	if got := sides(m); got != "top\nfirst\nend\n|top\nsecond\nend\n" {
		t.Errorf("second commit: %q", got)
	}
	selected := m.selectedFile
	press(t, m, "v")
	if got := sides(m); m.selectedFile != selected || got != "top\nsecond\nend\n|top\nedited\nend\n" {
		t.Errorf("against the working copy: %q", got)
	}
	press(t, m, "r")
	if got := sides(m); m.selectedFile != selected || !m.history.AgainstWorking || got != "top\nsecond\nend\n|top\nedited\nend\n" {
		t.Errorf("after a reload: %q", got)
	}
	press(t, m, "H")
	if m.errorMsg == "" {
		t.Error("H in a history should say it's already one")
	}

	press(t, m, "esc", "esc") // to the list, then back
	if m.history != nil || m.back != nil || m.viewMode != ViewModeDiff || m.selectedFile != "f.txt" || m.rightRef != "" {
		t.Fatalf("not back where it was: view=%v selected=%q", m.viewMode, m.selectedFile)
	}
	if got := sides(m); got != "top\nthird\nend\n|top\nedited\nend\n" {
		t.Errorf("after going back: %q", got)
	}
}

func TestHistoryFilterThenBack(t *testing.T) {
	historyRepo(t)
	m := gitModel(t)
	press(t, m, "H", "/", "second", "enter")
	if files := m.getSortedFiles(); len(files) != 1 || !strings.Contains(m.displayNameForFile(m.selectedFile), "second") {
		t.Fatalf("filter left %v", files)
	}
	press(t, m, "esc")
	if m.history == nil || len(m.getSortedFiles()) != 4 {
		t.Fatal("the first Esc should only clear the filter")
	}
	press(t, m, "esc")
	if m.history != nil {
		t.Fatal("the second Esc should go back")
	}
}

func TestHistoryIsReadOnly(t *testing.T) {
	historyRepo(t)
	m := gitModel(t)
	press(t, m, "H")
	for _, k := range []string{"m", "c", "x"} {
		press(t, m, k)
		if !strings.Contains(m.errorMsg, "press Esc in the list") || m.viewMode != ViewModeFileSelect {
			t.Errorf("%s: err=%q view=%v", k, m.errorMsg, m.viewMode)
		}
	}
	m.focusDiff()
	if m.editablePath("left") != "" || m.editablePath("right") == "" {
		t.Error("only the working copy should be editable")
	}
	press(t, m, "n")
	if m.editablePath("left") != "" || m.editablePath("right") != "" {
		t.Error("a commit's sides shouldn't be editable")
	}
}

func TestHistoryFromFolders(t *testing.T) {
	dir := historyRepo(t)
	other := t.TempDir()
	writeTree(t, other, map[string]string{"f.txt": "elsewhere\n", "h.txt": "h\n"})
	m := New()
	m.windowWidth, m.windowHeight = 120, 40
	m.SetLeftPath(dir)
	m.SetRightPath(other) // not in a repository, so the left side's history shows
	m.OpenDiffIfFiles()
	m.selectedFile = "h.txt"
	press(t, m, "H")
	if m.history != nil || !strings.Contains(m.errorMsg, "git repository") || m.selectedFile != "h.txt" {
		t.Fatalf("a file in no repository: err=%q", m.errorMsg)
	}
	m.selectedFile = "f.txt"
	press(t, m, "H")
	if m.history == nil {
		t.Fatal(m.errorMsg)
	}
	press(t, m, "esc")
	if m.gitMode || m.selectedFile != "f.txt" || len(m.allFiles) != 3 {
		t.Errorf("not back in the folders: git=%v %d files", m.gitMode, len(m.allFiles))
	}
}

func TestHistoryLoadsInTheBackgroundAndDropsLateResults(t *testing.T) {
	historyRepo(t)
	m := gitModel(t)
	press(t, m, "H")
	cmd := m.moveSelection(1)
	if cmd == nil || m.diffFile == m.selectedFile {
		t.Fatal("moving through versions should load in the background")
	}
	_, load := m.Update(cmd())
	if load == nil {
		t.Fatal("no background load")
	}
	late := load()
	press(t, m, "esc")
	m.Update(late)
	for key := range m.diffCache {
		if _, ok := m.allFiles[key]; !ok {
			t.Errorf("a late result was kept: %s", key)
		}
	}
	if !strings.Contains(m.View(), "edited") {
		t.Error("the file's diff should be showing")
	}
}

func TestEditingInHistoryReloadsOnTheWayBack(t *testing.T) {
	dir := historyRepo(t)
	m := gitModel(t)
	press(t, m, "H")
	writeTree(t, dir, map[string]string{"f.txt": "from the editor\n"})
	_, cmd := m.Update(externalDoneMsg{kind: "edit"})
	settle(m, cmd)
	if got := sides(m); !strings.HasSuffix(got, "|from the editor\n") {
		t.Errorf("in the history: %q", got)
	}
	press(t, m, "esc")
	if got := sides(m); m.history != nil || !strings.HasSuffix(got, "|from the editor\n") {
		t.Errorf("after going back: %q", got)
	}
}

func TestHistoryFromTheCommandLine(t *testing.T) {
	dir := historyRepo(t)
	if err := os.Chdir(os.TempDir()); err != nil {
		t.Fatal(err)
	}
	m := New()
	m.windowWidth, m.windowHeight = 120, 40
	if err := m.OpenHistory(filepath.Join(dir, "f.txt")); err != nil {
		t.Fatal(err)
	}
	press(t, m, "esc")
	if m.history == nil {
		t.Error("there's nothing to go back to")
	}
	press(t, m, "m")
	if m.errorMsg == "" || strings.Contains(m.errorMsg, "Esc") {
		t.Errorf("err = %q, which shouldn't suggest going back", m.errorMsg)
	}
	if err := New().OpenHistory(filepath.Join(dir, "none.txt")); err == nil {
		t.Error("a file with no history should be refused")
	}
}

func TestAnotherComparisonLeavesHistory(t *testing.T) {
	historyRepo(t)
	m := gitModel(t)
	press(t, m, "H")
	if err := m.LoadGitComparison("HEAD~1", "HEAD"); err != nil {
		t.Fatal(err)
	}
	if m.history != nil || m.back != nil || m.allFiles["f.txt"] == nil {
		t.Error("still in the history")
	}
}

func TestHistoryFitsTheTerminal(t *testing.T) {
	historyRepo(t)
	for _, size := range [][2]int{{60, 20}, {80, 24}, {100, 30}, {200, 50}} {
		m := gitModel(t)
		m.windowWidth, m.windowHeight = size[0], size[1]
		for _, k := range []string{"H", "j", "enter", "s", "v", "esc", "/"} {
			press(t, m, k)
			lines := strings.Split(m.View(), "\n")
			if len(lines) > size[1] {
				t.Errorf("%v after %s: %d lines", size, k, len(lines))
			}
			for _, line := range lines {
				if got := lipgloss.Width(line); got > size[0] {
					t.Errorf("%v after %s: line %d wide: %q", size, k, got, line)
				}
			}
		}
	}
}

func TestHistoryLoadCanBeCancelled(t *testing.T) {
	historyRepo(t)
	m := gitModel(t)
	selected := m.selectedFile
	_, load := m.Update(keyMsg("H"))
	if m.history != nil || !strings.Contains(m.View(), "Loading history") {
		t.Fatal("the history should load in the background")
	}
	press(t, m, "j")
	if m.selectedFile != selected {
		t.Error("keys should wait for the history")
	}
	press(t, m, "esc")
	m.Update(load())
	if m.history != nil || m.historyLoad != nil || m.errorMsg != "" {
		t.Errorf("not cancelled: err=%q", m.errorMsg)
	}
	press(t, m, "j")
	if m.selectedFile == selected {
		t.Error("keys should work again")
	}
	m.Update(keyMsg("H"))
	if _, cmd := m.Update(keyMsg("ctrl+c")); cmd == nil {
		t.Error("ctrl+c should quit while loading")
	}
}

func TestMergeStatusStaysOutOfHistory(t *testing.T) {
	historyRepo(t)
	m := gitModel(t)
	m.selectedFile = "f.txt"
	press(t, m, "enter", "m", "t", "a", "s")
	press(t, m, "esc")
	if m.statuses["f.txt"] == nil {
		press(t, m, "m", "a", "s", "esc") // the target was already on the right
	}
	if m.statuses["f.txt"] == nil {
		t.Fatalf("no merge saved: %q", m.errorMsg)
	}
	press(t, m, "H", "v")
	m.Update(tea.FocusMsg{})
	if m.history == nil || len(m.statuses) != 0 {
		t.Errorf("%d versions have a merge status (err %q)", len(m.statuses), m.errorMsg)
	}
	press(t, m, "esc", "esc")
	if m.history == nil && m.statuses["f.txt"] == nil {
		t.Error("the status should be back")
	}
}
