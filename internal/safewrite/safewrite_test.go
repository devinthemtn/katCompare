package safewrite

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestBackupName(t *testing.T) {
	for n, want := range []string{"f.txt.orig", "f.txt.1.orig", "f.txt.2.orig"} {
		if got := BackupName("f.txt", n); got != want {
			t.Errorf("BackupName(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")

	got, err := Backup(path, []byte("v1"), 0600)
	if err != nil || got != path+".orig" || read(t, got) != "v1" {
		t.Fatalf("first backup = %q, %v", got, err)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(got); info.Mode().Perm() != 0600 {
			t.Errorf("backup mode = %v, want 0600", info.Mode().Perm())
		}
	}

	// The same content again reuses the backup that holds it.
	if again, err := Backup(path, []byte("v1"), 0644); err != nil || again != got {
		t.Errorf("same content = %q, %v; want %q reused", again, err, got)
	}

	// Different content never replaces it.
	second, err := Backup(path, []byte("v2"), 0644)
	if err != nil || second != BackupName(path, 1) || read(t, second) != "v2" {
		t.Errorf("second backup = %q, %v", second, err)
	}
	if read(t, got) != "v1" {
		t.Errorf("the first backup was replaced: %q", read(t, got))
	}
}

func TestBackupLeavesTheUsersFilesAlone(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	write(t, path+".orig", "the user's own file")
	if err := os.Mkdir(BackupName(path, 1), 0755); err != nil {
		t.Fatal(err)
	}

	got, err := Backup(path, []byte("old"), 0644)
	if err != nil || got != BackupName(path, 2) || read(t, got) != "old" {
		t.Errorf("backup = %q, %v; want %q", got, err, BackupName(path, 2))
	}
	if read(t, path+".orig") != "the user's own file" {
		t.Error("an existing .orig file was replaced")
	}
}

func TestBackupGivesUp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	for n := 0; n < maxBackups; n++ {
		write(t, BackupName(path, n), "taken")
	}
	if got, err := Backup(path, []byte("old"), 0644); err == nil {
		t.Errorf("backup with every name taken = %q, want an error", got)
	}
}

func TestReplace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	write(t, path, "a much longer old version")

	if err := Replace(path, []byte("new"), 0640); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path); got != "new" {
		t.Errorf("content = %q", got)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(path); info.Mode().Perm() != 0640 {
			t.Errorf("mode = %v, want 0640", info.Mode().Perm())
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("files left in the folder: %v", entries)
	}
}

func TestReplaceKeepsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	link := filepath.Join(dir, "link.txt")
	write(t, target, "old")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("can't make symlinks here: %v", err)
	}

	if err := Replace(link, []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("the link was replaced by a file: %v, %v", info, err)
	}
	if got := read(t, target); got != "new" {
		t.Errorf("target = %q", got)
	}
}

func TestReplaceWithoutRightsToTheFolder(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs folder permissions that apply")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "f.txt")
	write(t, path, "old")
	if err := os.Chmod(dir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0755) }) //nolint:errcheck

	// No temporary file can be made beside it, so it's written in place.
	if err := Replace(path, []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path); got != "new" {
		t.Errorf("content = %q", got)
	}
}

func TestCreateNew(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.sh")

	if err := CreateNew(path, []byte("#!/bin/sh\n"), 0775); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		// Exactly as asked, whatever the umask.
		if info, _ := os.Stat(path); info.Mode().Perm() != 0775 {
			t.Errorf("mode = %v, want 0775", info.Mode().Perm())
		}
	}

	err := CreateNew(path, []byte("other"), 0644)
	if !errors.Is(err, fs.ErrExist) {
		t.Errorf("second create = %v, want fs.ErrExist", err)
	}
	if got := read(t, path); got != "#!/bin/sh\n" {
		t.Errorf("an existing file was replaced: %q", got)
	}
}
