// Package asr transcribes speech with Qwen3-ASR.
package asr

import (
	"encoding/binary"
	"errors"
)

// DecodeWAV reads a 16-bit PCM WAV into mono float samples and their rate.
func DecodeWAV(b []byte) ([]float32, int, error) {
	if len(b) < 12 || string(b[:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, 0, errors.New("not a WAV file")
	}
	var channels, rate int
	for b = b[12:]; len(b) >= 8; {
		id, n := string(b[:4]), int(binary.LittleEndian.Uint32(b[4:8]))
		b = b[8:]
		// A recorder writing to a pipe cannot go back to fill in the size: take what is there.
		n = min(max(n, 0), len(b))
		switch id {
		case "fmt ":
			if n < 16 {
				return nil, 0, errors.New("short fmt chunk")
			}
			format := binary.LittleEndian.Uint16(b)
			channels, rate = int(binary.LittleEndian.Uint16(b[2:])), int(binary.LittleEndian.Uint32(b[4:]))
			if (format != 1 && format != 0xFFFE) || binary.LittleEndian.Uint16(b[14:]) != 16 {
				return nil, 0, errors.New("WAV must be 16-bit PCM")
			}
		case "data":
			if channels < 1 || rate < 1 {
				return nil, 0, errors.New("WAV has no usable fmt chunk")
			}
			out := make([]float32, n/(2*channels))
			if len(out) == 0 {
				return nil, 0, errors.New("WAV has no samples")
			}
			for i := range out {
				var sum float32
				for c := range channels {
					sum += float32(int16(binary.LittleEndian.Uint16(b[2*(i*channels+c):])))
				}
				out[i] = sum / float32(channels) / 32768
			}
			return out, rate, nil
		}
		b = b[min(n+n&1, len(b)):]
	}
	return nil, 0, errors.New("WAV has no data chunk")
}
