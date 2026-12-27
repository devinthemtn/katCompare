package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"katcompare/internal/config"
	"katcompare/internal/conflict"
	"katcompare/internal/differ"
	"katcompare/internal/external"
	"katcompare/internal/file"
	"katcompare/internal/git"
	"katcompare/internal/gitload"
	"katcompare/internal/merge"
	"katcompare/internal/proc"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// App is the Wails service bound to the frontend. It holds the currently loaded comparison
// so the frontend can request diffs / trigger merges / copies by relative
// path without re-sending file content on every call.
type App struct {
	fileManager *file.Manager
	differ      *differ.Differ
	merger      *merge.Merger

	// mu guards the comparison: everything from here to identical, which a load
	// replaces. Frontend calls can overlap, so every exported method that uses
	// it takes mu: a read lock to look, the write lock to load or to write
	// files. Unexported methods expect the caller to hold it.
	mu sync.RWMutex

	leftPath  string
	rightPath string
	leftFile  *file.FileInfo
	rightFile *file.FileInfo
	allFiles  map[string]*file.FileComparison

	gitMode   bool
	gitRoot   string
	leftRef   string
	rightRef  string
	conflicts map[string]gitload.Conflict
	operation git.Operation // what the conflicts are from

	// The history of one file, when that's showing: allFiles holds its versions,
	// by commit. Otherwise nil.
	history *gitload.History

	// Running as git's merge tool, for one file.
	mergetool *gitload.Mergetool
	merged    atomic.Bool // saved with no conflicts left

	// Saves made this session.
	merges *merge.Tracker

	// Settings for the current comparison, read when it's loaded and kept until
	// the next one. Merge selections are line numbers, so the diff a save
	// recomputes has to come out the same as the one on screen.
	diffOpts      differ.Options
	hideIdentical bool

	// Stops the history being loaded, if there is one. A history reads git before
	// taking mu, as that can be slow, so a newer load has to call it off.
	loadMu     sync.Mutex
	cancelLoad context.CancelFunc

	// Files read recently, oldest first. Frontend calls can overlap, so access
	// goes through openMu.
	openMu    sync.Mutex
	opened    []*openedFile
	openToken int

	identical map[string]bool // files with no differences to show

	// Paths passed on the command line, pre-filled into the UI on startup.
	initialPaths []string
	initialGit   []string // left and right refs, when started with --git

	initialHistory string // the file, when started with --history
}

func NewApp(initialPaths []string) *App {
	return &App{
		initialPaths: initialPaths,
		fileManager:  file.New(),
		differ:       differ.New(),
		merger:       merge.New(),
		allFiles:     make(map[string]*file.FileComparison),
		merges:       merge.NewTracker(),
	}
}

// conflictResolvedEvent is sent when a git mergetool launched by
// ResolveConflict exits. Data: [relPath, errMsg].
const conflictResolvedEvent = "conflict-resolved"

func init() {
	application.RegisterEvent[[]string](conflictResolvedEvent)
}

// ---- DTOs exposed to the frontend ----

type FileEntry struct {
	RelPath     string `json:"relPath"`
	DisplayName string `json:"displayName"`
	Source      string `json:"source"` // "both" | "left" | "right"
	Identical   bool   `json:"identical"`
	Conflicted  bool   `json:"conflicted"`

	MergeStatus *MergeStatusDTO `json:"mergeStatus,omitempty"`
	Version     *VersionDTO     `json:"version,omitempty"` // set in a file's history
}

// VersionDTO is one version of a file. Uncommitted changes have no hash.
type VersionDTO struct {
	Hash    string `json:"hash"` // shortened
	Author  string `json:"author"`
	Date    string `json:"date"`
	Subject string `json:"subject"`
	Status  string `json:"status"`  // "M", "A", "D", "R" or "C"
	OldPath string `json:"oldPath"` // the name it was renamed or copied from
}

// HistoryDTO says which file's versions a comparison lists.
type HistoryDTO struct {
	Path           string `json:"path"`
	AgainstWorking bool   `json:"againstWorking"`
	More           bool   `json:"more"` // older versions aren't listed
}

// MergeStatusDTO describes the last save of a file this session, for as long
// as the file on disk still matches that save.
type MergeStatusDTO struct {
	State   string   `json:"state"`   // "safe" | "check"
	Kind    string   `json:"kind"`    // "merge" | "conflicts"
	Target  string   `json:"target"`  // name of the file saved to
	Backup  string   `json:"backup"`  // name of its backup
	Applied int      `json:"applied"` // merge saves only
	Skipped int      `json:"skipped"` // merge saves only
	Issues  []string `json:"issues"`  // why State is "check"
}

type ComparisonResult struct {
	HiddenIdentical int         `json:"hiddenIdentical"` // files left out by hide_identical
	LeftLabel       string      `json:"leftLabel"`
	RightLabel      string      `json:"rightLabel"`
	GitMode         bool        `json:"gitMode"`
	Dirs            bool        `json:"dirs"` // two directories (not git), so both can open in a diff tool
	Files           []FileEntry `json:"files"`

	Conflicts int          `json:"conflicts"` // conflicted files left
	Operation OperationDTO `json:"operation"`
	Mergetool bool         `json:"mergetool"` // running as git's merge tool
	History   *HistoryDTO  `json:"history,omitempty"`
}

// OperationDTO is the git operation that left conflicts, if there is one.
type OperationDTO struct {
	Name     string `json:"name"`
	Continue string `json:"continue"` // the command that finishes it
	Ours     string `json:"ours"`     // what each side is during it
	Theirs   string `json:"theirs"`
}

type DiffLineDTO struct {
	Type         string `json:"type"` // "equal" | "insert" | "delete"
	Content      string `json:"content"`
	LeftLineNum  int    `json:"leftLineNum"`
	RightLineNum int    `json:"rightLineNum"`
}

type SideBySideRowDTO struct {
	Type         string `json:"type"` // "equal" | "insert" | "delete" | "modified"
	LeftContent  string `json:"leftContent"`
	RightContent string `json:"rightContent"`
	LeftLineNum  int    `json:"leftLineNum"`
	RightLineNum int    `json:"rightLineNum"`
}

type DiffResult struct {
	RelPath     string        `json:"relPath"`
	DisplayName string        `json:"displayName"`
	Source      string        `json:"source"`
	LeftLabel   string        `json:"leftLabel"`
	RightLabel  string        `json:"rightLabel"`
	Lines       []DiffLineDTO `json:"lines"`
	Equal       int           `json:"equal"`
	Inserted    int           `json:"inserted"`
	Deleted     int           `json:"deleted"`
	CanMerge    bool          `json:"canMerge"`

	// Whether each side is a real file on disk that can be opened in an editor.
	LeftEditable  bool `json:"leftEditable"`
	RightEditable bool `json:"rightEditable"`
	Conflicted    bool `json:"conflicted"`

	MergeStatus *MergeStatusDTO `json:"mergeStatus,omitempty"`
	Ignoring    string          `json:"ignoring"` // what the diff ignores, or ""
	Token       int             `json:"token"`    // pass back to SaveMerge
}

type GitRefOption struct {
	Ref   string `json:"ref"` // "" means the working tree
	Label string `json:"label"`
	Group string `json:"group"`
}

type MergeSaveRequest struct {
	RelPath            string `json:"relPath"`
	Target             string `json:"target"` // "left" | "right"
	SelectedInsertions []int  `json:"selectedInsertions"`
	SelectedDeletions  []int  `json:"selectedDeletions"`
	Token              int    `json:"token"` // from the DiffResult the selections were made on
}

// ---- Dialogs ----

// dialogStartDir picks the folder a file dialog opens in: the folder of the
// path already entered for that side, or else the current directory (the one
// the app was launched from, e.g. a WSL directory via katcmp-win).
func dialogStartDir(current string) string {
	if current = strings.TrimSpace(current); current != "" {
		if info, err := os.Stat(current); err == nil {
			if info.IsDir() {
				return current
			}
			return filepath.Dir(current)
		}
		if dir := filepath.Dir(current); dir != "." {
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				return dir
			}
		}
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return ""
}

// SelectDirectory opens a folder picker starting near current (the path in
// the input box, may be empty).
func (a *App) SelectDirectory(current string) (string, error) {
	return application.Get().Dialog.OpenFile().
		SetTitle("Select Directory").
		SetDirectory(dialogStartDir(current)).
		CanChooseDirectories(true).
		CanChooseFiles(false).
		CanCreateDirectories(true).
		PromptForSingleSelection()
}

// SelectFile opens a file picker starting near current (the path in the
// input box, may be empty).
func (a *App) SelectFile(current string) (string, error) {
	return application.Get().Dialog.OpenFile().
		SetTitle("Select File").
		SetDirectory(dialogStartDir(current)).
		CanChooseFiles(true).
		PromptForSingleSelection()
}

// ---- Loading comparisons ----

// GetInitialPaths returns the left/right paths given on the command line
// (zero, one or two entries).
func (a *App) GetInitialPaths() []string {
	return a.initialPaths
}

// GetInitialGit returns the left and right refs when the app was started with
// --git, or nothing.
func (a *App) GetInitialGit() []string {
	return a.initialGit
}

// LoadComparison loads left/right paths (files or directories) and returns
// the merged file list (common files + files unique to either side).
func (a *App) LoadComparison(leftPath, rightPath string) (*ComparisonResult, error) {
	a.startLoad()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mergetool != nil {
		return nil, errMergetool
	}
	if leftPath == "" || rightPath == "" {
		return nil, fmt.Errorf("both a left and right path are required")
	}

	a.applyConfig()
	leftFile, err := a.fileManager.LoadPath(leftPath)
	if err != nil {
		return nil, fmt.Errorf("left path: %w", err)
	}
	rightFile, err := a.fileManager.LoadPath(rightPath)
	if err != nil {
		return nil, fmt.Errorf("right path: %w", err)
	}

	a.gitMode = false
	a.history = nil
	a.conflicts = nil
	a.leftPath = leftPath
	a.rightPath = rightPath
	a.leftFile = leftFile
	a.rightFile = rightFile
	a.allFiles = file.FindAllFiles(leftFile, rightFile)

	if len(a.allFiles) == 0 {
		return nil, fmt.Errorf("no comparable text files found under the given paths")
	}

	return a.buildComparisonResult(), nil
}

// ListGitRefs returns the refs offered in the Git mode dropdowns: common
// refs, branches, tags and recent commits of the repository the app runs in.
// It includes the working tree (Ref "") for the right side to offer.
func (a *App) ListGitRefs() ([]GitRefOption, error) {
	root, err := git.FindRoot()
	if err != nil {
		return nil, err
	}
	refs, err := git.ListRefs(root, true)
	if err != nil {
		return nil, err
	}
	opts := make([]GitRefOption, len(refs))
	for i, r := range refs {
		opts[i] = GitRefOption{Ref: r.Ref, Label: r.Label, Group: r.Group}
	}
	return opts, nil
}

// LoadGitComparison loads a diff between two git refs, or a ref and the
// working tree when rightRef is empty.
func (a *App) LoadGitComparison(leftRef, rightRef string) (*ComparisonResult, error) {
	a.startLoad()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.applyConfig()
	if a.mergetool != nil {
		return a.showGitFiles(a.mergetool.Dir(), "ours", "", a.mergetool.Files()), nil
	}
	if leftRef == "" {
		leftRef = "HEAD"
	}

	root, err := git.FindRoot()
	if err != nil {
		return nil, err
	}

	statuses, err := git.ChangedFiles(root, leftRef, rightRef)
	if err != nil {
		return nil, err
	}

	rightLabel := rightRef
	if rightLabel == "" {
		rightLabel = "working tree"
		statuses = git.WithPaths(statuses, a.merges.SavedUnder(root))
	}
	if len(statuses) == 0 && len(a.conflicts) > 0 && leftRef == a.leftRef && rightRef == a.rightRef {
		// Resolving the last conflict left nothing different: an empty list, not
		// an error that leaves the old one showing.
		return a.showGitFiles(root, leftRef, rightRef, gitload.Files{}), nil
	}
	if len(statuses) == 0 {
		return nil, fmt.Errorf("no changes found between %s and %s", leftRef, rightLabel)
	}

	files := gitload.Load(root, leftRef, rightRef, statuses)
	if len(files.All) == 0 {
		return nil, fmt.Errorf("no comparable text files changed between %s and %s", leftRef, rightLabel)
	}
	return a.showGitFiles(root, leftRef, rightRef, files), nil
}

// showGitFiles replaces the comparison with files from git.
func (a *App) showGitFiles(root, leftRef, rightRef string, files gitload.Files) *ComparisonResult {
	leftLabel, rightLabel := fmt.Sprintf("git:%s", leftRef), rightRef
	if rightLabel == "" {
		rightLabel = "working tree"
	}
	a.gitMode = true
	a.history = nil
	a.gitRoot = root
	a.leftRef = leftRef
	a.rightRef = rightRef
	a.conflicts = files.Conflicts
	a.operation = git.Operation{}
	if rightRef == "" {
		a.operation = git.CurrentOperation(root)
	}
	a.leftPath = leftLabel
	a.rightPath = rightLabel
	a.leftFile = &file.FileInfo{Path: leftLabel, Name: leftRef, IsDir: true}
	a.rightFile = &file.FileInfo{Path: rightLabel, Name: rightLabel, IsDir: true}
	a.allFiles = files.All

	return a.buildComparisonResult()
}

// GetInitialHistory returns the file given with --history, or "".
func (a *App) GetInitialHistory() string { return a.initialHistory }

var errHistory = errors.New("not available in a file's history")

// startLoad calls off a history still being loaded, as something newer was asked
// for, and returns a context that the next load ends.
func (a *App) startLoad() context.Context {
	a.loadMu.Lock()
	defer a.loadMu.Unlock()
	if a.cancelLoad != nil {
		a.cancelLoad()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancelLoad = cancel
	return ctx
}

// CancelHistory stops loading a history. The comparison stays as it was.
func (a *App) CancelHistory() { a.startLoad() }

// HistoryTarget says where the history of a file in the comparison comes from,
// to pass to LoadHistory.
func (a *App) HistoryTarget(relPath string) (gitload.HistoryTarget, error) {
	ctx := a.startLoad()
	target, paths, err := a.historySource(relPath)
	if err != nil {
		return target, err
	}
	if target.Root == "" {
		return gitload.TargetForFiles(ctx, paths...)
	}
	target = gitload.TargetForRefs(ctx, target.Root, target.Path, target.Ref, relPath)
	return target, ctx.Err()
}

// historySource returns what HistoryTarget works from: the files on disk, or for a
// git comparison its root, with the left ref in Path and the right in Ref.
func (a *App) historySource(relPath string) (target gitload.HistoryTarget, paths []string, err error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.mergetool != nil {
		return target, nil, errMergetool
	}
	if a.history != nil {
		return target, nil, fmt.Errorf("this is already a file's history")
	}
	comp, ok := a.allFiles[relPath]
	if !ok {
		return target, nil, fmt.Errorf("file not found: %s", relPath)
	}
	if a.gitMode {
		return gitload.HistoryTarget{Root: a.gitRoot, Path: a.leftRef, Ref: a.rightRef}, nil, nil
	}
	for _, side := range []string{"right", "left"} {
		if path := a.editablePath(comp, side); path != "" {
			paths = append(paths, path)
		}
	}
	return target, paths, nil
}

// LoadHistory lists the versions of one file. A target with no root is a file on
// disk, as from the command line. If it fails, the comparison stays as it was.
func (a *App) LoadHistory(target gitload.HistoryTarget, againstWorking bool) (*ComparisonResult, error) {
	if a.mergetool != nil {
		return nil, errMergetool
	}
	ctx := a.startLoad()
	if target.Root == "" {
		var err error
		if target, err = gitload.TargetForFiles(ctx, target.Path); err != nil {
			return nil, err
		}
	}
	h, err := gitload.LoadHistory(ctx, target, againstWorking)
	if err != nil {
		return nil, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	a.applyConfig()
	// Only the working copy is a file to open, and it's always on the right.
	a.showGitFiles(target.Root, "HEAD", "", gitload.Files{})
	a.operation = git.Operation{}
	a.history = h
	a.allFiles = h.All
	return a.buildHistoryResult(), nil
}

// buildHistoryResult lists the versions, newest first. It doesn't look for
// identical ones, which would mean reading them all.
func (a *App) buildHistoryResult() *ComparisonResult {
	h := a.history
	entries := make([]FileEntry, len(h.Rows))
	for i, r := range h.Rows {
		entries[i] = FileEntry{
			RelPath:     r.Key,
			DisplayName: r.Title(),
			Source:      sourceString(h.All[r.Key].Source),
			Version: &VersionDTO{Hash: r.Short, Author: r.Author, Date: r.Date, Subject: r.Subject,
				Status: string(rune(r.Status)), OldPath: r.OldPath},
		}
	}
	return &ComparisonResult{
		LeftLabel: a.leftPath, RightLabel: a.rightPath, GitMode: true, Files: entries,
		History: &HistoryDTO{Path: h.Target.Path, AgainstWorking: h.AgainstWorking, More: h.More},
	}
}

// applyConfig reads the config file's settings for the next comparison.
func (a *App) applyConfig() {
	cfg, _ := config.Load() // GetSettings reports any problem with the file
	a.fileManager.SetOptions(cfg.FileOptions())
	a.diffOpts = cfg.DifferOptions()
	a.differ = differ.NewWithOptions(a.diffOpts)
	a.hideIdentical = cfg.Compare.HideIdentical
	a.openMu.Lock()
	a.opened = nil
	a.openMu.Unlock()
}

func (a *App) buildComparisonResult() *ComparisonResult {
	var same func(string, string) bool
	if a.diffOpts.Describe() != "" {
		same = a.diffOpts.Same
	}
	a.identical = file.Identical(a.allFiles, same)

	entries := make([]FileEntry, 0, len(a.allFiles))
	backups := a.merges.Backups()
	// Comparing two single files always shows them.
	canHide := a.hideIdentical && (a.gitMode || (a.leftFile != nil && a.rightFile != nil && a.leftFile.IsDir && a.rightFile.IsDir))
	hidden := 0
	for relPath, comp := range a.allFiles {
		if a.isMergeBackup(comp, backups) {
			continue
		}
		entry := FileEntry{
			RelPath:     relPath,
			DisplayName: a.displayNameForFile(relPath),
			Source:      sourceString(comp.Source),
			Conflicted:  a.conflicted(relPath),
			MergeStatus: a.mergeStatusFor(comp),
		}
		if comp.Source == file.SourceBoth {
			entry.Identical = a.identical[relPath]
			if canHide && entry.Identical && entry.MergeStatus == nil && !entry.Conflicted {
				hidden++
				continue
			}
		}
		entries = append(entries, entry)
	}
	// Conflicts come first: they're what has to be dealt with.
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Conflicted != entries[j].Conflicted {
			return entries[i].Conflicted
		}
		return entries[i].RelPath < entries[j].RelPath
	})

	return &ComparisonResult{
		LeftLabel:  a.leftPath,
		RightLabel: a.rightPath,
		GitMode:    a.gitMode,
		Dirs:       !a.gitMode && a.leftFile.IsDir && a.rightFile.IsDir,
		Files:      entries,

		HiddenIdentical: hidden,

		Conflicts: len(a.conflicts),
		Operation: OperationDTO(a.operation),
		Mergetool: a.mergetool != nil,
	}
}

func (a *App) conflicted(relPath string) bool {
	_, ok := a.conflicts[relPath]
	return ok
}

// displayNameForFile mirrors the TUI's logic: when comparing two single
// files directly, both are keyed by "." and we should show their actual
// filenames instead of a meaningless ".".
func (a *App) displayNameForFile(relPath string) string {
	if a.history != nil {
		if r, ok := a.history.Row(relPath); ok {
			return r.Title()
		}
	}
	if relPath != "." {
		return relPath
	}
	comparison, exists := a.allFiles[relPath]
	if !exists {
		return relPath
	}
	switch comparison.Source {
	case file.SourceBoth:
		if comparison.LeftFile.Name == comparison.RightFile.Name {
			return comparison.LeftFile.Name
		}
		return comparison.LeftFile.Name + " ↔ " + comparison.RightFile.Name
	case file.SourceLeft:
		return comparison.LeftFile.Name
	case file.SourceRight:
		return comparison.RightFile.Name
	}
	return relPath
}

func sourceString(s file.FileSource) string {
	switch s {
	case file.SourceBoth:
		return "both"
	case file.SourceLeft:
		return "left"
	case file.SourceRight:
		return "right"
	}
	return "both"
}

// ---- Diffing ----

func (a *App) GetDiff(relPath string) (*DiffResult, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	opened, err := a.openFile(relPath)
	if err != nil {
		return nil, err
	}
	comp := opened.comp
	equal, inserted, deleted := opened.diff.GetStats()

	return &DiffResult{
		RelPath:     relPath,
		DisplayName: a.displayNameForFile(relPath),
		Source:      sourceString(comp.Source),
		LeftLabel:   opened.diff.LeftFile,
		RightLabel:  opened.diff.RightFile,
		Lines:       toDiffLineDTOs(opened.diff.Lines),
		Equal:       equal,
		Inserted:    inserted,
		Deleted:     deleted,
		CanMerge:    a.history == nil && comp.Source == file.SourceBoth && !a.conflicts[relPath].Whole,

		LeftEditable:  a.editablePath(comp, "left") != "",
		RightEditable: a.editablePath(comp, "right") != "",
		Conflicted:    a.conflicted(relPath),
		MergeStatus:   a.mergeStatusFor(comp),
		Ignoring:      a.diffOpts.Describe(),
		Token:         opened.token,
	}, nil
}

// GetSideBySide returns the side-by-side rows of an open file. It's separate
// from GetDiff so that the page only gets the text of the view in use.
func (a *App) GetSideBySide(relPath string) ([]SideBySideRowDTO, error) {
	opened := a.findOpened(relPath)
	if opened == nil {
		return nil, fmt.Errorf("%s isn't open", relPath)
	}
	return toSideBySideDTOs(differ.BuildSideBySideRows(opened.diff.Lines)), nil
}

// openedFile is a file as shown: its two sides and their diff. A save works from
// these, so what it writes always matches what was on screen.
type openedFile struct {
	relPath     string
	comp        *file.FileComparison
	left, right string
	diff        *differ.FileDiff
	token       int // says which reading of the file this is
}

// maxOpenedFiles is how many recent files are kept. Only the latest is on screen,
// but the page's calls can overlap, so an older file's call can finish after a
// newer one's. Keeping a few means that can't push out the file on screen.
const maxOpenedFiles = 4

// findOpened returns the kept copy of relPath, or nil.
func (a *App) findOpened(relPath string) *openedFile {
	a.openMu.Lock()
	defer a.openMu.Unlock()
	for _, opened := range a.opened {
		if opened.relPath == relPath {
			return opened
		}
	}
	return nil
}

// openFile reads relPath as it is now, and keeps it.
func (a *App) openFile(relPath string) (*openedFile, error) {
	comp, ok := a.allFiles[relPath]
	if !ok {
		return nil, fmt.Errorf("file not found: %s", relPath)
	}
	left, right, leftLabel, rightLabel := "", "", "<file not found>", "<file not found>"
	var err error
	unreadable := func(err error) error {
		if a.history != nil {
			return fmt.Errorf("can't show %s: %w", a.displayNameForFile(relPath), err)
		}
		return fmt.Errorf("couldn't read %s, which may have changed since it was loaded. Compare again to refresh: %w", relPath, err)
	}
	if comp.LeftFile != nil {
		leftLabel = comp.LeftFile.Path
		if left, err = comp.LeftFile.Text(); err != nil {
			return nil, unreadable(err)
		}
	}
	if comp.RightFile != nil {
		rightLabel = comp.RightFile.Path
		if right, err = comp.RightFile.Text(); err != nil {
			return nil, unreadable(err)
		}
	}
	opened := &openedFile{
		relPath: relPath,
		comp:    comp,
		left:    left,
		right:   right,
		diff:    a.differ.CompareStrings(leftLabel, rightLabel, left, right),
	}

	a.openMu.Lock()
	defer a.openMu.Unlock()
	a.openToken++
	opened.token = a.openToken
	kept := a.opened[:0]
	for _, other := range a.opened {
		if other.relPath != relPath {
			kept = append(kept, other)
		}
	}
	a.opened = append(kept, opened)
	if len(a.opened) > maxOpenedFiles {
		a.opened = a.opened[1:]
	}
	return opened, nil
}

func toDiffLineDTOs(lines []differ.DiffLine) []DiffLineDTO {
	out := make([]DiffLineDTO, len(lines))
	for i, l := range lines {
		out[i] = DiffLineDTO{
			Type:         diffTypeString(l.Type),
			Content:      l.Content,
			LeftLineNum:  l.LeftLineNum,
			RightLineNum: l.RightLineNum,
		}
	}
	return out
}

func toSideBySideDTOs(rows []differ.SideBySideRow) []SideBySideRowDTO {
	out := make([]SideBySideRowDTO, len(rows))
	for i, r := range rows {
		out[i] = SideBySideRowDTO{
			Type:         sbsTypeString(r.Type),
			LeftContent:  r.LeftContent,
			RightContent: r.RightContent,
			LeftLineNum:  r.LeftLineNum,
			RightLineNum: r.RightLineNum,
		}
	}
	return out
}

func diffTypeString(t differ.DiffType) string {
	switch t {
	case differ.DiffInsert:
		return "insert"
	case differ.DiffDelete:
		return "delete"
	}
	return "equal"
}

func sbsTypeString(t differ.SideBySideRowType) string {
	switch t {
	case differ.SBSInsert:
		return "insert"
	case differ.SBSDelete:
		return "delete"
	case differ.SBSModified:
		return "modified"
	}
	return "equal"
}

// ---- Merge ----

// SaveMerge recomputes the diff for relPath, applies the selected changes to
// the target side and saves the result over that side's file, keeping the
// previous version as "<file>.orig". The target must be a real file (not a
// git ref).
func (a *App) SaveMerge(req MergeSaveRequest) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.history != nil {
		return "", errHistory
	}
	comp, ok := a.allFiles[req.RelPath]
	if !ok || comp.Source != file.SourceBoth {
		return "", fmt.Errorf("cannot merge: file must exist on both sides")
	}
	if a.conflicts[req.RelPath].Whole {
		return "", fmt.Errorf("%s has no lines to merge: choose a side for the whole file", req.RelPath)
	}
	if req.Target != "left" && req.Target != "right" {
		return "", fmt.Errorf("invalid merge target: %s", req.Target)
	}
	targetPath := a.editablePath(comp, req.Target)
	if targetPath == "" {
		return "", fmt.Errorf("the %s side is a git revision, not a file on disk", req.Target)
	}

	// Selections are line numbers in the diff on screen, so a save must use that
	// diff. Working one out afresh could give lines different numbers.
	opened := a.findOpened(req.RelPath)
	if opened == nil || (req.Token != 0 && req.Token != opened.token) {
		return "", fmt.Errorf("%s is no longer open as shown, so nothing was saved. Select it and try again", req.RelPath)
	}
	diff := opened.diff

	selection := &merge.ChangeSelection{
		ApplyInsertions: make(map[int]bool, len(req.SelectedInsertions)),
		ApplyDeletions:  make(map[int]bool, len(req.SelectedDeletions)),
	}
	for _, i := range req.SelectedInsertions {
		selection.ApplyInsertions[i] = true
	}
	for _, i := range req.SelectedDeletions {
		selection.ApplyDeletions[i] = true
	}

	var result *merge.MergeResult
	if req.Target == "left" {
		result = a.merger.ApplyToLeft(diff, selection)
	} else {
		result = a.merger.ApplyToRight(diff, selection)
	}

	report, err := a.merges.SaveMerged(targetPath, result)
	if err != nil {
		return "", err
	}
	a.merges.Record(targetPath, &merge.Record{Report: report, Kind: merge.KindMerge, Applied: result.Applied, Skipped: result.Skipped})
	return fmt.Sprintf("Saved %s (%d change(s) applied, %d skipped); previous version in %s.",
		targetPath, result.Applied, result.Skipped, filepath.Base(report.Backup)) + issueSuffix(report), nil
}

// CheckTargetOnDisk compares one side's file with what this comparison loaded
// and returns "unchanged", "changed" or "missing".
func (a *App) CheckTargetOnDisk(relPath, target string) (string, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	comp, ok := a.allFiles[relPath]
	if !ok || comp.Source != file.SourceBoth {
		return "", fmt.Errorf("%s isn't on both sides", relPath)
	}
	path := a.editablePath(comp, target)
	if path == "" {
		return "", fmt.Errorf("the %s side is not a file on disk", target)
	}
	// Only a file that's been opened has text to compare with.
	opened := a.findOpened(relPath)
	if opened == nil {
		return "", fmt.Errorf("%s isn't open", relPath)
	}
	loaded := opened.right
	if target == "left" {
		loaded = opened.left
	}
	return merge.DiskState(path, loaded)
}

// ---- Merge status ----

func mergeStatusDTO(r *merge.Record) *MergeStatusDTO {
	return &MergeStatusDTO{
		State:   r.State(),
		Kind:    r.Kind,
		Target:  r.Target,
		Backup:  filepath.Base(r.Report.Backup),
		Applied: r.Applied,
		Skipped: r.Skipped,
		Issues:  r.Report.Issues,
	}
}

func issueSuffix(report *merge.SaveReport) string {
	if len(report.Issues) == 0 {
		return ""
	}
	return " Check: " + strings.Join(report.Issues, "; ") + "."
}

// mergeStatusFor returns the status of a comparison's saved sides, or nil.
func (a *App) mergeStatusFor(comp *file.FileComparison) *MergeStatusDTO {
	if a.history != nil {
		return nil
	}
	rec := a.merges.StatusOf(a.editablePath(comp, "left"), a.editablePath(comp, "right"))
	if rec == nil {
		return nil
	}
	return mergeStatusDTO(rec)
}

// isMergeBackup reports whether every file in comp is a backup from backups,
// so that saving a merge doesn't add a row to the file list.
func (a *App) isMergeBackup(comp *file.FileComparison, backups map[string]bool) bool {
	var paths []string
	if comp.LeftFile != nil {
		paths = append(paths, a.editablePath(comp, "left"))
	}
	if comp.RightFile != nil {
		paths = append(paths, a.editablePath(comp, "right"))
	}
	return merge.AllBackups(paths, backups)
}

// ---- Conflicts ----

var errMergetool = errors.New("not available while running as git's merge tool")

// IsMergetool reports whether git mergetool started the app, so that the page
// opens on the file to merge.
func (a *App) IsMergetool() bool { return a.mergetool != nil }

// exitCode is what the program should exit with: as a merge tool, 0 only if the
// file was saved with no conflicts left.
func (a *App) exitCode() int {
	if a.mergetool != nil && !a.merged.Load() {
		return 1
	}
	return 0
}

// ConflictRowDTO is one aligned line of a conflict's two sides. The spans mark
// the words that differ, and are empty where that wouldn't help.
type ConflictRowDTO struct {
	Ours        string        `json:"ours"`
	Theirs      string        `json:"theirs"`
	HasOurs     bool          `json:"hasOurs"`
	HasTheirs   bool          `json:"hasTheirs"`
	Same        bool          `json:"same"`
	OursSpans   []differ.Span `json:"oursSpans"`
	TheirsSpans []differ.Span `json:"theirsSpans"`
}

// ConflictBlockDTO is one conflict in a working-tree file.
type ConflictBlockDTO struct {
	StartLine   int              `json:"startLine"`
	OursLabel   string           `json:"oursLabel"`
	TheirsLabel string           `json:"theirsLabel"`
	Ours        []string         `json:"ours"`
	Theirs      []string         `json:"theirs"`
	HasBase     bool             `json:"hasBase"`
	Base        []string         `json:"base"`
	Rows        []ConflictRowDTO `json:"rows"`
	Before      []string         `json:"before"` // a few unchanged lines above, for context
	After       []string         `json:"after"`
}

// ConflictsDTO is a conflicted file. With Whole there are no blocks: the choice
// is a side for the whole file.
type ConflictsDTO struct {
	Hash      string             `json:"hash"` // pass back to SaveConflicts
	Kind      string             `json:"kind"`
	Whole     bool               `json:"whole"`
	Binary    bool               `json:"binary"`
	HasOurs   bool               `json:"hasOurs"` // whether that side has the file
	HasTheirs bool               `json:"hasTheirs"`
	Blocks    []ConflictBlockDTO `json:"blocks"`
}

// ConflictSaveRequest is the choices made on a conflicted file.
type ConflictSaveRequest struct {
	RelPath string `json:"relPath"`
	Hash    string `json:"hash"` // from the ConflictsDTO the choices were made on
	// Per block: "ours", "theirs", "both", "both-theirs-first", "custom", or "" to
	// leave it. Custom holds the text for "custom".
	Choices      []string `json:"choices"`
	Custom       []string `json:"custom"`
	MarkResolved bool     `json:"markResolved"`
	AllowMarkers bool     `json:"allowMarkers"` // the user said leftover markers are fine
}

// ConflictSaveResult says how a save went. Nothing was saved if Changed or
// MarkerLine is set.
type ConflictSaveResult struct {
	Message    string `json:"message"`
	Changed    bool   `json:"changed"`    // the file changed on disk: reload it
	MarkerLine int    `json:"markerLine"` // a line that still looks like a marker: ask first
	Finish     string `json:"finish"`     // set when that was the last conflict: what to do now
	Command    string `json:"command"`    // the command in Finish, if any
	Quit       bool   `json:"quit"`       // the merge tool is done
}

// conflictFile checks that relPath is conflicted, and returns its path on disk.
func (a *App) conflictFile(relPath string) (string, error) {
	if !a.gitMode || !a.conflicted(relPath) {
		return "", fmt.Errorf("%s has no merge conflicts", relPath)
	}
	return filepath.Join(a.gitRoot, relPath), nil
}

func (a *App) openConflicts(relPath string) (*gitload.Opened, error) {
	if a.mergetool != nil {
		return a.mergetool.Open()
	}
	return gitload.OpenUnmerged(a.gitRoot, relPath)
}

// displayLines drops the line endings that a CRLF file's lines still carry.
func displayLines(lines []string) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = strings.TrimSuffix(line, "\r")
	}
	return out
}

// GetConflicts parses the conflict markers in a conflicted working-tree file.
func (a *App) GetConflicts(relPath string) (*ConflictsDTO, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if _, err := a.conflictFile(relPath); err != nil {
		return nil, err
	}
	info := a.conflicts[relPath]
	dto := &ConflictsDTO{
		Kind: string(info.Kind), Whole: info.Whole, Binary: info.Binary,
		HasOurs: info.Kind.HasOurs(), HasTheirs: info.Kind.HasTheirs(),
		Blocks: []ConflictBlockDTO{},
	}
	if info.Whole {
		return dto, nil
	}
	opened, err := a.openConflicts(relPath)
	if err != nil {
		return nil, err
	}
	dto.Hash = merge.HashContent([]byte(opened.Text))
	for i, b := range opened.File.Blocks {
		before, after := opened.File.Context(i, 3)
		block := ConflictBlockDTO{
			StartLine: b.StartLine, OursLabel: b.OursLabel, TheirsLabel: b.TheirsLabel,
			Ours: displayLines(b.Ours), Theirs: displayLines(b.Theirs),
			HasBase: b.Base != nil, Base: displayLines(b.Base),
			Before: displayLines(before), After: displayLines(after),
		}
		for _, r := range b.Rows() {
			block.Rows = append(block.Rows, ConflictRowDTO(r))
		}
		dto.Blocks = append(dto.Blocks, block)
	}
	return dto, nil
}

// SaveConflicts writes the file with each block resolved as chosen. With
// MarkResolved, and no conflicts left, it also stages the file (git add). The
// file list should be reloaded afterwards.
func (a *App) SaveConflicts(req ConflictSaveRequest) (*ConflictSaveResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	path, err := a.conflictFile(req.RelPath)
	if err != nil {
		return nil, err
	}
	if a.conflicts[req.RelPath].Whole {
		return nil, fmt.Errorf("choose a side for the whole of %s", req.RelPath)
	}
	opened, err := a.openConflicts(req.RelPath)
	if err != nil {
		return nil, err
	}
	f := opened.File
	changed := &ConflictSaveResult{Changed: true, Message: req.RelPath + " changed on disk, so nothing was saved. It's been reloaded: check the choices and save again."}
	if merge.HashContent([]byte(opened.Text)) != req.Hash || len(req.Choices) != len(f.Blocks) {
		return changed, nil
	}
	choices := make([]conflict.Choice, len(req.Choices))
	for i, c := range req.Choices {
		choices[i] = conflict.ParseChoice(c)
		if choices[i] == conflict.Custom {
			if i >= len(req.Custom) {
				return nil, fmt.Errorf("no text for conflict %d", i+1)
			}
			f.Blocks[i].SetCustom(req.Custom[i])
		}
	}
	remaining := conflict.Remaining(len(f.Blocks), choices)
	if req.MarkResolved && remaining > 0 {
		return nil, fmt.Errorf("%d conflict(s) still unresolved", remaining)
	}
	content := f.Render(choices)
	if left := conflict.MarkerLines(content); req.MarkResolved && !req.AllowMarkers && len(left) > 0 {
		return &ConflictSaveResult{MarkerLine: left[0]}, nil
	}
	report, err := a.merges.SaveConflicts(path, opened.Text, content)
	if errors.Is(err, merge.ErrChangedOnDisk) {
		return changed, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to save %s: %w", req.RelPath, err)
	}
	res := &ConflictSaveResult{}
	switch {
	case req.MarkResolved && a.mergetool != nil: // git stages the file itself
		a.merged.Store(true)
		res.Quit = true
		res.Message = "Resolved " + req.RelPath + "."
	case req.MarkResolved:
		if err := git.MarkResolved(a.gitRoot, req.RelPath); err != nil {
			return nil, err
		}
		res.Message = fmt.Sprintf("Resolved %s and staged it (git add).", req.RelPath)
		a.setFinish(res)
	case remaining > 0:
		res.Message = fmt.Sprintf("Saved %s — %d conflict(s) left.", req.RelPath, remaining)
	default:
		res.Message = fmt.Sprintf("Saved %s — no conflicts left; mark it resolved to finish.", req.RelPath)
	}
	res.Message += issueSuffix(report)
	return res, nil
}

// ResolveWholeFile settles a whole-file conflict with one side ("ours" or
// "theirs"), deleting the file if that side did, and stages the result.
func (a *App) ResolveWholeFile(relPath, side string) (*ConflictSaveResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, err := a.conflictFile(relPath); err != nil {
		return nil, err
	}
	info := a.conflicts[relPath]
	if !info.Whole {
		return nil, fmt.Errorf("%s has conflicts to resolve one by one", relPath)
	}
	if err := git.TakeSide(a.gitRoot, relPath, info.Kind, side); err != nil {
		return nil, err
	}
	res := &ConflictSaveResult{Message: fmt.Sprintf("Kept %s for %s and staged it.", side, relPath)}
	if (side == "ours" && !info.Kind.HasOurs()) || (side == "theirs" && !info.Kind.HasTheirs()) {
		res.Message = fmt.Sprintf("Deleted %s and staged that.", relPath)
	}
	a.setFinish(res)
	return res, nil
}

// setFinish says how to finish the merge, if no conflicts are left.
func (a *App) setFinish(res *ConflictSaveResult) {
	if left, err := git.Unmerged(a.gitRoot); err != nil || len(left) > 0 {
		return
	}
	res.Finish = "All conflicts resolved."
	if res.Command = git.CurrentOperation(a.gitRoot).Continue; res.Command != "" {
		res.Finish += " To finish, run:"
	}
}

// ---- Copy ----

// CopyFiles copies the given unique (single-side) files to the other side's
// directory. target is "to-left" or "to-right". Not available in git mode,
// since the compared roots there are synthetic.
func (a *App) CopyFiles(relPaths []string, target string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.gitMode {
		return "", fmt.Errorf("copy is not available when comparing against git")
	}
	if a.leftFile == nil || a.rightFile == nil {
		return "", fmt.Errorf("no comparison loaded")
	}

	copied, skipped, errCount := 0, 0, 0
	var errs []string

	for _, relPath := range relPaths {
		comp, ok := a.allFiles[relPath]
		if !ok {
			skipped++
			continue
		}

		var srcFile *file.FileInfo
		var dstPath string

		if target == "to-right" && comp.Source == file.SourceLeft {
			srcFile = comp.LeftFile
			dstPath = filepath.Join(a.rightFile.Path, relPath)
		} else if target == "to-left" && comp.Source == file.SourceRight {
			srcFile = comp.RightFile
			dstPath = filepath.Join(a.leftFile.Path, relPath)
		} else {
			skipped++
			continue
		}

		if err := srcFile.CopyTo(dstPath); err != nil {
			errCount++
			errs = append(errs, fmt.Sprintf("%s: %v", relPath, err))
			continue
		}
		copied++
	}

	msg := fmt.Sprintf("Copied %d file(s), skipped %d", copied, skipped)
	if errCount > 0 {
		msg += fmt.Sprintf(", %d error(s): %s", errCount, strings.Join(errs, "; "))
	}
	return msg, nil
}

// ---- Path autocomplete ----

func (a *App) SuggestPaths(input string) []string {
	if len(input) == 0 {
		return nil
	}

	var searchDir, prefix string
	if strings.HasSuffix(input, "/") || strings.HasSuffix(input, "\\") {
		searchDir = input
		prefix = ""
	} else {
		searchDir = filepath.Dir(input)
		prefix = filepath.Base(input)
		if searchDir == "." && !strings.Contains(input, "/") && !strings.Contains(input, "\\") {
			searchDir = ""
		}
	}
	if searchDir == "" || searchDir == "." {
		searchDir = "."
	}

	entries, err := os.ReadDir(searchDir)
	if err != nil {
		return nil
	}

	var suggestions []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") && !strings.HasPrefix(prefix, ".") {
			continue
		}
		if prefix == "" || strings.HasPrefix(strings.ToLower(name), strings.ToLower(prefix)) {
			var suggestion string
			if searchDir == "." {
				suggestion = name
			} else {
				suggestion = filepath.Join(searchDir, name)
			}
			if entry.IsDir() {
				suggestion += string(filepath.Separator)
			}
			suggestions = append(suggestions, suggestion)
		}
	}

	sort.Strings(suggestions)

	const maxSuggestions = 8
	if len(suggestions) > maxSuggestions {
		suggestions = suggestions[:maxSuggestions]
	}
	return suggestions
}

// ---- External tools ----

type ToolInfo struct {
	DiffToolConfigured  bool `json:"diffToolConfigured"`
	MergeToolConfigured bool `json:"mergeToolConfigured"`
	CanDirDiff          bool `json:"canDirDiff"`
}

// Settings are the app's preferences, from the config file.
type Settings struct {
	AutoCollapsePaths  bool    `json:"autoCollapsePaths"`
	FontFamily         string  `json:"fontFamily"`
	FontScale          float64 `json:"fontScale"` // the interface's size, relative to its design
	DiffFontFamily     string  `json:"diffFontFamily"`
	DiffFontSize       float64 `json:"diffFontSize"`
	DefaultView        string  `json:"defaultView"`
	DefaultMergeTarget string  `json:"defaultMergeTarget"`
	ConfigPath         string  `json:"configPath"`
	ConfigError        string  `json:"configError"` // why the file couldn't be used
}

// GetSettings reads the config file. It's called when the settings are needed,
// so a change applies without restarting the app.
func (a *App) GetSettings() Settings {
	var s Settings
	s.ConfigPath, _ = config.Path()
	cfg, err := config.Load()
	if err != nil {
		s.ConfigError = err.Error()
	}
	s.AutoCollapsePaths = cfg.GUI.AutoCollapsePaths
	s.FontFamily = cfg.GUI.FontFamily
	s.FontScale = cfg.GUI.FontSize / config.DefaultFontSize
	s.DiffFontFamily = cfg.GUI.DiffFontFamily
	s.DiffFontSize = cfg.GUI.DiffFontSize
	s.DefaultView = cfg.View.DefaultView
	s.DefaultMergeTarget = cfg.View.DefaultMergeTarget
	return s
}

// GetVersion returns the build version, shown in the help dialog.
func (a *App) GetVersion() string {
	return version
}

// GetToolInfo reports which external tools are available, so the UI can
// explain what's missing instead of failing on click.
func (a *App) GetToolInfo() ToolInfo {
	return ToolInfo{
		DiffToolConfigured:  external.HasDiffTool(true),
		MergeToolConfigured: external.HasMergeTool(true),
		CanDirDiff:          external.CanDirDiff(true),
	}
}

// editablePath returns the on-disk path for one side of a comparison, or ""
// when that side is missing or isn't a real file (a git ref, or the working
// tree path when comparing ref to ref).
func (a *App) editablePath(comp *file.FileComparison, side string) string {
	var f *file.FileInfo
	if side == "left" {
		f = comp.LeftFile
	} else {
		f = comp.RightFile
	}
	if f == nil || strings.HasPrefix(f.Path, "git:") {
		return ""
	}
	if a.gitMode && (side == "left" || a.rightRef != "") {
		return ""
	}
	return f.Path
}

// startDetached runs cmd without waiting for it, reaping it in the background.
// GUI mode only launches GUI tools, so any console of their own (git, cmd,
// sh wrappers on Windows) is hidden.
func startDetached(cmd *exec.Cmd) error {
	proc.HideConsole(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to launch %s: %w", cmd.Args[0], err)
	}
	go cmd.Wait() //nolint:errcheck
	return nil
}

// OpenInEditor opens one side ("left" | "right") of relPath in the user's
// editor, at line when > 0.
func (a *App) OpenInEditor(relPath, side string, line int) error {
	a.mu.RLock()
	defer a.mu.RUnlock()
	comp, ok := a.allFiles[relPath]
	if !ok {
		return fmt.Errorf("file not found: %s", relPath)
	}
	path := a.editablePath(comp, side)
	if path == "" {
		return fmt.Errorf("the %s side isn't a file on disk", side)
	}
	cfg, _ := config.Load() // read each time, so a change needs no restart
	cmd, err := external.ConfiguredEditorCommand(cfg.Tools.Editor, path, line, true)
	if err != nil {
		return err
	}
	return startDetached(cmd)
}

// OpenInDiffTool shows relPath in the external diff tool. In files mode the
// files are passed directly, so they don't need to be in a git repository.
func (a *App) OpenInDiffTool(relPath string) error {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.mergetool != nil {
		return errMergetool
	}
	comp, ok := a.allFiles[relPath]
	if !ok {
		return fmt.Errorf("file not found: %s", relPath)
	}
	req := external.DiffRequest{}
	if a.history != nil {
		left, right, oldPath, newPath, err := a.history.Refs(relPath)
		if err != nil {
			return err
		}
		req = external.DiffRequest{GitRoot: a.gitRoot, LeftRef: left, RightRef: right, OldRelPath: oldPath, RelPath: newPath}
	} else if a.gitMode {
		req.GitRoot = a.gitRoot
		req.LeftRef = a.leftRef
		req.RightRef = a.rightRef
		req.RelPath = relPath
	} else {
		if comp.LeftFile != nil {
			req.LeftPath = comp.LeftFile.Path
		}
		if comp.RightFile != nil {
			req.RightPath = comp.RightFile.Path
		}
	}
	cmd, err := external.DiffToolCommand(req, true)
	if err != nil {
		return err
	}
	return startDetached(cmd)
}

// OpenDirsInDiffTool opens both compared directories in the diff tool.
func (a *App) OpenDirsInDiffTool() error {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.gitMode || a.leftFile == nil || a.rightFile == nil || !a.leftFile.IsDir || !a.rightFile.IsDir {
		return fmt.Errorf("only available when comparing two directories")
	}
	cmd, err := external.DirDiffCommand(a.leftFile.Path, a.rightFile.Path, true)
	if err != nil {
		return err
	}
	return startDetached(cmd)
}

// ResolveConflict runs git mergetool on a conflicted file. It returns once
// the tool has launched; when it exits a "conflict-resolved" event is sent
// so the frontend can reload.
func (a *App) ResolveConflict(relPath string) error {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.mergetool != nil {
		return errMergetool
	}
	if !a.gitMode || !a.conflicted(relPath) {
		return fmt.Errorf("%s has no merge conflicts", relPath)
	}
	cmd, err := external.MergeToolCommand(a.gitRoot, relPath, true)
	if err != nil {
		return err
	}
	proc.HideConsole(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to launch git mergetool: %w", err)
	}
	go func() {
		err := cmd.Wait()
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		application.Get().Event.Emit(conflictResolvedEvent, []string{relPath, msg})
	}()
	return nil
}
