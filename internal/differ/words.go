package differ

import "unicode"

// Span is part of a line, and whether the other line lacks it.
type Span struct {
	Text    string `json:"text"`
	Changed bool   `json:"changed"`
}

// maxWordDiffBytes is the longest line compared word by word.
const maxWordDiffBytes = 2000

// Words compares two versions of a line word by word. It returns nil for both
// when they share too little for marking the rest to help, or are very long.
func Words(left, right string) (l, r []Span) {
	if left == right || len(left) > maxWordDiffBytes || len(right) > maxWordDiffBytes {
		return nil, nil
	}
	a, b := tokens(left), tokens(right)
	inLeft, inRight := make([]bool, len(a)), make([]bool, len(b))
	shared := 0
	for _, match := range lcsMatches(a, b) {
		inLeft[match[0]], inRight[match[1]] = true, true
		if !isSpace(a[match[0]]) {
			shared += len(a[match[0]])
		}
	}
	// Less than a third of the shorter line in common: it's a different line.
	if shared*3 < min(textLen(a), textLen(b)) || shared == 0 {
		return nil, nil
	}
	return spans(a, inLeft), spans(b, inRight)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func isSpace(token string) bool {
	for _, r := range token {
		return unicode.IsSpace(r)
	}
	return true
}

// textLen is the bytes in tokens that aren't spaces.
func textLen(tokens []string) int {
	n := 0
	for _, t := range tokens {
		if !isSpace(t) {
			n += len(t)
		}
	}
	return n
}

// tokens splits a line into words, runs of spaces and single other characters.
func tokens(line string) []string {
	class := func(r rune) int {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_':
			return 1
		case unicode.IsSpace(r):
			return 2
		}
		return 0
	}
	var out []string
	start, last := 0, -1
	for i, r := range line {
		c := class(r)
		if i > 0 && (c == 0 || c != last) {
			out = append(out, line[start:i])
			start = i
		}
		last = c
	}
	if start < len(line) {
		out = append(out, line[start:])
	}
	return out
}

// spans joins neighbouring tokens that are alike.
func spans(tokens []string, matched []bool) []Span {
	var out []Span
	for i, t := range tokens {
		if n := len(out); n > 0 && out[n-1].Changed == !matched[i] {
			out[n-1].Text += t
			continue
		}
		out = append(out, Span{Text: t, Changed: !matched[i]})
	}
	return out
}
