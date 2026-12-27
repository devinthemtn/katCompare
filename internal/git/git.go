package git

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"katcompare/internal/proc"
)

// FindRoot returns the absolute path of the git repository root,
// or an error if git is missing or the current directory is not inside a repo.
func FindRoot() (string, error) {
	out, err := proc.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", rootError(err, "not inside a git repository")
	}
	return strings.TrimSpace(string(out)), nil
}

// rootError explains why git couldn't find a repository: notInRepo, unless git
// gave another reason, such as not trusting the folder's owner.
func rootError(err error, notInRepo string) error {
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("git is not installed")
	}
	if msg := firstErrorLine(err); msg != "" && !strings.HasPrefix(msg, "not a git repository") {
		return fmt.Errorf("git: %s", msg)
	}
	return errors.New(notInRepo)
}

// firstErrorLine is the first line a failed git command wrote to stderr, or "".
func firstErrorLine(err error) string {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return ""
	}
	msg := strings.TrimSpace(string(exitErr.Stderr))
	return strings.TrimPrefix(strings.SplitN(msg, "\n", 2)[0], "fatal: ")
}

// MarkResolved stages path (relative to root) with git add, which marks its
// merge conflict as resolved.
func MarkResolved(root, path string) error {
	out, err := proc.Command("git", "-C", root, "add", "--", path).CombinedOutput()
	if err != nil {
		return fmt.Errorf("git add failed: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// FileStatus describes a single file in a diff.
type FileStatus struct {
	Path       string
	Status     byte // 'M' modified, 'A' added, 'D' deleted, 'R' renamed
	Conflicted bool // unmerged: has conflicts from a merge/rebase in progress
	Kind       Kind // how it conflicts, when Conflicted
}

// ChangedFiles returns files that differ between leftRef and the target.
// If rightRef is empty the target is the working tree (staged + unstaged changes).
// If rightRef is non-empty the target is that git ref.
func ChangedFiles(root, leftRef, rightRef string) ([]FileStatus, error) {
	args := []string{"-C", root, "diff", "--name-status", "-z", leftRef}
	if rightRef != "" {
		args = append(args, rightRef)
	}
	out, err := proc.Command("git", args...).Output()
	if err != nil {
		return nil, fmt.Errorf("git diff failed: %w", err)
	}

	var staged []byte
	if rightRef == "" {
		// Also include files that are staged but not yet in a commit vs leftRef
		staged, _ = proc.Command("git", "-C", root, "diff", "--cached", "--name-status", "-z", leftRef).Output()
	}

	seen := make(map[string]bool)
	var files []FileStatus
	for _, chunk := range [][]byte{out, staged} {
		for _, fs := range parseNameStatus(string(chunk)) {
			if !seen[fs.Path] {
				seen[fs.Path] = true
				files = append(files, fs)
			}
		}
	}

	if rightRef == "" {
		// Mark files with merge conflicts; they only exist in the working tree.
		unmerged, _ := Unmerged(root)
		for i := range files {
			if kind, ok := unmerged[files[i].Path]; ok {
				files[i].Conflicted, files[i].Kind = true, kind
				delete(unmerged, files[i].Path)
			}
		}
		for path, kind := range unmerged {
			files = append(files, FileStatus{Path: path, Status: 'M', Conflicted: true, Kind: kind})
		}
	}

	return files, nil
}

// parseNameStatus reads git diff --name-status -z: a status, then a path, or
// two paths for a rename or copy, of which the second is the new one. Without
// -z, git quotes names that aren't plain ASCII.
func parseNameStatus(out string) []FileStatus {
	var files []FileStatus
	fields := strings.Split(out, "\x00")
	for i := 0; i+1 < len(fields) && fields[i] != ""; i += 2 {
		status := fields[i][0]
		if status == 'R' || status == 'C' {
			i++
			if i+1 >= len(fields) {
				break
			}
		}
		if status == 'R' || status == 'U' {
			status = 'M' // treat rename/unmerged as modified for display purposes
		}
		files = append(files, FileStatus{Path: fields[i+1], Status: status})
	}
	return files
}

// FileAtRef returns the content of path at the given git ref.
// Returns an error if the file does not exist at that ref.
func FileAtRef(root, ref, path string) (string, error) {
	out, err := proc.Command("git", "-C", root, "show", fmt.Sprintf("%s:%s", ref, path)).Output()
	if err != nil {
		return "", fmt.Errorf("%s not found at %s", path, ref)
	}
	return string(out), nil
}

// ReadWorkingTreeFile reads the file from disk at root/path.
func ReadWorkingTreeFile(root, path string) (string, error) {
	data, err := os.ReadFile(root + "/" + path)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// RefOption is one choice in a ref picker.
type RefOption struct {
	Ref   string // value passed to git; "" means the working tree
	Label string // text shown to the user
	Group string // "Common", "Branches", "Remote branches", "Tags" or "Commits"
}

// Ref picker groups, in display order.
const (
	GroupCommon   = "Common"
	GroupBranches = "Branches"
	GroupRemotes  = "Remote branches"
	GroupTags     = "Tags"
	GroupCommits  = "Commits"
)

// maxRefsPerGroup caps tags and commits so the picker stays usable on large repos.
const maxRefsPerGroup = 30

// ListRefs returns the refs worth offering in a picker: common relative refs
// (plus the working tree when includeWorkingTree is set), local and remote
// branches by most recent commit, recent tags and recent commits on HEAD.
func ListRefs(root string, includeWorkingTree bool) ([]RefOption, error) {
	if _, err := proc.Command("git", "-C", root, "rev-parse", "--verify", "-q", "HEAD").Output(); err != nil {
		return nil, fmt.Errorf("repository has no commits yet")
	}

	var refs []RefOption
	add := func(group, ref, label string) {
		refs = append(refs, RefOption{Ref: ref, Label: label, Group: group})
	}

	if includeWorkingTree {
		add(GroupCommon, "", "working tree (uncommitted changes)")
	}
	add(GroupCommon, "HEAD", "HEAD (last commit)")
	for i := 1; i <= 3; i++ {
		ref := fmt.Sprintf("HEAD~%d", i)
		if refExists(root, ref) {
			add(GroupCommon, ref, fmt.Sprintf("%s (%d commit%s back)", ref, i, plural(i)))
		}
	}
	if refExists(root, "@{upstream}") {
		add(GroupCommon, "@{upstream}", "@{upstream} (tracking branch)")
	}
	if refExists(root, "MERGE_HEAD") {
		add(GroupCommon, "MERGE_HEAD", "MERGE_HEAD (branch being merged)")
	}

	current := gitLines(root, "branch", "--show-current")
	for _, b := range gitLines(root, "for-each-ref", "--sort=-committerdate",
		"--format=%(refname:short)", "refs/heads") {
		label := b
		if len(current) > 0 && b == current[0] {
			label += " (current)"
		}
		add(GroupBranches, b, label)
	}
	for _, b := range gitLines(root, "for-each-ref", "--sort=-committerdate",
		"--format=%(refname:short)", "refs/remotes") {
		// Skip symbolic "origin/HEAD" entries (shown as just "origin")
		if !strings.Contains(b, "/") || strings.HasSuffix(b, "/HEAD") {
			continue
		}
		add(GroupRemotes, b, b)
	}
	for i, t := range gitLines(root, "for-each-ref", "--sort=-creatordate",
		"--format=%(refname:short)", "refs/tags") {
		if i >= maxRefsPerGroup {
			break
		}
		add(GroupTags, t, t)
	}
	for _, line := range gitLines(root, "log", fmt.Sprintf("-n%d", maxRefsPerGroup),
		"--format=%h%x09%s%x09%cr") {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		add(GroupCommits, parts[0], fmt.Sprintf("%s  %s (%s)", parts[0], parts[1], parts[2]))
	}

	return refs, nil
}

// refExists reports whether ref resolves to a commit.
func refExists(root, ref string) bool {
	return proc.Command("git", "-C", root, "rev-parse", "--verify", "-q", ref+"^{commit}").Run() == nil
}

// gitLines runs git in root and returns its non-empty output lines,
// or nil if the command fails.
func gitLines(root string, args ...string) []string {
	out, err := proc.Command("git", append([]string{"-C", root}, args...)...).Output()
	if err != nil {
		return nil
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// WithPaths adds paths that statuses doesn't list, as modified. It keeps the
// row of a file saved this session once git no longer lists it, so a merge
// that removes a file's last difference doesn't remove its row.
func WithPaths(statuses []FileStatus, paths []string) []FileStatus {
	listed := make(map[string]bool, len(statuses))
	for _, fs := range statuses {
		listed[fs.Path] = true
	}
	for _, path := range paths {
		if !listed[path] {
			statuses = append(statuses, FileStatus{Path: path, Status: 'M'})
		}
	}
	return statuses
}
