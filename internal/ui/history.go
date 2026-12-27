package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"katcompare/internal/external"
	"katcompare/internal/file"
	"katcompare/internal/gitload"
	"katcompare/internal/merge"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// The history of one file is shown as a comparison whose "files" are versions,
// so the list, the diff and their keys work as they do for any other.

// historyLoad is a history being read in the background, as git may have to walk
// every commit there is. Until it's done, keys only cancel it or quit.
type historyLoad struct {
	cancel context.CancelFunc
	reload bool
	done   string // the message to show when a reload finishes
}

// historyReadyMsg delivers a loaded history.
type historyReadyMsg struct {
	load *historyLoad
	h    *gitload.History
	err  error
}

// refuseInHistory reports, and says, that something isn't available in a file's
// history.
func (m *Model) refuseInHistory() bool {
	if m.history == nil {
		return false
	}
	m.errorMsg = "Not available in a file's history"
	if m.back != nil {
		m.errorMsg += ": press Esc in the list to go back"
	}
	return true
}

// loadHistory runs load in the background.
func (m *Model) loadHistory(load *historyLoad, read func(context.Context) (*gitload.History, error)) tea.Cmd {
	ctx, cancel := context.WithCancel(context.Background())
	load.cancel = cancel
	m.historyLoad = load
	m.statusMsg, m.statusWarn = "Loading history… Esc cancels", false
	return func() tea.Msg {
		defer cancel()
		h, err := read(ctx)
		return historyReadyMsg{load, h, err}
	}
}

// handleLoadingKeys handles keys while a history loads.
func (m *Model) handleLoadingKeys(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "ctrl+c", "q":
		return m.quit(msg.String())
	case "esc":
		m.historyLoad.cancel()
		m.historyLoad = nil
		m.clearMessages()
		m.statusMsg = "Cancelled"
	}
	return nil
}

func (m *Model) handleHistoryReady(msg historyReadyMsg) {
	if msg.load != m.historyLoad {
		return // cancelled
	}
	m.historyLoad = nil
	m.statusMsg, m.statusWarn = "", false
	if msg.err != nil {
		m.errorMsg = msg.err.Error()
		return
	}
	if msg.load.reload {
		m.history = msg.h
		m.reloadComparison()
		if m.errorMsg == "" {
			m.statusMsg = msg.load.done
		}
		return
	}
	before := *m
	m.applyConfig()
	m.showHistory(msg.h)
	m.back = &before
	m.ShowFileList()
}

// reloadHistory reads the versions again, then says done.
func (m *Model) reloadHistory(done string) tea.Cmd {
	target, working := m.history.Target, m.history.AgainstWorking
	return m.loadHistory(&historyLoad{reload: true, done: done}, func(ctx context.Context) (*gitload.History, error) {
		return gitload.LoadHistory(ctx, target, working)
	})
}

// OpenHistory shows the history of the file at path, with nothing to go back to.
func (m *Model) OpenHistory(path string) error {
	ctx := context.Background()
	target, err := gitload.TargetForFiles(ctx, path)
	if err != nil {
		return err
	}
	h, err := gitload.LoadHistory(ctx, target, false)
	if err != nil {
		return err
	}
	m.applyConfig()
	m.showHistory(h)
	m.ShowFileList()
	return nil
}

// openSelectedHistory shows the history of the selected file. On failure
// everything stays as it is.
func (m *Model) openSelectedHistory() tea.Cmd {
	if m.refuseInMergetool() || m.selectedFile == "" {
		return nil
	}
	if m.history != nil {
		m.errorMsg = "This is already a file's history"
		return nil
	}
	gitMode, root, leftRef, rightRef, selected := m.gitMode, m.gitRoot, m.leftRef, m.rightRef, m.selectedFile
	var paths []string
	for _, side := range []string{"right", "left"} {
		if path := m.editablePath(side); path != "" {
			paths = append(paths, path)
		}
	}
	return m.loadHistory(&historyLoad{}, func(ctx context.Context) (*gitload.History, error) {
		if gitMode {
			return gitload.LoadHistory(ctx, gitload.TargetForRefs(ctx, root, leftRef, rightRef, selected), false)
		}
		target, err := gitload.TargetForFiles(ctx, paths...)
		if err != nil {
			return nil, err
		}
		return gitload.LoadHistory(ctx, target, false)
	})
}

// closeHistory goes back to the comparison the history was opened from.
func (m *Model) closeHistory() {
	if m.history == nil || m.back == nil {
		return
	}
	now := *m
	*m = *now.back
	m.windowWidth, m.windowHeight = now.windowWidth, now.windowHeight
	m.diffViewMode = now.diffViewMode
	// Past any the history used, so its late background results are dropped.
	m.diffGen, m.previewSeq = now.diffGen+1, now.previewSeq+1
	m.clearMessages()
	if now.historyEdited {
		m.reloadComparison()
		return
	}
	m.refreshStatuses()
	m.ensureDiffLoaded()
	if m.diffViewMode != now.back.diffViewMode {
		m.moveToFirstChange() // the kept position was a row of the other view
	}
}

// toggleHistoryBase switches between each version's own change and its
// differences from the working copy.
func (m *Model) toggleHistoryBase() {
	if m.history == nil {
		return
	}
	h := m.history.Against(!m.history.AgainstWorking)
	selected := m.selectedFile
	m.showHistory(h)
	m.selectedFile = selected
	m.syncSelectionToFilter()
	if m.selectedFile != "" {
		m.loadDiff()
	}
	if h.AgainstWorking {
		m.statusMsg = "Comparing each version with the working copy"
	} else {
		m.statusMsg = "Showing what each version changed"
	}
}

// showHistory replaces the comparison with a file's versions.
func (m *Model) showHistory(h *gitload.History) {
	m.history = h
	m.gitMode = true
	m.gitRoot = h.Target.Root
	// Only the working copy is a file to open, and it's always on the right.
	m.leftRef, m.rightRef = "HEAD", ""
	m.leftPath, m.rightPath = "git:"+h.Target.Path, h.Target.Path
	m.inputLeft, m.inputRight = m.leftPath, m.rightPath
	m.leftFile = &file.FileInfo{Path: m.leftPath, Name: h.Target.Path, IsDir: true}
	m.rightFile = m.leftFile
	m.allFiles = h.All
	m.conflicts, m.conflictInfo = nil, nil
	// Finding identical versions would mean reading every one.
	m.identical, m.differCount, m.hiddenIdentical = nil, 0, 0
	m.statuses = make(map[string]*merge.Record)
	m.selectedFile = ""
	m.currentDiff, m.openDiff, m.diffErr, m.diffFile = nil, nil, nil, ""
	m.diffCache, m.diffOrder = nil, nil
	m.diffGen++
	m.fileListScroll = 0
	m.syncSelectionToFilter()
}

// leaveHistory forgets the history when another comparison replaces it.
func (m *Model) leaveHistory() {
	m.history, m.back, m.historyEdited = nil, nil, false
}

// historyKeys lists the versions that match the filter, newest first.
func (m *Model) historyKeys(query string) []string {
	keys := make([]string, 0, len(m.history.Rows))
	for _, r := range m.history.Rows {
		if query == "" || r.Matches(query) {
			keys = append(keys, r.Key)
		}
	}
	return keys
}

// historyDiffRequest is the selected version for the external diff tool.
func (m *Model) historyDiffRequest() (external.DiffRequest, error) {
	left, right, oldPath, newPath, err := m.history.Refs(m.selectedFile)
	return external.DiffRequest{GitRoot: m.gitRoot, LeftRef: left, RightRef: right, OldRelPath: oldPath, RelPath: newPath}, err
}

// historySummary is the right of the header line.
func (m *Model) historySummary() string {
	count := plural(len(m.history.Rows), "version")
	if m.history.More {
		count = fmt.Sprintf("latest %d versions", gitload.MaxVersions)
	}
	if m.history.AgainstWorking {
		return count + " · vs working copy"
	}
	return count + " · vs previous"
}

// versionStyle marks what a version did to the file, by letter and color.
func versionStyle(status byte) lipgloss.Style {
	switch status {
	case 'A':
		return leftOnlyStyle
	case 'D':
		return differentStyle
	case 'R', 'C':
		return rightOnlyStyle
	}
	return equalLineStyle
}

// renderVersionRow draws "▶ M 2026-01-31 subject  hash author", dropping the
// author and then the hash as space runs out.
func (m *Model) renderVersionRow(keyName string, width int, selected bool) string {
	r, _ := m.history.Row(keyName)
	icon := string(rune(r.Status))
	right := ""
	if !r.Working() && width >= 44 {
		right = r.Short
		if width >= 56 {
			right += " " + truncate(sanitizeLine(r.Author), 16)
		}
		right = " " + right
	}
	name := r.Subject
	if r.Date != "" {
		name = r.Date + " " + name
	}
	nameWidth := max(1, width-6-lipgloss.Width(right))
	name = fitCell(truncate(sanitizeLine(strings.TrimSpace(name)), nameWidth), nameWidth)
	if selected {
		rowStyle := selectedDimStyle
		if m.viewMode == ViewModeFileSelect {
			rowStyle = selectedFileStyle
		}
		return rowStyle.Render(fitCell(" ▶ "+icon+" "+name+right+" ", width))
	}
	return "   " + versionStyle(r.Status).Render(icon) + " " + name + equalLineStyle.Render(right) + " "
}

// historyToggleLabel says what v would switch to.
func (m *Model) historyToggleLabel() string {
	if m.history.AgainstWorking {
		return "vs previous"
	}
	return "vs working copy"
}

// readErrorHint follows the reason a file couldn't be shown.
func readErrorHint(err error) string {
	if errors.Is(err, file.ErrBinary) {
		return " Other versions may still be text."
	}
	return " It may have changed since it was loaded. Press r to reload."
}
