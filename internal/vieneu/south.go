package vieneu

import (
	"os"
	"strings"
)

// SouthRemap rewrites sea-g2p phonemes toward Southern Vietnamese pronunciation. It is an
// experiment, switched on by the marker file (see southMarkerOn). It works on each space-separated
// word and keeps the trailing punctuation:
//
//	R1 onset z -> j  sea-g2p gives z only for the spellings d and gi; Southern speech says /j/.
//	R2 tone 4 -> 5   hoi (4) merges into nga (5); the direction of the merge is a choice.
//	R3 final ɲ -> ŋ  nh -> ng at the end of a word.
//	R4 final c -> t̪  ch/c -> t at the end of a word, with the t̪ that sea-g2p uses for final t.
//
// Not changed: r (ɹ), since Southern and Northern both use z there, and x/s, which sea-g2p
// already gives one sound. Words with '<' are cue tokens and are left alone.
func SouthRemap(ph string) string {
	words := strings.Split(ph, " ")
	for i, w := range words {
		if strings.Contains(w, "<") {
			continue
		}
		core := strings.TrimRight(w, ".,?!;:")
		tail := w[len(core):]
		if strings.HasPrefix(core, "z") {
			core = "j" + core[1:]
		}
		core = strings.ReplaceAll(core, "4", "5")
		switch {
		case strings.HasSuffix(core, "ɲ"):
			core = strings.TrimSuffix(core, "ɲ") + "ŋ"
		case strings.HasSuffix(core, "c"):
			core = strings.TrimSuffix(core, "c") + "t̪"
		}
		words[i] = core + tail
	}
	return strings.Join(words, " ")
}

// southMarkerOn reports whether the toggle file exists. An empty path means the feature is off.
func southMarkerOn(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}
