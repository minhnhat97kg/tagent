package vieneu

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Non-verbal cues. The v3 Turbo emotion checkpoint reads three of them as special tokens in the
// phoneme stream, as vieneu_utils/phonemize_text.py in pnnbao97/VieNeu-TTS does: [cười] is
// <|emotion_1|>, [thở dài] <|emotion_2|> and [hắng giọng] <|emotion_3|>. The server takes
// <laugh>, <sigh> and <breath> in that order. audio.cpp's tokenizer maps the token strings to
// ids 9, 10 and 11 (the added tokens of the GGUF's tokenizer.json).
var cueTokens = map[string]string{
	"laugh":  "<|emotion_1|>",
	"sigh":   "<|emotion_2|>",
	"breath": "<|emotion_3|>",
}

var cueRE = regexp.MustCompile(`<(laugh|sigh|breath)>`)

// Voice is a reference voice: the reference codes and speaker embedding files of a voice directory.
type Voice struct{ ReferenceCodes, SpeakerEmbedding string }

// pickVoice returns the voice for text: the first cue in it that has a voice of its own, else the
// "neutral" voice, else def.
func pickVoice(text string, voices map[string]Voice, def Voice) Voice {
	for _, m := range cueRE.FindAllStringSubmatch(text, -1) {
		if v, ok := voices[m[1]]; ok {
			return v
		}
	}
	if v, ok := voices["neutral"]; ok {
		return v
	}
	return def
}

// Punctuation that stays on the piece before it, as _ATTACHING_PUNCT in phonemize_text.py.
const attaching = ".,!?;:…)]}\"'’”"

// phonemizeCues phonemizes text with its cue tags kept as emotion tokens. Without cues it is one
// call, phonemize(text, true). With cues each text piece goes through phonemize(piece, false), the
// pieces are joined as phonemize_text_with_emotions joins them, and punc settles the last
// punctuation of the whole.
func phonemizeCues(text string, phonemize func(string, bool) (string, error), punc func(string) (string, error)) (string, error) {
	cues := cueRE.FindAllStringSubmatchIndex(text, -1)
	if cues == nil {
		return phonemize(text, true)
	}
	var out string
	join := func(piece string) {
		r, _ := utf8.DecodeRuneInString(piece)
		switch {
		case out == "":
			out = piece
		case strings.ContainsRune(attaching, r):
			out += piece
		default:
			out += " " + piece
		}
	}
	say := func(seg string) error {
		if strings.TrimSpace(seg) == "" {
			return nil
		}
		ph, err := phonemize(seg, false)
		if err != nil || ph == "" {
			return err
		}
		join(ph)
		return nil
	}
	pos := 0
	for _, m := range cues {
		if err := say(text[pos:m[0]]); err != nil {
			return "", err
		}
		join(cueTokens[text[m[2]:m[3]]])
		pos = m[1]
	}
	if err := say(text[pos:]); err != nil {
		return "", err
	}
	return punc(out)
}
