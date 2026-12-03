// Package gitload builds the list of files for a comparison of two git states.
package gitload

import (
	"fmt"
	"os"
	"path/filepath"

	"katcompare/internal/conflict"
	"katcompare/internal/file"
	"katcompare/internal/git"
)

// Conflict describes an unmerged file.
type Conflict struct {
	Kind git.Kind
	// Whole means the choice is about the whole file, as there are no conflict
	// markers to work through: one side deleted it, or it's binary.
	Whole  bool
	Binary bool
}

// Files is what a comparison shows.
type Files struct {
	All       map[string]*file.FileComparison
	Conflicts map[string]Conflict
}

// binaryPlaceholder stands in for a conflicted binary file's content.
const binaryPlaceholder = "(binary file)"

// Load reads both sides of each file in statuses. rightRef "" is the working
// tree. Binary files are left out, as in a folder comparison, unless they're
// conflicted: those always have a row, since the merge can't finish without them.
func Load(root, leftRef, rightRef string, statuses []git.FileStatus) Files {
	var leftPaths, rightPaths []string
	for _, fs := range statuses {
		if fs.Status != 'A' || fs.Conflicted {
			leftPaths = append(leftPaths, fs.Path)
		}
		if fs.Status != 'D' {
			rightPaths = append(rightPaths, fs.Path)
		}
	}
	left := git.FilesAtRef(root, leftRef, leftPaths)
	var right map[string]string
	if rightRef != "" {
		right = git.FilesAtRef(root, rightRef, rightPaths)
	}

	out := Files{All: make(map[string]*file.FileComparison), Conflicts: make(map[string]Conflict)}
	for _, fs := range statuses {
		leftText, hasLeft := left[fs.Path]
		var rightText string
		hasRight := false
		if rightRef != "" {
			rightText, hasRight = right[fs.Path]
		} else if fs.Status != 'D' || fs.Conflicted {
			text, err := git.ReadWorkingTreeFile(root, fs.Path)
			rightText, hasRight = text, err == nil
		}

		comp := &file.FileComparison{RelativePath: fs.Path}
		if fs.Conflicted {
			if !hasLeft {
				leftText, hasLeft = anyStage(root, fs.Path, hasRight)
			}
		} else if (fs.Status != 'A' && !hasLeft) || (fs.Status != 'D' && !hasRight) {
			continue
		}
		if hasLeft && (fs.Status != 'A' || fs.Conflicted) {
			comp.LeftFile = &file.FileInfo{
				Path:    fmt.Sprintf("git:%s:%s", leftRef, fs.Path),
				Name:    filepath.Base(fs.Path),
				Content: leftText,
				Size:    int64(len(leftText)),
			}
		}
		if hasRight {
			comp.RightFile = &file.FileInfo{
				Path:    filepath.Join(root, fs.Path),
				Name:    filepath.Base(fs.Path),
				Content: rightText,
				Size:    int64(len(rightText)),
			}
		}
		switch {
		case comp.LeftFile == nil && comp.RightFile == nil:
			continue
		case comp.RightFile == nil:
			comp.Source = file.SourceLeft
		case comp.LeftFile == nil:
			comp.Source = file.SourceRight
		default:
			comp.Source = file.SourceBoth
		}

		if !fs.Conflicted {
			if !comp.HasBinarySide() {
				out.All[fs.Path] = comp
			}
			continue
		}
		c := Conflict{Kind: fs.Kind, Whole: fs.Kind != git.BothModified && fs.Kind != git.BothAdded}
		if comp.HasBinarySide() {
			c.Whole, c.Binary = true, true
			for _, fi := range []*file.FileInfo{comp.LeftFile, comp.RightFile} {
				if fi != nil {
					fi.Content = binaryPlaceholder
				}
			}
		}
		// A symlink or submodule has no lines to merge either.
		if info, err := os.Lstat(filepath.Join(root, fs.Path)); err != nil || !info.Mode().IsRegular() {
			c.Whole = true
		}
		out.All[fs.Path] = comp
		out.Conflicts[fs.Path] = c
	}
	return out
}

// anyStage finds something to show on the left for a conflicted file that the
// left ref doesn't have. A file that's still in the working tree needs nothing.
func anyStage(root, path string, hasRight bool) (string, bool) {
	stages := []int{2}
	if !hasRight {
		stages = []int{2, 3, 1}
	}
	for _, stage := range stages {
		if text, err := git.Stage(root, stage, path); err == nil {
			return text, true
		}
	}
	return "", false
}

// Opened is a conflicted file as read, with its conflicts.
type Opened struct {
	Text string // what was on disk, to notice later edits
	File *conflict.File
}

// Open reads the conflicts in the file at path. base and ours fetch those
// versions of the whole file, and are used to show the common ancestor of a
// conflict whose markers don't include it.
func Open(path string, base, ours func() (string, error)) (*Opened, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	o := &Opened{Text: string(content), File: conflict.Parse(string(content))}
	for _, b := range o.File.Blocks {
		if b.Base != nil {
			continue
		}
		baseText, err := base()
		if err != nil {
			break // no ancestor, as when both sides added the file
		}
		if oursText, err := ours(); err == nil {
			conflict.AttachBase(o.File, baseText, oursText)
		}
		break
	}
	return o, nil
}

// OpenUnmerged is Open for an unmerged file of a repository.
func OpenUnmerged(root, path string) (*Opened, error) {
	stage := func(n int) func() (string, error) {
		return func() (string, error) { return git.Stage(root, n, path) }
	}
	return Open(filepath.Join(root, path), stage(1), stage(2))
}

// Mergetool is a file git mergetool asks to have merged.
type Mergetool struct {
	Base, Local, Remote, Merged string
}

// NewMergetool takes the arguments after --mergetool: BASE LOCAL REMOTE MERGED.
// BASE may be empty or missing, when there's no common ancestor.
func NewMergetool(args []string) (*Mergetool, error) {
	if len(args) != 4 || args[3] == "" {
		return nil, fmt.Errorf("--mergetool needs BASE LOCAL REMOTE MERGED")
	}
	abs := func(path string) string {
		if path == "" {
			return ""
		}
		if a, err := filepath.Abs(path); err == nil {
			return a
		}
		return path
	}
	t := &Mergetool{abs(args[0]), abs(args[1]), abs(args[2]), abs(args[3])}
	info, err := os.Stat(t.Merged)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s isn't a file", t.Merged)
	}
	fi := t.comparison()
	if fi.HasBinarySide() {
		return nil, fmt.Errorf("%s is binary, so there are no lines to merge", t.Merged)
	}
	return t, nil
}

// Dir and Name are where the merged file is.
func (t *Mergetool) Dir() string  { return filepath.Dir(t.Merged) }
func (t *Mergetool) Name() string { return filepath.Base(t.Merged) }

// Open reads the conflicts in the merged file.
func (t *Mergetool) Open() (*Opened, error) {
	read := func(path string) func() (string, error) {
		return func() (string, error) {
			data, err := os.ReadFile(path)
			if err == nil && len(data) == 0 {
				err = fmt.Errorf("%s is empty", path)
			}
			return string(data), err
		}
	}
	return Open(t.Merged, read(t.Base), read(t.Local))
}

// comparison is ours against the merged file. Ours is a temporary file, so its
// path is written as a git revision's, which nothing offers to edit.
func (t *Mergetool) comparison() *file.FileComparison {
	ours, _ := os.ReadFile(t.Local)
	merged, _ := os.ReadFile(t.Merged)
	return &file.FileComparison{
		RelativePath: t.Name(),
		LeftFile:     &file.FileInfo{Path: "git:ours:" + t.Name(), Name: t.Name(), Content: string(ours), Size: int64(len(ours))},
		RightFile:    &file.FileInfo{Path: t.Merged, Name: t.Name(), Content: string(merged), Size: int64(len(merged))},
		Source:       file.SourceBoth,
	}
}

// Files is what to show for it.
func (t *Mergetool) Files() Files {
	return Files{
		All:       map[string]*file.FileComparison{t.Name(): t.comparison()},
		Conflicts: map[string]Conflict{t.Name(): {Kind: git.BothModified}},
	}
}
