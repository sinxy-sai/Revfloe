package vcs

import (
	"strings"
	"testing"
)

func TestThreeWayLineEdits(t *testing.T) {
	for _, tt := range []struct {
		base, ours, theirs, want string
		clean                    bool
	}{
		{"one\ntwo\nthree\n", "start\none\ntwo\nthree\n", "one\ntwo\n", "start\none\ntwo\n", true},
		{"a\nb\nc\nd", "a\nB\nc\nd\nextra", "a\nb\nC\nd", "a\nB\nC\nd\nextra", true},
		{"a\nb\n", "a\nx\nb\n", "a\ny\nb\n", "", false},
		{"a\nb\n", "a\nx\nb\n", "a\nx\nb\n", "a\nx\nb\n", true},
		{"a\nb\nc\n", "a\n", "a\nB\nc\n", "", false},
		{"abc", "ABC", "abc", "ABC", true},
		{"", "left", "right", "", false},
	} {
		for _, order := range [][2]string{{tt.ours, tt.theirs}, {tt.theirs, tt.ours}} {
			got, ok := mergeLines([]byte(tt.base), []byte(order[0]), []byte(order[1]))
			if ok != tt.clean || string(got) != tt.want {
				t.Fatalf("%+v: got %q, clean=%t", tt, got, ok)
			}
		}
	}
	long := strings.Repeat("a\n", 3000)
	changed := strings.Repeat("b\n", 3000)
	got, ok := mergeLines([]byte(long), []byte(changed), []byte(long))
	if !ok || string(got) != changed {
		t.Fatal("large edit not preserved")
	}
}

func TestAbortKeepsIndependentEdits(t *testing.T) {
	dir := lab(t)
	runAt(t, dir, "init", "-b", "main")
	recordFile(t, dir, "keep", "original")
	recordFile(t, dir, "file", "base")
	runAt(t, dir, "switch", "-c", "topic")
	recordFile(t, dir, "file", "topic")
	runAt(t, dir, "switch", "main")
	recordFile(t, dir, "file", "ours")
	reject(t, dir, "merge", "topic")
	save(t, dir, "keep", "new edit")
	save(t, dir, "extra", "new file")
	runAt(t, dir, "add", "extra")
	runAt(t, dir, "merge", "--abort")
	equal(t, contents(t, dir, "file"), "ours")
	equal(t, contents(t, dir, "keep"), "new edit")
	equal(t, runAt(t, dir, "status", "-s"), "A  extra\n M keep")
}
