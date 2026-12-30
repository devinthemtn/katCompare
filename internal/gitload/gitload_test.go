package gitload

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"katcompare/internal/differ"
	"katcompare/internal/file"
	"katcompare/internal/git"
)

// testTime is a file time that can't be the one a file was loaded with.
var testTime = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

// gitFails runs a git command that stops on a conflict.
func (r repo) gitFails(args ...string) {
	r.t.Helper()
	if err := exec.Command("git", append([]string{"-C", r.dir}, args...)...).Run(); err == nil {
		r.t.Fatalf("git %v should have stopped", args)
	}
}

func (r repo) load(leftRef, rightRef string, opts differ.Options) Files {
	r.t.Helper()
	statuses, err := git.ChangedFiles(r.dir, leftRef, rightRef)
	if err != nil {
		r.t.Fatal(err)
	}
	return Load(r.dir, leftRef, rightRef, statuses, opts.SameFunc())
}

// Whether text is kept or read from git again, a comparison looks the same.
func TestLoadIsTheSameWithNothingKept(t *testing.T) {
	r := newRepo(t)
	r.write("changed.go", "old\n")
	r.write("spaces.go", "a b\n")
	r.write("gone.go", "gone\n")
	r.write("pic.dat", "\x00old")
	r.commit("first")
	r.write("changed.go", "new\n")
	r.write("spaces.go", "a  b\n")
	os.Remove(filepath.Join(r.dir, "gone.go"))
	r.write("pic.dat", "\x00new")
	r.write("dir/added.go", "added\n")
	r.git("add", "-A")

	old := maxKeptBytes
	defer func() { maxKeptBytes = old }()
	check := func(rightRef string) {
		t.Helper()
		files := r.load("HEAD", rightRef, differ.Options{IgnoreWhitespace: differ.WhitespaceAll})
		if rightRef != "" {
			files = r.load("HEAD~1", rightRef, differ.Options{IgnoreWhitespace: differ.WhitespaceAll})
		}
		want := map[string][2]string{
			"changed.go": {"old\n", "new\n"}, "spaces.go": {"a b\n", "a  b\n"},
			"gone.go": {"gone\n", "-"}, "dir/added.go": {"-", "added\n"},
		}
		if len(files.All) != len(want) {
			t.Errorf("listed %d files, want %d", len(files.All), len(want))
		}
		for name, sides := range want {
			c := files.All[name]
			if c == nil {
				t.Errorf("%s isn't listed", name)
			} else if l, r := text(t, c.LeftFile), text(t, c.RightFile); l != sides[0] || r != sides[1] {
				t.Errorf("%s = %q, %q, want %q", name, l, r, sides)
			}
		}
		same := differ.Options{IgnoreWhitespace: differ.WhitespaceAll}.SameFunc()
		if got := file.Identical(files.All, same); len(got) != 1 || !got["spaces.go"] {
			t.Errorf("identical = %v, want spaces.go", got)
		}
		if fetched := files.All["changed.go"].LeftFile.Fetched(); fetched != (maxKeptBytes == 0) {
			t.Errorf("fetched = %v with %d bytes kept", fetched, maxKeptBytes)
		}
	}
	for _, kept := range []int{old, 0} {
		maxKeptBytes = kept
		check("")
	}
	r.commit("second")
	for _, kept := range []int{old, 0} {
		maxKeptBytes = kept
		check("HEAD")
	}
}

// Which files are identical is found while loading, but an edit since counts.
func TestIdenticalNoticesAnEditAfterLoading(t *testing.T) {
	r := newRepo(t)
	r.write("f.go", "one\n")
	r.commit("first")
	r.write("f.go", "two\n")
	old := maxKeptBytes
	maxKeptBytes = 0
	defer func() { maxKeptBytes = old }()
	files := r.load("HEAD", "", differ.Options{})
	if file.Identical(files.All, nil)["f.go"] {
		t.Error("a changed file is identical")
	}
	r.write("f.go", "one\n")
	os.Chtimes(filepath.Join(r.dir, "f.go"), testTime, testTime) //nolint:errcheck
	if !file.Identical(files.All, nil)["f.go"] {
		t.Error("still counted as different after changing it back")
	}
}

func TestLoadConflictedBinary(t *testing.T) {
	r := newRepo(t)
	r.write("pic.dat", "\x00base")
	r.commit("base")
	r.git("checkout", "-qb", "other")
	r.write("pic.dat", "\x00theirs")
	r.commit("theirs")
	r.git("checkout", "-q", "main")
	r.write("pic.dat", "\x00ours")
	r.commit("ours")
	r.gitFails("merge", "-q", "other")

	files := r.load("HEAD", "", differ.Options{})
	c := files.All["pic.dat"]
	if c == nil || !files.Conflicts["pic.dat"].Binary || !files.Conflicts["pic.dat"].Whole {
		t.Fatalf("pic.dat = %+v, %+v", c, files.Conflicts)
	}
	if l, r := text(t, c.LeftFile), text(t, c.RightFile); l != binaryPlaceholder || r != binaryPlaceholder {
		t.Errorf("shown as %q, %q", l, r)
	}
}

func TestLoadKeepsMemoryWithinItsLimit(t *testing.T) {
	r := newRepo(t)
	const files, size = 40, 256 << 10 // 10 MB a side
	fill := func(line string) {
		for i := 0; i < files; i++ {
			r.write("f"+strings.Repeat("x", i)+".go", strings.Repeat(line, size/len(line)))
		}
	}
	fill("before\n")
	r.commit("first")
	fill("after!\n")
	old := maxKeptBytes
	maxKeptBytes = 1 << 20
	defer func() { maxKeptBytes = old }()

	heap := func() int64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	before := heap()
	loaded := r.load("HEAD", "", differ.Options{})
	held := heap() - before
	if len(loaded.All) != files {
		t.Fatalf("listed %d files", len(loaded.All))
	}
	if held > 2<<20 {
		t.Errorf("holding %d KB, with a limit of %d KB", held>>10, maxKeptBytes>>10)
	}
	runtime.KeepAlive(loaded)
}
