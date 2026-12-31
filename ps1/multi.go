package ps1

import (
	"encoding/binary"
	"errors"
	"fmt"
)

const (
	// MaxDiscs is the most discs a game can have.
	MaxDiscs = 5

	// Layout of DATA.PSAR for more than one disc. It has this header, each
	// disc as if it were the only one, and then the start data. The discs
	// don't have the offsets of the start data, as they're here instead.
	titleMagic          = "PSTITLEIMG000000"
	titleStartOffset    = 0x10
	titleDiscsOffset    = 0x200 // offset of each disc
	titleIDOffset       = 0x264
	titlePGDPointer     = 0x284
	titleTitleOffset    = 0x30c
	titleParentalOffset = 0x38c
	titleHeaderSize     = 0x400
	discAlign           = 0x8000
)

// writeMulti writes the DATA.PSAR of a game on several discs, at psar.
func (o *Options) writeMulti(out *sink, discs []*Disc, t *Template, psar int64) error {
	le := binary.LittleEndian

	h := make([]byte, titleHeaderSize)
	copy(h, titleMagic)
	copy(h[titleIDOffset:], programID(o.ID))
	copy(h[titleTitleOffset:], o.Title)
	le.PutUint32(h[titleParentalOffset:], parentalLevel)

	out.write(h)

	for i, d := range discs {
		id := o.ID

		if i > 0 {
			var err error
			if id, err = d.ID(); errors.Is(err, ErrNoID) {
				id = o.ID
			} else if err != nil {
				return fmt.Errorf("disc %d: %w", i+1, err)
			}
		}

		offset := out.alignTo(psar, discAlign)

		b, err := o.writeDisc(out, d, id)
		if err != nil {
			return fmt.Errorf("disc %d: %w", i+1, err)
		}

		out.writeAt(b, psar+offset)

		// Convert checks that the offsets haven't overflowed
		le.PutUint32(h[titleDiscsOffset+i*4:], uint32(offset)) //nolint:gosec
	}

	start := out.align(psar)
	out.write(t.start)

	le.PutUint32(h[titleStartOffset:], uint32(start))              //nolint:gosec
	le.PutUint32(h[titlePGDPointer:], uint32(start)+uint32(t.pgd)) //nolint:gosec

	out.writeAt(h, psar)

	return nil
}
