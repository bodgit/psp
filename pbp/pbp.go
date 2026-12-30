// Package pbp reads and writes the header of PBP files, the container used for PSP
// applications and games, and for PS1 games on the PSP.
package pbp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// HeaderSize is the size of a PBP's header.
const HeaderSize = 0x28

const (
	magic         = "\x00PBP"
	offsetVersion = 0x04
	offsetTable   = 0x08
	offsetSize    = 4
)

// Section is one of the files in a PBP, which are always in this order. Any
// of them can be empty.
type Section int

// The sections of a PBP.
const (
	ParamSFO Section = iota
	Icon0PNG
	Icon1PMF
	Pic0PNG
	Pic1PNG
	Snd0AT3
	DataPSP
	DataPSAR

	sections
)

var (
	// ErrFormat is returned for files that aren't a PBP.
	ErrFormat = errors.New("pbp: not a PBP")
	// ErrCorrupt is returned for a PBP that is damaged.
	ErrCorrupt = errors.New("pbp: corrupt file")
)

// String returns the name of the file in the section.
func (s Section) String() string {
	switch s {
	case ParamSFO:
		return "PARAM.SFO"
	case Icon0PNG:
		return "ICON0.PNG"
	case Icon1PMF:
		return "ICON1.PMF"
	case Pic0PNG:
		return "PIC0.PNG"
	case Pic1PNG:
		return "PIC1.PNG"
	case Snd0AT3:
		return "SND0.AT3"
	case DataPSP:
		return "DATA.PSP"
	case DataPSAR:
		return "DATA.PSAR"
	case sections:
	}

	return fmt.Sprintf("Section(%d)", int(s))
}

// Header is the header of a PBP.
type Header struct {
	// Version is the version of the format.
	Version uint32
	// Offsets is where each Section starts. Each ends where the next one
	// starts, and the last at the end of the file.
	Offsets [sections]uint32
}

// ParseHeader parses the header in the first HeaderSize bytes of a PBP. The
// offsets in it are only checked by Bounds.
func ParseHeader(b []byte) (*Header, error) {
	if len(b) < HeaderSize {
		return nil, fmt.Errorf("%w: header is %d bytes", ErrCorrupt, len(b))
	}

	if !bytes.HasPrefix(b, []byte(magic)) {
		return nil, fmt.Errorf("%w: bad magic", ErrFormat)
	}

	h := &Header{Version: binary.LittleEndian.Uint32(b[offsetVersion:])}
	for i := range h.Offsets {
		h.Offsets[i] = binary.LittleEndian.Uint32(b[offsetTable+i*offsetSize:])
	}

	return h, nil
}

// AppendBinary appends the header to b, as it is at the start of a PBP.
func (h *Header) AppendBinary(b []byte) ([]byte, error) {
	b = append(b, magic...)
	b = binary.LittleEndian.AppendUint32(b, h.Version)

	for _, o := range h.Offsets {
		b = binary.LittleEndian.AppendUint32(b, o)
	}

	return b, nil
}

// Bounds returns the offset and size of a section in a PBP of size bytes.
// It returns ErrCorrupt if the section overlaps the header, ends before it
// starts, or goes past the end of the file.
func (h *Header) Bounds(s Section, size int64) (int64, int64, error) {
	if s < 0 || s >= sections {
		return 0, 0, fmt.Errorf("%w: no section %d", ErrCorrupt, int(s))
	}

	start, end := int64(h.Offsets[s]), size
	if s+1 < sections {
		end = int64(h.Offsets[s+1])
	}

	if start < HeaderSize || end < start || end > size {
		return 0, 0, fmt.Errorf("%w: %s at %d to %d of %d bytes", ErrCorrupt, s, start, end, size)
	}

	return start, end - start, nil
}
