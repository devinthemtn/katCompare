// Package conflict parses git conflict markers in a working-tree file and
// writes the file back with some or all of the conflicts resolved.
package conflict

import (
	"strings"
)

// Choice is how one conflict block is resolved.
type Choice int

const (
	Unresolved     Choice = iota
	Ours                  // keep the "ours" side (between <<<<<<< and =======)
	Theirs                // keep the "theirs" side (between ======= and >>>>>>>)
	OursThenTheirs        // keep both, ours first
	TheirsThenOurs        // keep both, theirs first
	Custom                // the block's Custom lines
)

// ParseChoice converts the names used by the front ends ("ours", "theirs",
// "both", "both-theirs-first", "custom") to a Choice; anything else is Unresolved.
func ParseChoice(s string) Choice {
	switch s {
	case "ours":
		return Ours
	case "theirs":
		return Theirs
	case "both":
		return OursThenTheirs
	case "both-theirs-first":
		return TheirsThenOurs
	case "custom":
		return Custom
	}
	return Unresolved
}

// String is the inverse of ParseChoice ("" for Unresolved).
func (c Choice) String() string {
	switch c {
	case Ours:
		return "ours"
	case Theirs:
		return "theirs"
	case OursThenTheirs:
		return "both"
	case TheirsThenOurs:
		return "both-theirs-first"
	case Custom:
		return "custom"
	}
	return ""
}

// Block is one conflict: the lines between the markers and the marker labels.
// Lines from a CRLF file keep their \r.
type Block struct {
	StartLine   int // 1-based line of the <<<<<<< marker
	OursLabel   string
	BaseLabel   string // diff3/zdiff3 style only
	TheirsLabel string
	Ours        []string
	Base        []string // nil unless the file uses diff3 style
	Theirs      []string
	Custom      []string // a result written by hand, see SetCustom
	raw         []string // the block exactly as in the file, markers included
}

// Lines returns the block's lines for a choice; for Unresolved it returns the
// original block with its markers.
func (b *Block) Lines(c Choice) []string {
	switch c {
	case Ours:
		return b.Ours
	case Theirs:
		return b.Theirs
	case OursThenTheirs:
		return append(append([]string{}, b.Ours...), b.Theirs...)
	case TheirsThenOurs:
		return append(append([]string{}, b.Theirs...), b.Ours...)
	case Custom:
		return b.Custom
	}
	return b.raw
}

// SetCustom sets the block's Custom lines from text, with the line endings the
// block uses. Empty text means no lines at all.
func (b *Block) SetCustom(text string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	b.Custom = []string{}
	if text == "" {
		return
	}
	crlf, lf := 0, 0
	for _, line := range append(append([]string{}, b.Ours...), b.Theirs...) {
		if strings.HasSuffix(line, "\r") {
			crlf++
		} else {
			lf++
		}
	}
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		if crlf > lf {
			line += "\r"
		}
		b.Custom = append(b.Custom, line)
	}
}

// Text joins lines as an editor shows them: plain newlines, one after each line.
func Text(lines []string) string {
	var sb strings.Builder
	for _, line := range lines {
		sb.WriteString(strings.TrimSuffix(line, "\r"))
		sb.WriteString("\n")
	}
	return sb.String()
}

// segment is either plain text lines or a conflict block.
type segment struct {
	plain []string
	block *Block
}

// File is a parsed file: plain text interleaved with conflict blocks.
type File struct {
	Blocks          []*Block
	segments        []segment
	trailingNewline bool
}

const (
	markerOurs   = "<<<<<<<"
	markerBase   = "|||||||"
	markerSep    = "======="
	markerTheirs = ">>>>>>>"
)

// isMarker reports whether line is the given 7-character marker, alone or
// followed by a space and a label, and returns the label.
func isMarker(line, marker string) (string, bool) {
	line = strings.TrimSuffix(line, "\r")
	if !strings.HasPrefix(line, marker) {
		return "", false
	}
	rest := line[len(marker):]
	if rest == "" {
		return "", true
	}
	if rest[0] == ' ' {
		return strings.TrimSpace(rest), true
	}
	return "", false
}

// Parse splits content into plain text and conflict blocks. Markers that
// don't form a complete block are kept as plain text.
func Parse(content string) *File {
	// Lines keep their \r, so a file with mixed line endings stays as it is.
	f := &File{trailingNewline: strings.HasSuffix(content, "\n")}
	var lines []string
	if content != "" {
		lines = strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	}

	var plain []string
	flushPlain := func() {
		if len(plain) > 0 {
			f.segments = append(f.segments, segment{plain: plain})
			plain = nil
		}
	}

	for i := 0; i < len(lines); i++ {
		label, ok := isMarker(lines[i], markerOurs)
		if !ok {
			plain = append(plain, lines[i])
			continue
		}
		b, end := parseBlock(lines, i, label)
		if b == nil {
			plain = append(plain, lines[i])
			continue
		}
		flushPlain()
		f.Blocks = append(f.Blocks, b)
		f.segments = append(f.segments, segment{block: b})
		i = end
	}
	flushPlain()
	return f
}

// parseBlock parses the block whose <<<<<<< marker is lines[start]. It
// returns the block and the index of its >>>>>>> line, or nil when the block
// isn't complete.
func parseBlock(lines []string, start int, oursLabel string) (*Block, int) {
	b := &Block{StartLine: start + 1, OursLabel: oursLabel}
	section := 0 // 0 ours, 1 base, 2 theirs
	for j := start + 1; j < len(lines); j++ {
		line := lines[j]
		if _, ok := isMarker(line, markerOurs); ok {
			return nil, 0 // nested/garbled
		}
		if label, ok := isMarker(line, markerBase); ok && section == 0 {
			section = 1
			b.BaseLabel = label
			b.Base = []string{}
			continue
		}
		if strings.TrimSuffix(line, "\r") == markerSep && section < 2 {
			section = 2
			continue
		}
		if label, ok := isMarker(line, markerTheirs); ok && section == 2 {
			b.TheirsLabel = label
			b.raw = append([]string{}, lines[start:j+1]...)
			return b, j
		}
		switch section {
		case 0:
			b.Ours = append(b.Ours, line)
		case 1:
			b.Base = append(b.Base, line)
		default:
			b.Theirs = append(b.Theirs, line)
		}
	}
	return nil, 0
}

// Render writes the file back with each block resolved by choices[i]
// (missing entries count as Unresolved, which keeps the original markers).
func (f *File) Render(choices []Choice) string {
	var out []string
	bi := 0
	for _, seg := range f.segments {
		if seg.block == nil {
			out = append(out, seg.plain...)
			continue
		}
		c := Unresolved
		if bi < len(choices) {
			c = choices[bi]
		}
		out = append(out, seg.block.Lines(c)...)
		bi++
	}
	s := strings.Join(out, "\n")
	if f.trailingNewline && len(out) > 0 {
		s += "\n"
	}
	return s
}

// Context returns up to n plain lines before and after block i.
func (f *File) Context(i, n int) (before, after []string) {
	bi := -1
	for si, seg := range f.segments {
		if seg.block == nil {
			continue
		}
		bi++
		if bi != i {
			continue
		}
		if si > 0 && f.segments[si-1].block == nil {
			p := f.segments[si-1].plain
			before = p[max(0, len(p)-n):]
		}
		if si+1 < len(f.segments) && f.segments[si+1].block == nil {
			p := f.segments[si+1].plain
			after = p[:min(n, len(p))]
		}
		return before, after
	}
	return nil, nil
}

// MarkerLines returns the 1-based line numbers of the <<<<<<< and >>>>>>>
// markers in content, whether or not they form a complete block. A lone
// ======= isn't counted, since it's also ordinary text in Markdown and RST.
func MarkerLines(content string) []int {
	var found []int
	for i, line := range strings.Split(content, "\n") {
		_, ours := isMarker(line, markerOurs)
		_, theirs := isMarker(line, markerTheirs)
		if ours || theirs {
			found = append(found, i+1)
		}
	}
	return found
}

// Remaining counts the blocks left unresolved by choices.
func Remaining(blocks int, choices []Choice) int {
	n := 0
	for i := 0; i < blocks; i++ {
		if i >= len(choices) || choices[i] == Unresolved {
			n++
		}
	}
	return n
}

// CarryOver moves the choices made on old to f, the same file read again. A
// block keeps its choice if its text is unchanged; the rest are unresolved.
func CarryOver(old *File, choices []Choice, f *File) []Choice {
	kept := make([]Choice, len(f.Blocks))
	if old == nil {
		return kept
	}
	key := func(b *Block) string { return strings.Join(b.raw, "\n") }
	byText := make(map[string][]int)
	for i, b := range old.Blocks {
		byText[key(b)] = append(byText[key(b)], i)
	}
	for i, b := range f.Blocks {
		k := key(b)
		if len(byText[k]) == 0 {
			continue
		}
		from := byText[k][0]
		byText[k] = byText[k][1:]
		if from < len(choices) {
			kept[i] = choices[from]
			b.Custom = old.Blocks[from].Custom
		}
	}
	return kept
}
