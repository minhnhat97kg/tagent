package vieneu

import (
	"strings"
	"testing"
)

// Fakes for sea-g2p: a piece comes back trimmed, the punctuation rule is the identity.
func fakePhonemize(s string, _ bool) (string, error) { return strings.TrimSpace(s), nil }
func fakePunc(s string) (string, error)              { return s, nil }

func TestPhonemizeCues(t *testing.T) {
	for in, want := range map[string]string{
		"Nghe hay quá.":       "Nghe hay quá.",
		"Nghe hay <laugh> .":  "Nghe hay <|emotion_1|>.",
		"Nghe<laugh>.":        "Nghe <|emotion_1|>.",
		"a <sigh> b<breath>c": "a <|emotion_2|> b <|emotion_3|> c",
		"<laugh>":             "<|emotion_1|>",
	} {
		got, err := phonemizeCues(in, fakePhonemize, fakePunc)
		if err != nil || got != want {
			t.Errorf("phonemizeCues(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}
