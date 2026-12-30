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

// maxKeptBytes is how much text from git a comparison keeps in memory, so that
// opening a file is instant. Files past it are read from git again when opened.
var maxKeptBytes = 16 << 20

// loader reads the files of one comparison.
type loader struct {
	root  string
	batch *git.Batch
	kept  int                                       // bytes of text kept so far
	again map[*file.FileInfo]func() (string, error) // read the current file's git sides again
}

// Load lists the files in statuses with both their sides. rightRef "" is the
// working tree, whose files are read from disk as they're opened. Binary files
// are left out, as in a folder comparison, unless they're conflicted: those
// always have a row, since the merge can't finish without them. same is as for
// file.Identical, which can then tell which files are identical without reading
// them again.
func Load(root, leftRef, rightRef string, statuses []git.FileStatus, same func(left, right string) bool) Files {
	l := &loader{root: root, batch: git.NewBatch(root), again: make(map[*file.FileInfo]func() (string, error))}
	defer l.batch.Close()

	out := Files{All: make(map[string]*file.FileComparison), Conflicts: make(map[string]Conflict)}
	for _, fs := range statuses {
		clear(l.again) // or it would hold on to the text of files left out
		comp := &file.FileComparison{RelativePath: fs.Path}
		if fs.Status != 'A' || fs.Conflicted {
			comp.LeftFile = l.atRef(leftRef, fs.Path, fmt.Sprintf("git:%s:%s", leftRef, fs.Path))
		}
		onDisk := filepath.Join(root, fs.Path)
		if rightRef != "" {
			if fs.Status != 'D' {
				comp.RightFile = l.atRef(rightRef, fs.Path, onDisk)
			}
		} else if fs.Status != 'D' || fs.Conflicted {
			if fi, err := file.Open(onDisk); err == nil {
				comp.RightFile = fi
			}
		}

		if fs.Conflicted {
			if comp.LeftFile == nil {
				comp.LeftFile = l.anyStage(leftRef, fs.Path, comp.RightFile != nil)
			}
		} else if (fs.Status != 'A' && comp.LeftFile == nil) || (fs.Status != 'D' && comp.RightFile == nil) {
			continue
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

		binary := comp.HasBinarySide()
		if binary && !fs.Conflicted {
			continue
		}
		if fs.Conflicted {
			c := Conflict{Kind: fs.Kind, Whole: fs.Kind != git.BothModified && fs.Kind != git.BothAdded}
			if binary {
				c.Whole, c.Binary = true, true
				comp.LeftFile, comp.RightFile = placeholder(comp.LeftFile), placeholder(comp.RightFile)
			}
			// A symlink or submodule has no lines to merge either.
			if info, err := os.Lstat(onDisk); err != nil || !info.Mode().IsRegular() {
				c.Whole = true
			}
			out.Conflicts[fs.Path] = c
		}
		comp.FindIdentical(same)
		l.trim(comp.LeftFile)
		l.trim(comp.RightFile)
		out.All[fs.Path] = comp
	}
	return out
}

// atRef returns the file at ref with its text, or nil if it isn't there. shownAs
// is the path to give it.
func (l *loader) atRef(ref, path, shownAs string) *file.FileInfo {
	text, again, ok := l.batch.File(ref, path)
	if !ok {
		return nil
	}
	fi := &file.FileInfo{Path: shownAs, Name: filepath.Base(path), Content: text, Size: int64(len(text))}
	l.again[fi] = again
	return fi
}

// trim drops the text of a file from git once enough is being kept.
func (l *loader) trim(fi *file.FileInfo) {
	again := l.again[fi]
	if again == nil {
		return
	}
	if l.kept+len(fi.Content) > maxKeptBytes {
		fi.Release(again)
		return
	}
	l.kept += len(fi.Content)
}

// placeholder stands in for one side of a conflicted binary file.
func placeholder(fi *file.FileInfo) *file.FileInfo {
	if fi == nil {
		return nil
	}
	return &file.FileInfo{Path: fi.Path, Name: fi.Name, Size: fi.Size, Content: binaryPlaceholder}
}

// anyStage finds something to show on the left for a conflicted file that the
// left ref doesn't have. A file that's still in the working tree needs nothing.
func (l *loader) anyStage(leftRef, path string, hasRight bool) *file.FileInfo {
	stages := []int{2}
	if !hasRight {
		stages = []int{2, 3, 1}
	}
	for _, stage := range stages {
		if fi := l.atRef(fmt.Sprintf(":%d", stage), path, fmt.Sprintf("git:%s:%s", leftRef, path)); fi != nil {
			return fi
		}
	}
	return nil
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
