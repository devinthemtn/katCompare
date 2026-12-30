package git

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"katcompare/internal/proc"
	"katcompare/internal/safewrite"
)

// Kind is how two branches disagree about an unmerged file. Only the first two
// leave conflict markers in it; for the rest the choice is about the whole file.
type Kind string

const (
	BothModified  Kind = "both modified"
	BothAdded     Kind = "both added"
	DeletedByUs   Kind = "deleted by us"
	DeletedByThem Kind = "deleted by them"
	AddedByUs     Kind = "added by us"
	AddedByThem   Kind = "added by them"
	BothDeleted   Kind = "both deleted"
)

// HasOurs and HasTheirs report whether that side still has the file.
func (k Kind) HasOurs() bool {
	return k == BothModified || k == BothAdded || k == DeletedByThem || k == AddedByUs
}

func (k Kind) HasTheirs() bool {
	return k == BothModified || k == BothAdded || k == DeletedByUs || k == AddedByThem
}

// kindOf works out the kind from which index stages a path has: 1 is the common
// ancestor, 2 ours and 3 theirs.
func kindOf(stages [4]bool) Kind {
	base, ours, theirs := stages[1], stages[2], stages[3]
	switch {
	case ours && theirs && base:
		return BothModified
	case ours && theirs:
		return BothAdded
	case base && ours:
		return DeletedByThem
	case base && theirs:
		return DeletedByUs
	case ours:
		return AddedByUs
	case theirs:
		return AddedByThem
	}
	return BothDeleted
}

// Unmerged returns the unmerged paths in the index and how each conflicts.
func Unmerged(root string) (map[string]Kind, error) {
	out, err := proc.Command("git", "-C", root, "ls-files", "-u", "-z").Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-files failed: %w", err)
	}
	stages := make(map[string][4]bool)
	// Each entry is "<mode> <object> <stage>\t<path>".
	for _, entry := range strings.Split(string(out), "\x00") {
		info, path, ok := strings.Cut(entry, "\t")
		fields := strings.Fields(info)
		if !ok || len(fields) != 3 {
			continue
		}
		n, err := strconv.Atoi(fields[2])
		if err != nil || n < 1 || n > 3 {
			continue
		}
		s := stages[path]
		s[n] = true
		stages[path] = s
	}
	kinds := make(map[string]Kind, len(stages))
	for path, s := range stages {
		kinds[path] = kindOf(s)
	}
	return kinds, nil
}

// TakeSide resolves a whole-file conflict with one side's version ("ours" or
// "theirs") and stages the result. If that side deleted the file, so does this.
// A file in the working tree is first copied to <file>.orig, or the next free
// backup name if that holds something else.
func TakeSide(root, path string, kind Kind, side string) error {
	has := kind.HasOurs()
	if side == "theirs" {
		has = kind.HasTheirs()
	} else if side != "ours" {
		return fmt.Errorf("unknown side %q", side)
	}

	full := filepath.Join(root, filepath.FromSlash(path))
	info, err := os.Lstat(full)
	if err == nil && info.Mode().IsRegular() {
		old, err := os.ReadFile(full)
		if err != nil {
			return err
		}
		if _, err := safewrite.Backup(full, old, info.Mode().Perm()); err != nil {
			return fmt.Errorf("failed to write backup: %w", err)
		}
	}

	run := func(args ...string) error {
		out, err := proc.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("git %s failed: %s", strings.Join(args, " "), strings.TrimSpace(string(out)))
		}
		return nil
	}
	if !has {
		return run("rm", "-q", "-f", "--", path)
	}
	// Windows git's autocrlf would give a WSL repository's file CRLF endings,
	// which git inside WSL then sees as a change to every line.
	var opts []string
	if isWSLPath(root) {
		opts = []string{"-c", "core.autocrlf=false"}
	}
	if err := run(append(opts, "checkout", "--"+side, "--", path)...); err != nil {
		return err
	}
	return MarkResolved(root, path)
}

// Operation is the git command that stopped on conflicts.
type Operation struct {
	Name     string // "merge", "rebase", "am", "cherry-pick", "revert", or "" for none
	Continue string // the command that finishes it once everything is resolved
	// What ours and theirs mean during it. In a rebase they're the other way
	// round from what most people expect.
	Ours, Theirs string
}

// CurrentOperation works out which operation is in progress.
func CurrentOperation(root string) Operation {
	names := []string{"rebase-merge", "rebase-apply/applying", "rebase-apply", "CHERRY_PICK_HEAD", "REVERT_HEAD", "MERGE_HEAD"}
	args := []string{"-C", root, "rev-parse"}
	for _, name := range names {
		args = append(args, "--git-path", name)
	}
	out, _ := proc.Command("git", args...).Output()
	paths := strings.Split(strings.TrimRight(string(out), "\r\n"), "\n")
	exists := func(i int) bool {
		if i >= len(paths) || paths[i] == "" {
			return false
		}
		path := strings.TrimSuffix(paths[i], "\r")
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		_, err := os.Stat(path)
		return err == nil
	}
	// A rebase can leave the other files behind while it's stopped, so it's first.
	switch {
	case exists(1):
		return Operation{"am", "git am --continue", "current branch", "patch being applied"}
	case exists(0), exists(2):
		return Operation{"rebase", "git rebase --continue", "branch being rebased onto", "your commit being replayed"}
	case exists(3):
		return Operation{"cherry-pick", "git cherry-pick --continue", "current branch", "commit being picked"}
	case exists(4):
		return Operation{"revert", "git revert --continue", "current branch", "undoing the commit"}
	case exists(5):
		return Operation{"merge", "git merge --continue", "current branch", "branch being merged in"}
	}
	// For example git stash pop, which has nothing to continue.
	return Operation{Ours: "current branch", Theirs: "incoming changes"}
}

// Stage returns path's content at an index stage: 1 the common ancestor, 2 ours,
// 3 theirs.
func Stage(root string, stage int, path string) (string, error) {
	return FileAtRef(root, fmt.Sprintf(":%d", stage), path)
}

// Batch reads objects through one git process, where FileAtRef starts one for
// each. It holds a single object at a time. It isn't safe for concurrent use.
type Batch struct {
	root string
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  *bufio.Reader
	err  error // why it can't be used any more
}

// NewBatch starts git in root. Close it when done. If git can't start, every
// file is reported as missing.
func NewBatch(root string) *Batch {
	b := &Batch{root: root, cmd: proc.Command("git", "-C", root, "cat-file", "--batch")}
	var out io.ReadCloser
	if b.in, b.err = b.cmd.StdinPipe(); b.err != nil {
		return b
	}
	if out, b.err = b.cmd.StdoutPipe(); b.err != nil {
		return b
	}
	b.out = bufio.NewReader(out)
	b.err = b.cmd.Start()
	return b
}

// Close stops git.
func (b *Batch) Close() {
	if b.cmd.Process == nil {
		return
	}
	b.in.Close()
	b.cmd.Wait() //nolint:errcheck // anything that went wrong has shown up in File
}

// File returns the content of path at ref, and a function that reads the same
// content again later, even if ref has moved by then. ok is false if ref has no
// such file.
func (b *Batch) File(ref, path string) (content string, again func() (string, error), ok bool) {
	root := b.root
	if strings.Contains(path, "\n") { // would be read as two requests
		again = func() (string, error) { return FileAtRef(root, ref, path) }
		content, err := again()
		return content, again, err == nil
	}
	if b.err != nil {
		return "", nil, false
	}
	if _, b.err = fmt.Fprintf(b.in, "%s:%s\n", ref, path); b.err != nil {
		return "", nil, false
	}
	content, id, err := readBatchEntry(b.out)
	b.err = err
	if err != nil || id == "" {
		return "", nil, false
	}
	return content, func() (string, error) {
		out, err := proc.Command("git", "-C", root, "cat-file", "blob", id).Output()
		if err != nil {
			return "", fmt.Errorf("git can't read %s at %s: %w", path, ref, err)
		}
		return string(out), nil
	}, true
}

// readBatchEntry reads one answer of git cat-file --batch: a header line
// "<object> <type> <size>" with the content after it, or "<name> missing". It
// returns the content and the object's id, which is "" if it isn't a file.
func readBatchEntry(r *bufio.Reader) (content, id string, err error) {
	header, err := r.ReadString('\n')
	if err != nil {
		return "", "", err
	}
	fields := strings.Fields(header)
	if len(fields) < 3 || strings.HasSuffix(strings.TrimSpace(header), " missing") {
		return "", "", nil
	}
	size, err := strconv.Atoi(fields[len(fields)-1])
	if err != nil {
		return "", "", err
	}
	// A Builder sized in advance holds the content once, where converting a byte
	// slice holds it twice.
	var text strings.Builder
	text.Grow(size)
	if _, err := io.CopyN(&text, r, int64(size)); err != nil {
		return "", "", err
	}
	if _, err := r.Discard(1); err != nil { // the newline after the content
		return "", "", err
	}
	if fields[1] != "blob" {
		return "", "", nil
	}
	return text.String(), fields[0], nil
}
