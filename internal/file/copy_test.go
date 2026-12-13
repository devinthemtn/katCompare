package file

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCopyTo(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "run.sh"), []byte("#!/bin/sh\n"), 0755); err != nil {
		t.Fatal(err)
	}
	root, err := New().LoadPath(src)
	if err != nil {
		t.Fatal(err)
	}
	fi := root.Children[0]

	to := filepath.Join(dst, "sub", "run.sh")
	if err := fi.CopyTo(to); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(to)
	if err != nil || string(got) != "#!/bin/sh\n" {
		t.Fatalf("copy = %q, %v", got, err)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(to); info.Mode().Perm() != 0755 {
			t.Errorf("mode = %v, want the source's 0755", info.Mode().Perm())
		}
	}

	// A file already at the destination is never replaced.
	if err := os.WriteFile(to, []byte("someone's edits\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := fi.CopyTo(to); !errors.Is(err, ErrDestinationExists) {
		t.Errorf("copy over an existing file = %v, want ErrDestinationExists", err)
	}
	if got, _ := os.ReadFile(to); string(got) != "someone's edits\n" {
		t.Errorf("the existing file was replaced: %q", got)
	}
}

func TestCopyToFromMemory(t *testing.T) {
	fi := &FileInfo{Path: "git:HEAD:f.txt", Name: "f.txt", Content: "from git\n"}
	to := filepath.Join(t.TempDir(), "f.txt")
	if err := fi.CopyTo(to); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(to); string(got) != "from git\n" {
		t.Errorf("copy = %q", got)
	}
}
