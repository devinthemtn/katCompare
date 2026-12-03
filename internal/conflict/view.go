package conflict

import (
	"strings"

	"katcompare/internal/differ"
)

// Row is one aligned line of a block's two sides. The spans mark which words
// differ, and are nil where that wouldn't help.
type Row struct {
	Ours, Theirs           string
	HasOurs, HasTheirs     bool
	Same                   bool
	OursSpans, TheirsSpans []differ.Span
}

// Rows lines up the block's two sides. Between lines they share, the first line
// of one side goes beside the first of the other, and so on.
func (b *Block) Rows() []Row {
	lines := differ.New().CompareStrings("", "", Text(b.Ours), Text(b.Theirs)).Lines
	var rows []Row
	var ours, theirs []string
	flush := func() {
		for i := 0; i < len(ours) || i < len(theirs); i++ {
			var r Row
			if i < len(ours) {
				r.Ours, r.HasOurs = ours[i], true
			}
			if i < len(theirs) {
				r.Theirs, r.HasTheirs = theirs[i], true
			}
			if r.HasOurs && r.HasTheirs {
				r.OursSpans, r.TheirsSpans = differ.Words(r.Ours, r.Theirs)
			}
			rows = append(rows, r)
		}
		ours, theirs = nil, nil
	}
	for _, l := range lines {
		switch l.Type {
		case differ.DiffDelete:
			ours = append(ours, l.Content)
		case differ.DiffInsert:
			theirs = append(theirs, l.Content)
		default:
			flush()
			rows = append(rows, Row{Ours: l.Content, Theirs: l.Content, HasOurs: true, HasTheirs: true, Same: true})
		}
	}
	flush()
	return rows
}

// plainLines splits content into lines without their line endings.
func plainLines(content string) []string {
	if content == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	return lines
}

// find returns where needle is in lines, if it's there exactly once.
func find(lines, needle []string) (int, bool) {
	at, count := 0, 0
	for i := 0; i+len(needle) <= len(lines); i++ {
		match := true
		for j := range needle {
			if lines[i+j] != needle[j] {
				match = false
				break
			}
		}
		if match {
			at = i
			count++
		}
	}
	return at, count == 1 && len(needle) > 0
}

// AttachBase fills in the common ancestor of blocks that don't have one, which
// git only writes into the file with diff3-style markers. base and ours are the
// whole file in the ancestor and on our side. A block whose place in our side
// isn't certain is left without one.
func AttachBase(f *File, base, ours string) {
	var matches [][2]int // lines that are the same in both, as (ours, base)
	oursLines, baseLines := plainLines(ours), plainLines(base)
	matched := false
	for i, b := range f.Blocks {
		if b.Base != nil {
			continue
		}
		if !matched {
			matched = true
			diff := differ.New().CompareStrings("", "", Text(oursLines), Text(baseLines))
			for _, l := range diff.Lines {
				if l.Type == differ.DiffEqual {
					matches = append(matches, [2]int{l.LeftLineNum - 1, l.RightLineNum - 1})
				}
			}
		}
		start, ok := f.locate(i, oursLines)
		if !ok {
			continue
		}
		end := start + len(b.Ours)
		from, to := 0, len(baseLines)
		for _, m := range matches {
			if m[0] < start {
				from = m[1] + 1
			}
			if m[0] >= end {
				to = m[1]
				break
			}
		}
		b.BaseLabel = "common ancestor"
		b.Base = append([]string{}, baseLines[from:to]...)
	}
}

// locate finds block i's side in the whole of ours, using the lines around it
// when its own don't settle it.
func (f *File) locate(i int, ours []string) (int, bool) {
	own := plainLines(Text(f.Blocks[i].Ours))
	for n := 0; n <= 3; n++ {
		before, after := f.Context(i, n)
		if len(own) == 0 && (len(before) == 0 || len(after) == 0) {
			continue // nothing on one side to hold the place
		}
		needle := append(append(plainLines(Text(before)), own...), plainLines(Text(after))...)
		if at, ok := find(ours, needle); ok {
			return at + len(before), true
		}
	}
	return 0, false
}
