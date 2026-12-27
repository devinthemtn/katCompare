package gitload

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"

	"katcompare/internal/file"
	"katcompare/internal/git"
)

// WorkingKey is the key of the row for uncommitted changes. Other rows' keys are
// commit hashes, which it can't be mistaken for.
const WorkingKey = "working"

// MaxVersions is how many of a file's latest versions a history lists.
const MaxVersions = 1000

// HistoryTarget says which file to show the history of, and from where. Ref ""
// is HEAD with the working tree on top.
type HistoryTarget struct {
	Root string `json:"root"`
	Path string `json:"path"` // slash-separated, from Root
	Ref  string `json:"ref"`
}

// TargetForFiles returns the target for a file on disk: the first of paths that
// has a history. When none does, the error is about the first.
func TargetForFiles(ctx context.Context, paths ...string) (HistoryTarget, error) {
	var first error
	for _, name := range paths {
		root, rel, err := git.Locate(name)
		if err == nil {
			if git.HasHistory(ctx, root, "HEAD", rel) || git.RenamedFrom(ctx, root, rel) != "" {
				return HistoryTarget{Root: root, Path: rel}, nil
			}
			if ctx.Err() != nil {
				return HistoryTarget{}, ctx.Err()
			}
			err = noHistory(rel)
		}
		if first == nil {
			first = err
		}
	}
	if first == nil {
		first = errors.New("this file isn't on disk, so it has no history to show")
	}
	return HistoryTarget{}, first
}

// TargetForRefs returns the target for a file of a git comparison. rightRef "" is
// the working tree. A file that the right side never had uses the left's history.
func TargetForRefs(ctx context.Context, root, leftRef, rightRef, relPath string) HistoryTarget {
	t := HistoryTarget{Root: root, Path: relPath, Ref: rightRef}
	from := rightRef
	if from == "" {
		from = "HEAD"
	}
	switch {
	case git.HasHistory(ctx, root, from, relPath):
	case rightRef == "" && git.RenamedFrom(ctx, root, relPath) != "":
	case git.HasHistory(ctx, root, leftRef, relPath):
		t.Ref = leftRef
	}
	return t
}

func noHistory(name string) error {
	return fmt.Errorf("git has no commits of a file named %s, so there's no history to show", name)
}

// History is the versions of one file.
type History struct {
	Target HistoryTarget
	// AgainstWorking compares each version with the file on disk, instead of with
	// the version before it.
	AgainstWorking bool
	Rows           []HistoryRow // newest first
	More           bool         // there are older versions than those listed
	All            map[string]*file.FileComparison

	index map[string]int
}

// HistoryRow is one version, or the uncommitted changes.
type HistoryRow struct {
	Key string
	git.Version
}

// Working reports whether the row is the uncommitted changes.
func (r HistoryRow) Working() bool { return r.Key == WorkingKey }

// Title is what a list or heading calls the row.
func (r HistoryRow) Title() string {
	if r.Working() {
		return r.Subject
	}
	return r.Short + " " + r.Subject
}

// Matches reports whether the row contains query, which is in lower case.
func (r HistoryRow) Matches(query string) bool {
	for _, s := range []string{r.Subject, r.Author, r.Date, r.Hash} {
		if strings.Contains(strings.ToLower(s), query) {
			return true
		}
	}
	return false
}

// LoadHistory lists the versions of a file. Their text is read when it's asked for.
func LoadHistory(ctx context.Context, t HistoryTarget, againstWorking bool) (*History, error) {
	ref, name := t.Ref, t.Path
	inHead, renamed := false, ""
	if ref == "" {
		ref = "HEAD"
		if inHead = git.ExistsAt(ctx, t.Root, ref, t.Path); !inHead {
			// Renamed, but not committed: the commits have the old name.
			if renamed = git.RenamedFrom(ctx, t.Root, t.Path); renamed != "" {
				name = renamed
			}
		}
	}
	versions, more, err := git.FileHistory(ctx, t.Root, ref, name, MaxVersions)
	if err != nil {
		return nil, err
	}
	if len(versions) == 0 {
		return nil, noHistory(t.Path)
	}
	h := &History{Target: t, More: more}
	if t.Ref == "" && git.DiffersFromHead(ctx, t.Root, t.Path) {
		status := byte('M')
		// Not from the newest commit's status: it can be from a merged branch.
		if renamed != "" {
			status = 'R'
		} else if !inHead {
			status = 'A'
		} else if _, err := os.Lstat(h.diskPath()); notOnDisk(err) {
			status = 'D'
		}
		h.Rows = append(h.Rows, HistoryRow{WorkingKey, git.Version{Subject: "Uncommitted changes", Status: status, Path: t.Path, OldPath: renamed}})
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, v := range versions {
		h.Rows = append(h.Rows, HistoryRow{v.Hash, v})
	}
	// One check up front, so a binary file says so instead of opening a list of
	// versions with nothing to show.
	newest := versions[0]
	if newest.Status != 'D' {
		if _, err := h.committed(newest.Hash, newest.Path).Text(); errors.Is(err, file.ErrBinary) {
			return nil, fmt.Errorf("%s is binary, so there are no lines to show", t.Path)
		}
	}
	return h.Against(againstWorking), nil
}

// Against returns the same versions compared with the file on disk, or with the
// version before each.
func (h *History) Against(working bool) *History {
	out := &History{Target: h.Target, AgainstWorking: working, Rows: h.Rows, More: h.More,
		All: make(map[string]*file.FileComparison, len(h.Rows)), index: make(map[string]int, len(h.Rows))}
	onDisk := out.onDisk()
	for i, r := range out.Rows {
		out.index[r.Key] = i
		comp := &file.FileComparison{RelativePath: r.Key}
		switch {
		case r.Working():
			if r.Status != 'A' {
				comp.LeftFile = out.checkedOut("HEAD", r.oldPath())
			}
			comp.RightFile = onDisk
		case working:
			if r.Status != 'D' {
				comp.LeftFile = out.checkedOut(r.Hash, r.Path)
			}
			comp.RightFile = onDisk
		default:
			if r.Status != 'A' && r.Parent != "" {
				comp.LeftFile = out.committed(r.Parent, r.oldPath())
			}
			if r.Status != 'D' {
				comp.RightFile = out.committed(r.Hash, r.Path)
			}
		}
		switch {
		case comp.RightFile == nil && comp.LeftFile != nil:
			comp.Source = file.SourceLeft
		case comp.LeftFile == nil && comp.RightFile != nil:
			comp.Source = file.SourceRight
		default:
			comp.Source = file.SourceBoth
		}
		out.All[r.Key] = comp
	}
	return out
}

// Row returns the row with a key.
func (h *History) Row(key string) (HistoryRow, bool) {
	i, ok := h.index[key]
	if !ok {
		return HistoryRow{}, false
	}
	return h.Rows[i], true
}

// Refs says how git describes the comparison of the row with a key: two refs, of
// which right "" is the working tree, and the file's name on each side.
func (h *History) Refs(key string) (left, right, oldPath, newPath string, err error) {
	r, ok := h.Row(key)
	switch {
	case !ok:
		return "", "", "", "", fmt.Errorf("that version is no longer listed")
	case r.Working():
		return "HEAD", "", r.oldPath(), r.Path, nil
	case h.AgainstWorking:
		return r.Hash, "", r.Path, h.Target.Path, nil
	}
	left = r.Parent
	if left == "" {
		if left, err = git.EmptyTree(h.Target.Root); err != nil {
			return "", "", "", "", err
		}
	}
	return left, r.Hash, r.oldPath(), r.Path, nil
}

func (r HistoryRow) oldPath() string {
	if r.OldPath != "" {
		return r.OldPath
	}
	return r.Path
}

// committed is the file as it was in a commit. Its path is written as a git
// revision's, which nothing offers to edit.
func (h *History) committed(ref, name string) *file.FileInfo {
	return revision(ref, name, func() (string, error) { return git.FileAtRef(h.Target.Root, ref, name) })
}

// checkedOut is committed, to compare with the file on disk: its line endings are
// those git would have written there, so that converting them isn't a change.
func (h *History) checkedOut(ref, name string) *file.FileInfo {
	return revision(ref, name, func() (string, error) {
		text, err := git.FileAsCheckedOut(h.Target.Root, ref, name)
		if err != nil || !strings.Contains(text, "\r\n") {
			return text, err
		}
		// Editors can leave LF where git would write CRLF. Then the text as
		// committed is what lines up.
		if disk, err := os.ReadFile(h.diskPath()); err == nil && !strings.Contains(string(disk), "\r\n") {
			return git.FileAtRef(h.Target.Root, ref, name)
		}
		return text, nil
	})
}

func revision(ref, name string, read func() (string, error)) *file.FileInfo {
	if len(ref) >= 40 {
		ref = ref[:10]
	}
	return file.NewLazy("git:"+ref+":"+name, path.Base(name), read)
}

func (h *History) diskPath() string {
	return filepath.Join(h.Target.Root, filepath.FromSlash(h.Target.Path))
}

// notOnDisk reports whether err means there's no such file, which is also so when
// what was its folder is now a file.
func notOnDisk(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// onDisk is the file in the working tree, or nil if it isn't there. When it can't
// be shown, that's reported by the versions compared with it and no others.
func (h *History) onDisk() *file.FileInfo {
	name := h.diskPath()
	info, err := file.New().LoadPath(name)
	switch {
	case notOnDisk(err), err == nil && info.IsDir:
		return nil
	case err == nil && info.Size > 0 && !info.IsTextFile():
		err = fmt.Errorf("the working copy can't be compared: %w", file.ErrBinary)
	}
	if err != nil {
		return file.NewLazy(name, filepath.Base(name), func() (string, error) { return "", err })
	}
	return info
}
