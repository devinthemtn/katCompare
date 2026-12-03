package merge

import (
	"bytes"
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

	var report *SaveReport
	if prev != nil && prev.Kind == KindConflicts && backupExists(prev.Report.Backup) {
		report, err = overwrite(path, prev.Report.Backup, content)
	} else {
		report, err = saveChecked(path, old, content)
	}
	if err != nil {
		return nil, err
	}
	t.Record(path, &Record{Report: report, Kind: KindConflicts})
	return report, nil
}

func backupExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// overwrite saves content over path, leaving backup as it is, and reads it back.
func overwrite(path, backup, content string) (*SaveReport, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(content), info.Mode().Perm()); err != nil {
		return nil, fmt.Errorf("failed to save %s: %w", path, err)
	}
	report := &SaveReport{Backup: backup, Hash: HashContent([]byte(content))}
	if saved, err := os.ReadFile(path); err != nil {
		report.Issues = append(report.Issues, fmt.Sprintf("the saved file could not be read back: %v", err))
	} else {
		report.Hash = HashContent(saved)
		if !bytes.Equal(saved, []byte(content)) {
			report.Issues = append(report.Issues, "the saved file doesn't match the merge result")
		}
	}
	report.Issues = append(report.Issues, markerIssues(content)...)
	return report, nil
}

func markerIssues(content string) []string {
	lines := conflict.MarkerLines(content)
	if len(lines) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("%d conflict marker line(s) remain, first at line %d", len(lines), lines[0])}
}
