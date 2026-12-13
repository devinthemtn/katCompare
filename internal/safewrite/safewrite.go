// Package safewrite writes over files that belong to the user without risking
// what was there: backups never replace another file, and a replaced file is
// never left half-written.
package safewrite

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
)

// maxBackups is how many backup names Backup tries before giving up.
const maxBackups = 100

// BackupName is the name Backup tries for path's nth backup: path.orig first,
// then path.1.orig, path.2.orig and so on, so each still ends in .orig.
func BackupName(path string, n int) string {
	if n == 0 {
		return path + ".orig"
	}
	return path + "." + strconv.Itoa(n) + ".orig"
}

// Backup keeps data, the current content of path, in a backup file and returns
// its path. It uses the first of BackupName's names that's free, or that
// already holds exactly data. A file that holds anything else is never
// replaced: it may be an earlier backup, or a file of the user's.
func Backup(path string, data []byte, perm fs.FileMode) (string, error) {
	for n := 0; n < maxBackups; n++ {
		name := BackupName(path, n)
		existing, err := os.ReadFile(name)
		if err == nil {
			if bytes.Equal(existing, data) {
				return name, nil
			}
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) {
			continue // a folder, or unreadable: not ours to use
		}
		err = writeNew(name, data, perm)
		if errors.Is(err, fs.ErrExist) {
			continue // created since it was checked
		}
		if err != nil {
			return "", err
		}
		return name, nil
	}
	return "", fmt.Errorf("no free backup name for %s: %s to %s are all taken",
		path, filepath.Base(BackupName(path, 0)), filepath.Base(BackupName(path, maxBackups-1)))
}

// writeNew creates path with data, failing with fs.ErrExist if it's there.
func writeNew(path string, data []byte, perm fs.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path) //nolint:errcheck // don't leave half a backup behind
	}
	return err
}

// CreateNew creates path with data and the given permissions exactly (not
// reduced by the umask). It fails with fs.ErrExist rather than replace a file
// that's already there, and leaves nothing behind if writing fails.
func CreateNew(path string, data []byte, perm fs.FileMode) error {
	if err := writeNew(path, data, perm); err != nil {
		return err
	}
	return os.Chmod(path, perm)
}

// Replace writes data over the file at path with the given permissions. It
// writes a temporary file beside it and renames that into place, so a crash or
// a full disk leaves the old file whole rather than truncated. A symlink is
// followed, so the link stays a link. Where the rename isn't possible (no
// right to create files in the folder, or Windows refusing because another
// program has the file open) it writes the file in place instead.
func Replace(path string, data []byte, perm fs.FileMode) error {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	if err := replaceByRename(path, data, perm); err == nil {
		return nil
	}
	return os.WriteFile(path, data, perm)
}

func replaceByRename(path string, data []byte, perm fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".katcmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(name, perm)
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		os.Remove(name) //nolint:errcheck // the temporary file isn't wanted either way
	}
	return err
}
