//go:build audiocpp

package main

import "testing"

func TestCueTagsAreDropped(t *testing.T) {
	if got := cues.Replace("a<laugh>b<sigh>c<breath>d"); got != "abcd" {
		t.Fatalf("cues.Replace = %q, want %q", got, "abcd")
	}
}
