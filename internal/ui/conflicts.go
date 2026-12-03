package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"katcompare/internal/conflict"
	"katcompare/internal/differ"
	"katcompare/internal/git"
	"katcompare/internal/gitload"
	"katcompare/internal/merge"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// The conflict view (ViewModeConflict) resolves git conflict markers in the
// selected working-tree file block by block: ours, theirs, both or a result
// written in the editor. Where there are no lines to choose between, because a
// side deleted the file or it's binary, the choice is for the whole file.

var (
	statusStyle         = lipgloss.NewStyle().Foreground(greenColor).Bold(true)
	conflictOursStyle   = lipgloss.NewStyle().Foreground(redColor)
	conflictTheirsStyle = lipgloss.NewStyle().Foreground(blueColor)
	conflictResultStyle = lipgloss.NewStyle().Foreground(greenColor)
	conflictLabelStyle  = lipgloss.NewStyle().Bold(true)
	conflictStateStyle  = lipgloss.NewStyle().Foreground(yellowColor).Bold(true)
)

var choiceNames = map[conflict.Choice]string{
	conflict.Ours:           "ours",
	conflict.Theirs:         "theirs",
	conflict.OursThenTheirs: "both (ours first)",
	conflict.TheirsThenOurs: "both (theirs first)",
	conflict.Custom:         "edited",
}

// conflictDraft is the choices made on a file and not saved yet. choices is the
// slice the view changes, so it's always up to date.
type conflictDraft struct {
	file    *conflict.File
	choices []conflict.Choice
	whole   string // whole-file conflicts: "ours", "theirs" or "" for none
}

// conflictEdit is a conflict being edited in a temporary file.
type conflictEdit struct {
	temp, before string
	block        *conflict.Block
	index        int
}

// sideBySideConflictWidth is the narrowest pane that shows the sides of a
// conflict next to each other.
const sideBySideConflictWidth = 80

// refuseInMergetool reports, and says, that something isn't available while
// running as git's merge tool.
func (m *Model) refuseInMergetool() bool {
	if m.mergetool != nil {
		m.errorMsg = "Not available while running as git's merge tool"
		return true
	}
	return false
}

// OpenMergetool shows a file for git mergetool.
func (m *Model) OpenMergetool(t *gitload.Mergetool) error {
	m.mergetool = t
	if err := m.LoadGitComparison("", ""); err != nil {
		return err
	}
	m.ensureDiffLoaded()
	m.openConflictView()
	return nil
}

// ExitCode is what the program should exit with: as a merge tool, 0 only if the
// file was saved with no conflicts left.
func (m *Model) ExitCode() int {
	if m.mergetool != nil && !m.merged {
		return 1
	}
	return 0
}

// quit leaves the program. With unsaved choices, the first q only warns.
func (m *Model) quit(pressed string) tea.Cmd {
	if pressed == "q" && !m.quitArmed && m.hasUnsavedChoices() {
		m.quitArmed = true
		m.statusMsg, m.statusWarn = "There are unsaved conflict choices. Press q again to quit without them", true
		return nil
	}
	return tea.Quit
}

func (m *Model) hasUnsavedChoices() bool {
	for _, d := range m.drafts {
		if d.whole != "" || conflict.Remaining(len(d.choices), d.choices) < len(d.choices) {
			return true
		}
	}
	return false
}

// conflictPath is the on-disk path of the selected conflicted file.
func (m *Model) conflictPath() string {
	return filepath.Join(m.gitRoot, m.selectedFile)
}

// draft returns the selected file's draft, starting one if needed.
func (m *Model) draft() *conflictDraft {
	if m.drafts == nil {
		m.drafts = make(map[string]*conflictDraft)
	}
	d := m.drafts[m.conflictPath()]
	if d == nil {
		d = &conflictDraft{}
		m.drafts[m.conflictPath()] = d
	}
	return d
}

// openConflictView parses the selected file's conflict markers and shows
// the conflict view.
func (m *Model) openConflictView() {
	if err := m.loadConflicts(); err != nil {
		m.errorMsg = err.Error()
		return
	}
	m.conflictIdx = 0
	for i, c := range m.conflictChoices {
		if c == conflict.Unresolved {
			m.conflictIdx = i
			break
		}
	}
	m.conflictScroll, m.conflictHScroll = 0, 0
	m.viewMode = ViewModeConflict
}

// loadConflicts (re)reads the selected file. Choices on conflicts that haven't
// changed are kept.
func (m *Model) loadConflicts() error {
	if m.conflictInfo[m.selectedFile].Whole {
		m.conflictFile, m.conflictText, m.conflictChoices, m.conflictIdx = nil, "", nil, 0
		return nil
	}
	var opened *gitload.Opened
	var err error
	if m.mergetool != nil {
		opened, err = m.mergetool.Open()
	} else {
		opened, err = gitload.OpenUnmerged(m.gitRoot, m.selectedFile)
	}
	if err != nil {
		return err
	}
	d := m.draft()
	d.choices = conflict.CarryOver(d.file, d.choices, opened.File)
	d.file = opened.File
	m.conflictFile, m.conflictText, m.conflictChoices = d.file, opened.Text, d.choices
	m.conflictIdx = min(m.conflictIdx, max(0, len(m.conflictChoices)-1))
	return nil
}

// saveConflicts writes the chosen resolutions to the file; with mark it also
// requires every conflict to be resolved and stages the file (git add).
func (m *Model) saveConflicts(mark bool) tea.Cmd {
	if m.conflictFile == nil {
		m.saveWholeFile(mark)
		return nil
	}
	remaining := conflict.Remaining(len(m.conflictFile.Blocks), m.conflictChoices)
	if mark && remaining > 0 {
		m.errorMsg = fmt.Sprintf("%d conflict(s) still unresolved", remaining)
		return nil
	}
	if !mark && remaining == len(m.conflictChoices) {
		m.errorMsg = "Nothing chosen yet — use o/t/b on a conflict first"
		return nil
	}
	path := m.conflictPath()
	content := m.conflictFile.Render(m.conflictChoices)
	if mark && !m.markArmed {
		if left := conflict.MarkerLines(content); len(left) > 0 {
			m.markArmed = true
			m.errorMsg = fmt.Sprintf("Line %d still looks like a conflict marker. E edits the file, or press A again to resolve it as it is", left[0])
			return nil
		}
	}
	m.markArmed = false
	report, err := m.tracker.SaveConflicts(path, m.conflictText, content)
	if errors.Is(err, merge.ErrChangedOnDisk) {
		m.reloadConflicts()
		if m.errorMsg == "" {
			m.errorMsg = "The file changed on disk, so nothing was saved. It's been reloaded: check the choices and save again"
		}
		return nil
	}
	if err != nil {
		m.errorMsg = "Failed to save: " + err.Error()
		return nil
	}
	issues := issueSuffix(report)
	if mark && m.mergetool != nil {
		m.merged = true
		return tea.Quit // git stages the file itself
	}
	if mark {
		if err := git.MarkResolved(m.gitRoot, m.selectedFile); err != nil {
			m.errorMsg = err.Error()
			return nil
		}
		m.afterResolved(fmt.Sprintf("Resolved %s and staged it (git add).%s", m.selectedFile, issues), issues != "")
		return nil
	}
	m.reloadComparison()
	if err := m.loadConflicts(); err != nil {
		m.errorMsg = err.Error()
		return nil
	}
	if remaining > 0 {
		m.statusMsg = fmt.Sprintf("Saved, %s left.%s", plural(remaining, "conflict"), issues)
	} else {
		m.statusMsg = "Saved, no conflicts left. Press A to mark it resolved." + issues
	}
	m.statusWarn = issues != ""
	return nil
}

// saveWholeFile resolves a whole-file conflict with the chosen side.
func (m *Model) saveWholeFile(mark bool) {
	side := m.draft().whole
	switch {
	case side == "":
		m.errorMsg = "Nothing chosen yet — use o or t first"
		return
	case !mark:
		m.errorMsg = "This choice is for the whole file: press A to resolve it"
		return
	}
	info := m.conflictInfo[m.selectedFile]
	if err := git.TakeSide(m.gitRoot, m.selectedFile, info.Kind, side); err != nil {
		m.errorMsg = err.Error()
		return
	}
	done := "Kept " + side + " for"
	if (side == "ours" && !info.Kind.HasOurs()) || (side == "theirs" && !info.Kind.HasTheirs()) {
		done = "Deleted"
	}
	m.afterResolved(fmt.Sprintf("%s %s and staged it.", done, m.selectedFile), false)
}

// afterResolved reloads once the selected file is staged and goes on to the next
// conflicted file. After the last, it says how to finish.
func (m *Model) afterResolved(msg string, warn bool) {
	done := m.selectedFile
	delete(m.drafts, m.conflictPath())
	m.viewMode = ViewModeDiff
	m.reloadComparison()
	if m.errorMsg != "" {
		// Nothing differs from the left ref any more, so there's nothing to load.
		if left, err := git.Unmerged(m.gitRoot); err == nil && len(left) == 0 {
			m.errorMsg = ""
			m.conflicts, m.conflictInfo = nil, nil
			m.diffGen++
			m.operation = git.CurrentOperation(m.gitRoot)
		}
	}
	if next := m.nextConflicted(done, 1); next != "" {
		m.selectedFile = next
		m.openConflictView()
		m.statusMsg = fmt.Sprintf("%s %s left.", msg, plural(len(m.conflicts), "conflicted file"))
	} else if len(m.conflicts) == 0 {
		m.statusMsg = msg + " " + finishHint(m.operation)
	}
	m.statusWarn = warn
}

// finishHint says what to do once every conflict is resolved.
func finishHint(op git.Operation) string {
	if op.Continue == "" {
		return "All conflicts resolved."
	}
	return "All conflicts resolved. Run: " + op.Continue
}

// nextConflicted returns the conflicted file after (dir 1) or before (dir -1)
// from in list order, wrapping round, or "" if there's no other.
func (m *Model) nextConflicted(from string, dir int) string {
	var files []string
	for _, f := range m.getSortedFiles() {
		if m.conflicts[f] {
			files = append(files, f)
		}
	}
	if len(files) == 0 {
		return ""
	}
	at := -1
	for i, f := range files {
		if f == from {
			at = i
		}
	}
	if at < 0 { // resolved: the first one after where it was
		for _, f := range files {
			if f > from {
				return f
			}
		}
		return files[0]
	}
	if len(files) == 1 {
		return ""
	}
	return files[(at+dir+len(files))%len(files)]
}

// stepConflictedFile moves to another conflicted file. Choices are kept.
func (m *Model) stepConflictedFile(dir int) {
	if next := m.nextConflicted(m.selectedFile, dir); next != "" {
		m.selectedFile = next
		m.openConflictView()
	}
}

// chooseConflict sets the focused block's choice and, unless undoing, moves
// to the next unresolved block.
func (m *Model) chooseConflict(c conflict.Choice) {
	if m.conflictFile == nil {
		switch c {
		case conflict.Ours, conflict.Theirs:
			m.draft().whole = c.String()
		case conflict.Unresolved:
			m.draft().whole = ""
		default:
			m.errorMsg = "Only one side can be kept for a whole file: use o or t"
		}
		return
	}
	if len(m.conflictChoices) == 0 {
		return
	}
	m.conflictChoices[m.conflictIdx] = c
	if c == conflict.Unresolved {
		return
	}
	for i := m.conflictIdx + 1; i < len(m.conflictChoices); i++ {
		if m.conflictChoices[i] == conflict.Unresolved {
			m.moveConflict(i)
			return
		}
	}
}

func (m *Model) moveConflict(i int) {
	if i < 0 || i >= len(m.conflictChoices) || i == m.conflictIdx {
		return
	}
	m.conflictIdx = i
	m.conflictScroll, m.conflictHScroll = 0, 0
}

func (m *Model) handleConflictKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	m.clearMessages()
	switch msg.String() {
	case "ctrl+c", "q":
		return m, m.quit(msg.String())
	case "esc":
		m.viewMode = ViewModeDiff
		m.ensureDiffLoaded()
	case "down", "j", "]":
		m.moveConflict(m.conflictIdx + 1)
	case "up", "k", "[":
		m.moveConflict(m.conflictIdx - 1)
	case "n":
		m.stepConflictedFile(1)
	case "p":
		m.stepConflictedFile(-1)
	case "pgdown":
		m.conflictScroll += max(1, m.paneInnerHeight()/2)
	case "pgup":
		m.conflictScroll = max(0, m.conflictScroll-max(1, m.paneInnerHeight()/2))
	case "right", "l":
		m.conflictHScroll += 4
	case "left", "h":
		m.conflictHScroll = max(0, m.conflictHScroll-4)
	case "v":
		m.showBase = !m.showBase
		m.conflictScroll = 0 // the ancestor is at the top
	case "o":
		m.chooseConflict(conflict.Ours)
	case "t":
		m.chooseConflict(conflict.Theirs)
	case "b":
		m.chooseConflict(conflict.OursThenTheirs)
	case "B":
		m.chooseConflict(conflict.TheirsThenOurs)
	case "u":
		m.chooseConflict(conflict.Unresolved)
	case "U", "O", "T":
		c := map[string]conflict.Choice{"O": conflict.Ours, "T": conflict.Theirs}[msg.String()]
		if m.conflictFile == nil {
			m.chooseConflict(c)
			break
		}
		for i := range m.conflictChoices {
			m.conflictChoices[i] = c
		}
	case "s":
		return m, m.saveConflicts(false)
	case "A":
		return m, m.saveConflicts(true)
	case "r":
		m.reloadConflicts()
		if m.errorMsg == "" && m.statusMsg == "" {
			m.statusMsg = "Reloaded from disk"
		}
	case "e":
		return m, m.editConflict()
	case "E":
		line := 0
		if len(m.conflictChoices) > 0 {
			line = m.conflictFile.Blocks[m.conflictIdx].StartLine
		}
		cmd, err := m.editorCommand(m.conflictPath(), line)
		if err != nil {
			m.errorMsg = err.Error()
			return m, nil
		}
		return m, runExternal("edit", cmd)
	case "R":
		return m, m.resolveConflict()
	case "?", "f1":
		m.openHelp()
	}
	return m, nil
}

// editConflict opens the focused conflict in the editor, in a temporary file.
func (m *Model) editConflict() tea.Cmd {
	if len(m.conflictChoices) == 0 {
		m.errorMsg = "There's no conflict here to edit. E edits the file"
		return nil
	}
	block := m.conflictFile.Blocks[m.conflictIdx]
	text := conflict.Text(block.Lines(m.conflictChoices[m.conflictIdx]))
	f, err := os.CreateTemp("", "katcmp-*-"+filepath.Base(m.selectedFile))
	if err != nil {
		m.errorMsg = err.Error()
		return nil
	}
	_, err = f.WriteString(text)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(f.Name()) //nolint:errcheck
		m.errorMsg = err.Error()
		return nil
	}
	cmd, err := m.editorCommand(f.Name(), 1)
	if err != nil {
		os.Remove(f.Name()) //nolint:errcheck
		m.errorMsg = err.Error()
		return nil
	}
	m.editing = &conflictEdit{temp: f.Name(), before: text, block: block, index: m.conflictIdx}
	return runExternal("conflict", cmd)
}

// finishConflictEdit takes the edited text as the conflict's result.
func (m *Model) finishConflictEdit(errText string) {
	edit := m.editing
	m.editing = nil
	if edit == nil {
		return
	}
	defer os.Remove(edit.temp) //nolint:errcheck
	data, err := os.ReadFile(edit.temp)
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	switch {
	case errText != "":
		m.errorMsg = "The editor failed: " + errText
	case err != nil:
		m.errorMsg = err.Error()
	case text == edit.before:
		m.statusMsg = "Nothing changed. If your editor opens another window, use E to edit the file instead"
	case len(conflict.MarkerLines(text)) > 0:
		m.errorMsg = "The result still has conflict markers, so it wasn't used"
	default:
		edit.block.SetCustom(text)
		m.conflictIdx = edit.index
		m.chooseConflict(conflict.Custom)
	}
}

// reloadConflicts reloads everything from disk, keeping choices that still apply.
func (m *Model) reloadConflicts() {
	m.reloadComparison()
	if m.viewMode == ViewModeConflict {
		m.afterExternalInConflictView()
	}
}

// afterExternalInConflictView refreshes the view after an editor or merge
// tool ran, leaving it when the file is no longer conflicted.
func (m *Model) afterExternalInConflictView() {
	if !m.conflicts[m.selectedFile] {
		m.viewMode = ViewModeDiff
		m.loadDiff()
		if m.errorMsg == "" {
			m.statusMsg = m.selectedFile + " is no longer conflicted"
			if len(m.conflicts) == 0 {
				m.statusMsg += ". " + finishHint(m.operation)
			}
		}
		return
	}
	if err := m.loadConflicts(); err != nil {
		m.errorMsg = err.Error()
	}
}

// ---- Rendering --------------------------------------------------------------

// renderConflictPane returns the title and lines of the conflict pane.
func (m *Model) renderConflictPane(w, h int) (string, []string) {
	if m.conflictFile == nil {
		return m.renderWholeFilePane(w)
	}
	f := m.conflictFile
	n := len(f.Blocks)
	resolved := n - conflict.Remaining(n, m.conflictChoices)
	title := fmt.Sprintf("Resolve conflicts · %s  [%d/%d resolved]", sanitizeLine(m.selectedFile), resolved, n)

	var lines []string
	if banner := m.renderStatusBanner(w); banner != "" {
		lines = append(lines, banner)
	}
	if n == 0 {
		return title, append(lines,
			" No conflict markers left, but git still lists this file as conflicted.",
			" Press A to mark it resolved (git add), or Esc to go back.")
	}

	// Block list (a window around the focused block)
	listMax := min(n, max(1, h/4))
	start := max(0, min(m.conflictIdx-listMax/2, n-listMax))
	for i := start; i < start+listMax; i++ {
		blk := f.Blocks[i]
		cursor := "  "
		if i == m.conflictIdx {
			cursor = "▶ "
		}
		state := conflictStateStyle.Render("unresolved")
		if c := m.conflictChoices[i]; c != conflict.Unresolved {
			state = statusStyle.Render(choiceNames[c])
		}
		lines = append(lines, fmt.Sprintf("%s#%d  line %d  ours %d / theirs %d lines  ", cursor, i+1, blk.StartLine, len(blk.Ours), len(blk.Theirs))+state)
	}
	lines = append(lines, "")

	// Focused block in detail
	detail := m.renderConflictDetail(m.conflictIdx, w)
	room := max(3, h-len(lines))
	if len(detail) <= room {
		m.conflictScroll = 0
		return title, append(lines, detail...)
	}
	room-- // for the position
	m.conflictScroll = max(0, min(m.conflictScroll, len(detail)-room))
	end := m.conflictScroll + room
	lines = append(lines, detail[m.conflictScroll:end]...)
	pos := fmt.Sprintf("  Lines %d–%d of %d · PgUp/PgDn scrolls", m.conflictScroll+1, end, len(detail))
	return title, append(lines, helpStyle.Render(truncate(pos, w)))
}

// sideLabel is a conflict's heading for one side, saying what it is in the
// operation under way, as ours and theirs swap over in a rebase.
func conflictSideLabel(name, meaning, label string) string {
	if meaning != "" {
		name += " · " + meaning
	}
	if label != "" {
		name += " (" + label + ")"
	}
	return name
}

// renderConflictDetail shows block i: context, then either both sides or the
// chosen result.
func (m *Model) renderConflictDetail(i, width int) []string {
	f := m.conflictFile
	blk := f.Blocks[i]
	var out []string
	add := func(style lipgloss.Style, lines []string) {
		for _, l := range lines {
			out = append(out, style.Render(truncate("  "+scrollRight(sanitizeLine(l), m.conflictHScroll), width)))
		}
	}
	label := func(text string) string {
		return conflictLabelStyle.Render(truncate(sanitizeLine(text), width))
	}
	before, after := f.Context(i, 2)
	add(equalLineStyle, before)
	if m.showBase {
		switch {
		case blk.Base == nil:
			out = append(out, label("── Common ancestor: not available for this conflict ──"))
		case len(blk.Base) == 0:
			out = append(out, label("── Common ancestor: no lines here ──"))
		default:
			out = append(out, label("── Common ancestor ──"))
			add(equalLineStyle, blk.Base)
		}
	}
	ours := conflictSideLabel("Ours", m.operation.Ours, blk.OursLabel)
	theirs := conflictSideLabel("Theirs", m.operation.Theirs, blk.TheirsLabel)
	switch c := m.conflictChoices[i]; {
	case c != conflict.Unresolved:
		out = append(out, label("── Result: "+choiceNames[c]+" ──"))
		add(conflictResultStyle, blk.Lines(c))
		if len(blk.Lines(c)) == 0 {
			out = append(out, helpStyle.Render("  (no lines)"))
		}
	case width >= sideBySideConflictWidth:
		half := (width - 1) / 2
		out = append(out, conflictLabelStyle.Render(fitCell(sanitizeLine(ours), half)+"│"+truncate(sanitizeLine(theirs), width-half-1)))
		for _, r := range blk.Rows() {
			left := m.conflictCell(r.HasOurs, r.Same, r.Ours, r.OursSpans, conflictOursStyle, half)
			right := m.conflictCell(r.HasTheirs, r.Same, r.Theirs, r.TheirsSpans, conflictTheirsStyle, width-half-1)
			out = append(out, left+"│"+right)
		}
	default:
		rows := blk.Rows()
		out = append(out, label("── "+ours+" ──"))
		for _, r := range rows {
			if r.HasOurs {
				out = append(out, m.conflictCell(true, r.Same, r.Ours, r.OursSpans, conflictOursStyle, width))
			}
		}
		out = append(out, label("── "+theirs+" ──"))
		for _, r := range rows {
			if r.HasTheirs {
				out = append(out, m.conflictCell(true, r.Same, r.Theirs, r.TheirsSpans, conflictTheirsStyle, width))
			}
		}
	}
	add(equalLineStyle, after)
	return out
}

// conflictCell draws one side of a row, exactly w cells wide, with the words
// that differ in reverse.
func (m *Model) conflictCell(has, same bool, text string, spans []differ.Span, style lipgloss.Style, w int) string {
	if !has {
		return strings.Repeat(" ", max(0, w))
	}
	if same {
		style = equalLineStyle
	}
	if len(spans) == 0 {
		return style.Render(fitCell("  "+scrollRight(sanitizeLine(text), m.conflictHScroll), w))
	}
	var b strings.Builder
	for _, s := range spans {
		if s.Changed {
			b.WriteString(style.Reverse(true).Render(sanitizeLine(s.Text)))
		} else {
			b.WriteString(style.Render(sanitizeLine(s.Text)))
		}
	}
	return fitCell("  "+scrollRight(b.String(), m.conflictHScroll), w)
}

// renderWholeFilePane shows a conflict over a whole file.
func (m *Model) renderWholeFilePane(w int) (string, []string) {
	info := m.conflictInfo[m.selectedFile]
	title := fmt.Sprintf("Resolve conflict · %s  [%s]", sanitizeLine(m.selectedFile), info.Kind)
	why := "One side deleted this file, or moved it, so the choice is for the whole file."
	if info.Binary {
		why = "This is a binary file, so the choice is for the whole file."
	}
	lines := []string{" " + why, ""}
	option := func(k, side, meaning string, has bool) {
		what := "keep " + side
		if !has {
			what = "delete the file (" + side + " doesn't have it)"
		}
		mark, style := "  ", lipgloss.NewStyle()
		if m.draft().whole == side {
			mark, style = "▶ ", statusStyle
		}
		lines = append(lines, style.Render(truncate(fmt.Sprintf(" %s%s  %s — %s", mark, k, what, meaning), w)))
	}
	option("o", "ours", m.operation.Ours, info.Kind.HasOurs())
	option("t", "theirs", m.operation.Theirs, info.Kind.HasTheirs())
	return title, append(lines, "", " Press A to resolve it. A copy of the current file is kept as .orig.")
}
