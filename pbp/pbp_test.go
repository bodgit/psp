package pbp_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/bodgit/psp/pbp"
)

func header(offsets ...uint32) []byte {
	b := make([]byte, 8, pbp.HeaderSize)
	copy(b, "\x00PBP\x00\x00\x01\x00")

	for _, o := range offsets {
		b = binary.LittleEndian.AppendUint32(b, o)
	}

	return b
}

func TestHeader(t *testing.T) {
	t.Parallel()

	b := header(0x28, 0x100, 0x180, 0x180, 0x180, 0x200, 0x200, 0x300)

	h, err := pbp.ParseHeader(b)
	if err != nil {
		t.Fatal(err)
	}

	if got, err := h.AppendBinary(nil); err != nil || !bytes.Equal(got, b) {
		t.Errorf("AppendBinary: got % x, %v, want % x", got, err, b)
	}

	if h.Version != 0x10000 {
		t.Errorf("got version %#x, want 0x10000", h.Version)
	}

	tests := []struct {
		section      pbp.Section
		name         string
		offset, size int64
	}{
		{pbp.ParamSFO, "PARAM.SFO", 0x28, 0xd8},
		{pbp.Icon0PNG, "ICON0.PNG", 0x100, 0x80},
		{pbp.Icon1PMF, "ICON1.PMF", 0x180, 0},
		{pbp.Pic0PNG, "PIC0.PNG", 0x180, 0},
		{pbp.Pic1PNG, "PIC1.PNG", 0x180, 0x80},
		{pbp.Snd0AT3, "SND0.AT3", 0x200, 0},
		{pbp.DataPSP, "DATA.PSP", 0x200, 0x100},
		{pbp.DataPSAR, "DATA.PSAR", 0x300, 0x500},
	}

	for _, tt := range tests {
		if got := tt.section.String(); got != tt.name {
			t.Errorf("got name %q, want %q", got, tt.name)
		}

		offset, size, err := h.Bounds(tt.section, 0x800)
		if err != nil || offset != tt.offset || size != tt.size {
			t.Errorf("%s: got %#x, %#x, %v, want %#x, %#x", tt.name, offset, size, err, tt.offset, tt.size)
		}
	}
}

func TestParseHeaderInvalid(t *testing.T) {
	t.Parallel()

	b := header(0x28, 0x28, 0x28, 0x28, 0x28, 0x28, 0x28, 0x28)

	if _, err := pbp.ParseHeader(b[:len(b)-1]); !errors.Is(err, pbp.ErrCorrupt) {
		t.Errorf("short: got %v, want %v", err, pbp.ErrCorrupt)
	}

	b[1] = 'X'

	if _, err := pbp.ParseHeader(b); !errors.Is(err, pbp.ErrFormat) {
		t.Errorf("bad magic: got %v, want %v", err, pbp.ErrFormat)
	}
}

func TestBoundsInvalid(t *testing.T) {
	t.Parallel()

	h, err := pbp.ParseHeader(header(0x20, 0x100, 0x80, 0x900, 0x100, 0x100, 0x100, 0x900))
	if err != nil {
		t.Fatal(err)
	}

	tests := map[string]pbp.Section{
		"overlaps header": pbp.ParamSFO,
		"ends early":      pbp.Icon0PNG,
		"ends past file":  pbp.Icon1PMF,
		"starts past end": pbp.DataPSAR,
		"negative":        -1,
		"unknown":         pbp.DataPSAR + 1,
	}

	for name, s := range tests {
		if _, _, err := h.Bounds(s, 0x800); !errors.Is(err, pbp.ErrCorrupt) {
			t.Errorf("%s: got %v, want %v", name, err, pbp.ErrCorrupt)
		}
	}
}
