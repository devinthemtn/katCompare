package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"katcompare/internal/proc"
)

// Version is one commit that changed a file.
type Version struct {
	Hash    string
	Short   string
	Parent  string // the first parent, or "" for a commit without one
	Author  string
	Date    string // YYYY-MM-DD
	Subject string
	Status  byte   // 'M' modified, 'A' added, 'D' deleted, 'R' renamed, 'C' copied
	Path    string // the file's name in this commit
	OldPath string // its name before, when that's different
}

// historyFormat starts each commit with a record separator, so that it can't be
// taken for the status that follows it, and splits its fields with unit separators.
const historyFormat = "%x1e%H%x1f%h%x1f%P%x1f%an%x1f%ad%x1f%s"

// FileHistory returns the commits reachable from ref that changed path, newest
// first and following renames, and whether there are more than limit. As in git
// log --follow, a change made only while resolving a merge isn't listed.
func FileHistory(ctx context.Context, root, ref, path string, limit int) (versions []Version, more bool, err error) {
	out, err := proc.CommandContext(ctx, "git", "--literal-pathspecs", "-C", root, "-c", "log.showRoot=true",
		"log", "--follow", "-M", "--name-status", "-z", "--no-show-signature", "--no-color",
		"--date=short", "--format="+historyFormat, fmt.Sprintf("-n%d", limit+1), ref, "--", path).Output()
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	if err != nil {
		if msg := firstErrorLine(err); msg != "" {
			return nil, false, fmt.Errorf("git log failed: %s", msg)
		}
		return nil, false, fmt.Errorf("git log failed: %w", err)
	}
	versions, commits := parseHistory(string(out), path)
	if commits > limit {
		return versions[:min(len(versions), limit)], true, nil
	}
	return versions, false, nil
}

// parseHistory reads git log --name-status -z in historyFormat: a header, then
// statuses with their one or two paths, each ending in a NUL. A path that was a
// folder in some commits matches the files in it, so only the entries for path
// itself, under the names it's had, are kept. commits counts every one read.
func parseHistory(out, path string) (versions []Version, commits int) {
	fields := strings.Split(out, "\x00")
	var commit Version
	found := true // whether this commit's entry was seen
	for i := 0; i < len(fields); i++ {
		field := strings.TrimLeft(fields[i], "\n")
		if header, ok := strings.CutPrefix(field, "\x1e"); ok {
			parts := strings.SplitN(header, "\x1f", 6)
			found = len(parts) < 6
			if !found {
				commit = Version{Hash: parts[0], Short: parts[1], Author: parts[3], Date: parts[4], Subject: parts[5]}
				commit.Parent, _, _ = strings.Cut(parts[2], " ")
				commits++
			}
			continue
		}
		if field == "" || i+1 >= len(fields) {
			continue
		}
		v := commit
		v.Status = field[0]
		i++
		v.Path = fields[i]
		switch v.Status {
		case 'R', 'C':
			if i+1 >= len(fields) {
				return versions, commits
			}
			i++
			v.OldPath, v.Path = v.Path, fields[i]
		case 'A', 'D':
		default:
			v.Status = 'M'
		}
		if found || v.Path != path {
			continue
		}
		found = true
		versions = append(versions, v)
		if v.OldPath != "" {
			path = v.OldPath
		}
	}
	return versions, commits
}

// HasHistory reports whether any commit reachable from ref changed path.
func HasHistory(ctx context.Context, root, ref, path string) bool {
	out, err := proc.CommandContext(ctx, "git", "--literal-pathspecs", "-C", root, "log", "-n1", "--no-show-signature", "--format=%H", ref, "--", path).Output()
	return err == nil && strings.TrimSpace(string(out)) != ""
}

// ExistsAt reports whether path is there at ref.
func ExistsAt(ctx context.Context, root, ref, path string) bool {
	return proc.CommandContext(ctx, "git", "-C", root, "cat-file", "-e", ref+":"+path).Run() == nil
}

// RenamedFrom returns the name path has in HEAD, when it was renamed since and
// that isn't committed yet, or "". Git only sees a rename once it's staged.
func RenamedFrom(ctx context.Context, root, path string) string {
	out, err := proc.CommandContext(ctx, "git", "-C", root, "diff", "--no-ext-diff", "-M", "--diff-filter=R", "--name-status", "-z", "HEAD").Output()
	if err != nil {
		return ""
	}
	fields := strings.Split(string(out), "\x00")
	for i := 0; i+2 < len(fields); i += 3 {
		if fields[i+2] == path {
			return fields[i+1]
		}
	}
	return ""
}

// DiffersFromHead reports whether path in the working tree isn't as in HEAD, by
// git's own comparison, which knows about line ending conversion.
func DiffersFromHead(ctx context.Context, root, path string) bool {
	err := proc.CommandContext(ctx, "git", "--literal-pathspecs", "-C", root, "diff", "--no-ext-diff", "--quiet", "HEAD", "--", path).Run()
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && exitErr.ExitCode() == 1
}

// FileAsCheckedOut returns path at ref as git would write it to the working tree,
// with line endings converted as configured.
func FileAsCheckedOut(root, ref, path string) (string, error) {
	out, err := proc.Command("git", "-C", root, "cat-file", "--filters", ref+":"+path).Output()
	if err != nil {
		return FileAtRef(root, ref, path) // for example, a filter that isn't installed
	}
	return string(out), nil
}

// Locate returns the root of the repository that holds the file at name, and the
// file's slash-separated path from there. The file needn't exist any more, and
// neither does its folder.
func Locate(name string) (root, rel string, err error) {
	abs, err := filepath.Abs(name)
	if err != nil {
		return "", "", err
	}
	if info, err := os.Stat(abs); err == nil && info.IsDir() {
		return "", "", fmt.Errorf("%s is a folder, not a file", name)
	}
	dir, rest := filepath.Dir(abs), filepath.Base(abs)
	for {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir, rest = parent, filepath.Join(filepath.Base(dir), rest)
	}
	out, err := proc.Command("git", "-C", dir, "rev-parse", "--show-toplevel", "--show-prefix").Output()
	notInRepo := name + " isn't in a git repository"
	if err != nil {
		return "", "", rootError(err, notInRepo)
	}
	lines := strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n")
	if len(lines) < 2 || lines[0] == "" { // as inside .git
		return "", "", errors.New(notInRepo)
	}
	return lines[0], path.Join(lines[1], filepath.ToSlash(rest)), nil
}

// EmptyTree returns the id of a tree with no files, to compare a commit that has
// no parent against.
func EmptyTree(root string) (string, error) {
	cmd := proc.Command("git", "-C", root, "hash-object", "-t", "tree", "--stdin")
	cmd.Stdin = strings.NewReader("")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git hash-object failed: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}
