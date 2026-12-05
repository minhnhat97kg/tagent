package vieneu

import (
	"strings"
	"testing"
)

func TestPickVoice(t *testing.T) {
	def, laugh, neutral := Voice{"d", "d"}, Voice{"l", "l"}, Voice{"n", "n"}
	voices := map[string]Voice{"laugh": laugh, "neutral": neutral}
	for in, want := range map[string]Voice{
		"Hay quá <laugh>.":  laugh,
		"Buồn <sigh>.":      neutral, // no voice-sigh dir
		"Ừ, <breath> được.": neutral,
		"Ừ.":                neutral,
		"<sigh> <laugh>":    laugh,
	} {
		if got := pickVoice(in, voices, def); got != want {
			t.Errorf("pickVoice(%q) = %v; want %v", in, got, want)
		}
	}
	if got := pickVoice("Ừ.", nil, def); got != def {
		t.Errorf("no voices: got %v; want default", got)
	}
}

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
