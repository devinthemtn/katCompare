package conflict

import (
	"reflect"
	"strings"
	"testing"
)

func TestRowsLineUpAndMarkWords(t *testing.T) {
	f := Parse("<<<<<<< a\nsame\r\ncall(one, two)\r\n=======\nsame\r\ncall(one, three)\r\nextra\r\n>>>>>>> b\n")
	rows := f.Blocks[0].Rows()
	if len(rows) != 3 || !rows[0].Same || rows[2].HasOurs || rows[2].Theirs != "extra" {
		t.Fatalf("rows = %+v", rows)
	}
	changed := ""
	for _, s := range rows[1].TheirsSpans {
		if s.Changed {
			changed += s.Text
		}
	}
	if changed != "three" {
		t.Errorf("changed words = %q (%+v)", changed, rows[1].TheirsSpans)
	}
}

func TestAttachBase(t *testing.T) {
	f := Parse("a\n<<<<<<< x\no\n=======\nt\n>>>>>>> y\nb\n")
	AttachBase(f, "a\nbase\nb\n", "a\no\nb\n")
	if got := f.Blocks[0].Base; !reflect.DeepEqual(got, []string{"base"}) {
		t.Errorf("base = %q", got)
	}
	if got := f.Render(nil); strings.Contains(got, "base") {
		t.Errorf("the ancestor ended up in the file: %q", got)
	}

	// "o" and its surroundings appear twice, so its place isn't certain.
	f = Parse("a\n<<<<<<< x\no\n=======\nt\n>>>>>>> y\nb\na\no\nb\n")
	AttachBase(f, "a\nbase\nb\na\nbase\nb\n", "a\no\nb\na\no\nb\n")
	if b := f.Blocks[0].Base; b != nil && !reflect.DeepEqual(b, []string{"base"}) {
		t.Errorf("wrong ancestor: %q", b)
	}
	f = Parse("a\n<<<<<<< x\no\n=======\nt\n>>>>>>> y\nb\n")
	AttachBase(f, "a\nbase\nb\na\nbase\nb\n", "a\no\nb\na\no\nb\n")
	if f.Blocks[0].Base != nil {
		t.Errorf("guessed an ancestor: %q", f.Blocks[0].Base)
	}
}

func TestCarryOver(t *testing.T) {
	a := "<<<<<<< x\n1\n=======\n2\n>>>>>>> y\n"
	b := "<<<<<<< x\n3\n=======\n4\n>>>>>>> y\n"
	old := Parse(a + "mid\n" + b)
	old.Blocks[1].SetCustom("mine\n")
	now := Parse("new line\n" + b)
	if got := CarryOver(old, []Choice{Ours, Custom}, now); !reflect.DeepEqual(got, []Choice{Custom}) {
		t.Fatalf("choices = %v", got)
	}
	if got := now.Render([]Choice{Custom}); got != "new line\nmine\n" {
		t.Errorf("Render = %q", got)
	}
	if got := CarryOver(nil, nil, now); len(got) != 1 || got[0] != Unresolved {
		t.Errorf("no old file: %v", got)
	}
}

func TestSetCustomLineEndings(t *testing.T) {
	f := Parse("<<<<<<< x\r\n1\r\n=======\r\n2\r\n>>>>>>> y\r\nz\r\n")
	f.Blocks[0].SetCustom("p\nq")
	if got := f.Render([]Choice{Custom}); got != "p\r\nq\r\nz\r\n" {
		t.Errorf("Render = %q", got)
	}
	f.Blocks[0].SetCustom("")
	if got := f.Render([]Choice{Custom}); got != "z\r\n" {
		t.Errorf("empty custom = %q", got)
	}
}
