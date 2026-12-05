package asr

import (
	"encoding/binary"
	"testing"
)

func TestDecodeWAV(t *testing.T) {
	le := binary.LittleEndian
	fmtc := le.AppendUint16(le.AppendUint16(nil, 1), 2) // PCM, stereo
	fmtc = le.AppendUint32(le.AppendUint32(fmtc, 16000), 64000)
	fmtc = le.AppendUint16(le.AppendUint16(fmtc, 4), 16)
	b := le.AppendUint32([]byte("RIFF"), 0)
	b = le.AppendUint32(append(b, "WAVEfmt "...), uint32(len(fmtc)))
	b = le.AppendUint32(append(append(b, fmtc...), "data"...), 0xFFFFFFFF) // unknown size
	b = le.AppendUint16(le.AppendUint16(b, 16384), 0)

	s, rate, err := DecodeWAV(b)
	if err != nil || rate != 16000 || len(s) != 1 || s[0] != 0.25 {
		t.Fatal(s, rate, err)
	}
	for _, bad := range [][]byte{nil, []byte("RIFFxxxxWAVE"), b[:len(b)-4], []byte("not audio at all")} {
		if _, _, err := DecodeWAV(bad); err == nil {
			t.Errorf("DecodeWAV(%q) accepted", bad)
		}
	}
}
