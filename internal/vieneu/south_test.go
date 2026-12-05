package vieneu

import (
	"os"
	"path/filepath"
	"testing"
)

// Expected outputs were checked against the sea-g2p phonemes of the trial sentences.
func TestSouthRemap(t *testing.T) {
	for in, want := range map[string]string{
		"zˈaː6, ˈɛm zˈɔ4j zˈaːŋ lˈaɜm, tʃˈi6 ɣˈy4j zˈu2m ˈɛm ɗˈoj zˈa2j mˈəːɜj ɲˈɛɜ.": "jˈaː6, ˈɛm jˈɔ5j jˈaːŋ lˈaɜm, tʃˈi6 ɣˈy5j jˈu2m ˈɛm ɗˈoj jˈa2j mˈəːɜj ɲˈɛɜ.",
		"mˈi2ɲ lˌaː2 ˈaː4w":   "mˈi2ŋ lˌaː2 ˈaː5w",
		"vˈiɛ6c bˈaː6n.":      "vˈiɛ6t̪ bˈaː6n.",
		"<|emotion_1|> zˈaː6": "<|emotion_1|> jˈaː6",
		"ɹˈəɜt̪ ɗˈɛ6p":        "ɹˈəɜt̪ ɗˈɛ6p",
	} {
		if got := SouthRemap(in); got != want {
			t.Errorf("SouthRemap(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}

func TestSouthMarkerOn(t *testing.T) {
	if southMarkerOn("") {
		t.Error("empty path must be off")
	}
	p := filepath.Join(t.TempDir(), "south-remap.on")
	if southMarkerOn(p) {
		t.Error("missing marker must be off")
	}
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !southMarkerOn(p) {
		t.Error("present marker must be on")
	}
}
