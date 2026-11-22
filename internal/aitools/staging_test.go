package aitools

import "testing"

func TestStagedHunksAndApply(t *testing.T) {
	base := "a\nb\nc\nd\ne\nf\ng\nh\ni\nj\n"
	next := "a\nB\nc\nd\ne\nf\ng\nh\nI\nj\nk\n"
	hunks := stagedHunks(base, next)
	if len(hunks) != 3 {
		t.Fatalf("hunks: %+v", hunks)
	}
	if hunks[0].Line != 2 || hunks[1].Line != 9 || hunks[2].Line != 11 {
		t.Fatalf("lines: %+v", hunks)
	}
	// Context never shows another block's changed lines.
	if hunks[2].Lines[0] != "  j" {
		t.Fatalf("context: %q", hunks[2].Lines)
	}
	cases := []struct {
		accepted map[int]bool
		want     string
	}{
		{map[int]bool{}, base},
		{map[int]bool{0: true, 1: true, 2: true}, next},
		{map[int]bool{0: true}, "a\nB\nc\nd\ne\nf\ng\nh\ni\nj\n"},
		{map[int]bool{1: true, 2: true}, "a\nb\nc\nd\ne\nf\ng\nh\nI\nj\nk\n"},
		{map[int]bool{2: true}, "a\nb\nc\nd\ne\nf\ng\nh\ni\nj\nk\n"},
	}
	for _, item := range cases {
		if got := applyHunks(base, next, item.accepted); got != item.want {
			t.Errorf("%v: %q", item.accepted, got)
		}
	}
	// A new file is one block.
	if hunks := stagedHunks("", "x\ny\n"); len(hunks) != 1 {
		t.Fatalf("create: %+v", hunks)
	}
	if got := applyHunks("", "x\ny\n", map[int]bool{0: true}); got != "x\ny\n" {
		t.Fatalf("create accepted: %q", got)
	}
	// No trailing newline is kept as it is.
	if got := applyHunks("a\nb", "a\nc", map[int]bool{0: true}); got != "a\nc" {
		t.Fatalf("no newline: %q", got)
	}
}
