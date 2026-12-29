package main

import (
	"fmt"
	"testing"
)

func TestJournal(t *testing.T) {
	var j journal
	fmt.Fprint(&j, "one\n\n  two\n")
	got, pos := j.since(0)
	if len(got) != 2 || pos != 2 || got[0][10:] != "one" {
		t.Fatalf("%q %d", got, pos)
	}
	if got, _ := j.since(pos); len(got) != 0 {
		t.Errorf("%q", got)
	}
	for i := range 2000 {
		fmt.Fprintf(&j, "line %d\n", i)
	}
	got, _ = j.since(pos)
	if len(got) != maxLines || got[len(got)-1][10:] != "line 1999" {
		t.Errorf("%d lines, last %q", len(got), got[len(got)-1])
	}
}
