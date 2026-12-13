package merge

import (
	"errors"
	"fmt"
	"os"

	"katcompare/internal/conflict"
)

// ErrChangedOnDisk means a file isn't as it was when it was loaded, so a save
// would have replaced someone else's edits.
var ErrChangedOnDisk = errors.New("the file changed on disk")

// SaveConflicts saves content over path and records it, as SaveVerified does,
// but only if path still holds loaded. If content is what's there already,
// nothing is written. The backup is the version before the first of this
// session's saves, so that it keeps every conflict.
func (t *Tracker) SaveConflicts(path, loaded, content string) (*SaveReport, error) {
	old, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if string(old) != loaded {
		return nil, ErrChangedOnDisk
	}
	prev := t.StatusOf(path)
	if content == loaded {
		if prev != nil {
			return prev.Report, nil
		}
		return &SaveReport{Hash: HashContent(old), Issues: markerIssues(content)}, nil
	}

	report, err := saveChecked(path, old, content, t.sessionBackup(path))
	if err != nil {
		return nil, err
	}
	t.Record(path, &Record{Report: report, Kind: KindConflicts})
	return report, nil
}

// sessionBackup returns the backup of this session's last save to path, when
// the file is still as that save left it, or "". A later save keeps it, as it
// holds the version from before any of this session's saves.
func (t *Tracker) sessionBackup(path string) string {
	if prev := t.StatusOf(path); prev != nil {
		return prev.Report.Backup
	}
	return ""
}

func backupExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func markerIssues(content string) []string {
	lines := conflict.MarkerLines(content)
	if len(lines) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("%d conflict marker line(s) remain, first at line %d", len(lines), lines[0])}
}
