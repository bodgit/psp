// Package iso reads the ISO image held in the EBOOT.PBP of a PSP game from the
// PlayStation Store. This is what pkg2zip produces without its -p option.
//
// It depends on github.com/bodgit/lzrc, which is licensed under the Creative
// Commons Attribution-Share Alike 3.0 License, unlike the rest of this module.
package iso

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/bodgit/lzrc"
	"github.com/bodgit/psp/internal/amctrl"
	"github.com/bodgit/psp/pbp"
)

const (
	// SectorSize is the size of an ISO sector.
	SectorSize = 2048

	psarHeaderSize  = 0x100
	tableEntrySize  = 32
	maxBlockSectors = 16

	// blockUnencrypted marks a block that is only compressed.
	blockUnencrypted = 4
)

var (
	// ErrFormat is returned for files that aren't in a supported format.
	ErrFormat = errors.New("iso: unsupported format")
	// ErrCorrupt is returned for files that are damaged.
	ErrCorrupt = errors.New("iso: corrupt file")
)

// Reader reads the ISO image held in an EBOOT.PBP. It reads the EBOOT.PBP
// sequentially, so the image's block table and blocks must be in order, as
// they are in PSN packages.
type Reader struct {
	r       io.Reader
	pos     int64 // bytes read from the EBOOT.PBP
	size    int64 // size of the EBOOT.PBP
	psar    int64 // offset of DATA.PSAR
	sectors int   // per block
	d       *amctrl.Decrypter
	lz      lzrc.Reader
	blocks  []tableEntry
	next    int    // next block to read
	buf     []byte // decoded but unread part of the current block
	err     error
}

type tableEntry struct {
	offset, size, flags uint32
}

// NewReader returns a reader for the ISO image in the EBOOT.PBP read from
// r, which is size bytes long. It reads the image's headers and block table
// before returning.
func NewReader(r io.Reader, size int64) (*Reader, error) {
	if size < 0 {
		return nil, fmt.Errorf("%w: size %d", ErrCorrupt, size)
	}

	ir := &Reader{r: r, size: size}

	hdr := make([]byte, pbp.HeaderSize)
	if err := ir.readFull(hdr); err != nil {
		return nil, err
	}

	h, err := pbp.ParseHeader(hdr)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	}

	offset, length, err := h.Bounds(pbp.DataPSAR, size)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCorrupt, err)
	}

	// An application rather than a game, which has no disc image
	if length == 0 {
		return nil, fmt.Errorf("%w: EBOOT.PBP has no DATA.PSAR", ErrFormat)
	}

	ir.psar = offset

	if err := ir.readPSAR(); err != nil {
		return nil, err
	}

	return ir, nil
}

// Size returns the size of the ISO image.
func (ir *Reader) Size() int64 {
	return int64(len(ir.blocks)) * int64(ir.sectors) * SectorSize
}

// Read reads the ISO image.
func (ir *Reader) Read(p []byte) (int, error) {
	if ir.err != nil {
		return 0, ir.err
	}

	for len(ir.buf) == 0 {
		if ir.next == len(ir.blocks) {
			return 0, io.EOF
		}

		if err := ir.readBlock(); err != nil {
			ir.err = err

			return 0, err
		}
	}

	n := copy(p, ir.buf)
	ir.buf = ir.buf[n:]

	return n, nil
}

// readPSAR reads the header of DATA.PSAR and the block table.
func (ir *Reader) readPSAR() error {
	psar := make([]byte, psarHeaderSize)
	if err := ir.skipTo(ir.psar); err != nil {
		return err
	}

	if err := ir.readFull(psar); err != nil {
		return err
	}

	if !bytes.Equal(psar[:8], []byte("NPUMDIMG")) {
		return fmt.Errorf("%w: DATA.PSAR isn't an NPUMDIMG image", ErrFormat)
	}

	sectors := binary.LittleEndian.Uint32(psar[0x0c:])
	if sectors < 1 || sectors > maxBlockSectors {
		return fmt.Errorf("%w: %d sectors per block", ErrFormat, sectors)
	}

	ir.sectors = int(sectors)

	ir.d = amctrl.NewDecrypter(true, amctrl.CMAC(psar[:0xc0]), psar, 0xc0, 0xa0)
	ir.d.Decrypt(0, psar[0x40:0xa0])

	return ir.readTable(psar)
}

// readTable reads the block table, from the decrypted header of DATA.PSAR.
func (ir *Reader) readTable(psar []byte) error {
	start := binary.LittleEndian.Uint32(psar[0x54:])
	end := binary.LittleEndian.Uint32(psar[0x64:])
	table := int64(binary.LittleEndian.Uint32(psar[0x6c:]))

	if end <= start {
		return fmt.Errorf("%w: image sectors %d to %d", ErrCorrupt, start, end)
	}

	// As pkg2zip computes it
	total := int64(end - start - 1)
	count := (total + int64(ir.sectors) - 1) / int64(ir.sectors)

	if ir.psar+table+count*tableEntrySize > ir.size {
		return fmt.Errorf("%w: block table of %d entries at %d", ErrCorrupt, count, table)
	}

	if err := ir.skipTo(ir.psar + table); err != nil {
		return err
	}

	// Grown as it's read, so a bogus count can't force a large allocation
	var entry [tableEntrySize]byte

	for range count {
		if err := ir.readFull(entry[:]); err != nil {
			return err
		}

		e, err := ir.parseEntry(entry[:])
		if err != nil {
			return err
		}

		ir.blocks = append(ir.blocks, e)
	}

	return nil
}

// parseEntry decodes and checks an entry in the block table.
func (ir *Reader) parseEntry(b []byte) (tableEntry, error) {
	var t [8]uint32
	for i := range t {
		t[i] = binary.LittleEndian.Uint32(b[i*4:])
	}

	e := tableEntry{offset: t[4] ^ t[2] ^ t[3], size: t[5] ^ t[1] ^ t[2], flags: t[6] ^ t[0] ^ t[3]}

	if e.size == 0 || e.size > maxBlockSectors*SectorSize ||
		ir.psar+int64(e.offset)+int64(e.size) > ir.size {
		return e, fmt.Errorf("%w: block of %d bytes at %d", ErrCorrupt, e.size, e.offset)
	}

	if e.flags&blockUnencrypted == 0 && e.size%16 != 0 {
		return e, fmt.Errorf("%w: encrypted block of %d bytes", ErrCorrupt, e.size)
	}

	return e, nil
}

// readFull reads all of b from the EBOOT.PBP.
func (ir *Reader) readFull(b []byte) error {
	n, err := io.ReadFull(ir.r, b)
	ir.pos += int64(n)

	return noEOF(err)
}

// skipTo skips to offset in the EBOOT.PBP.
func (ir *Reader) skipTo(offset int64) error {
	if offset < ir.pos {
		return fmt.Errorf("%w: data at %d is before current position %d", ErrFormat, offset, ir.pos)
	}

	if offset > ir.size {
		return fmt.Errorf("%w: offset %d beyond end %d", ErrCorrupt, offset, ir.size)
	}

	n, err := io.CopyN(io.Discard, ir.r, offset-ir.pos)
	ir.pos += n

	return noEOF(err)
}

// readBlock decodes the next block into ir.buf.
func (ir *Reader) readBlock() error {
	e := ir.blocks[ir.next]
	ir.next++

	if err := ir.skipTo(ir.psar + int64(e.offset)); err != nil {
		return err
	}

	data := make([]byte, e.size)
	if err := ir.readFull(data); err != nil {
		return err
	}

	if e.flags&blockUnencrypted == 0 {
		ir.d.Decrypt(e.offset/16, data)
	}

	want := ir.sectors * SectorSize
	if len(data) == want {
		ir.buf = data

		return nil
	}

	if err := ir.lz.Reset(bytes.NewReader(data)); err != nil {
		return fmt.Errorf("%w: block at %d: %w", ErrCorrupt, e.offset, err)
	}

	out := make([]byte, want)
	if _, err := io.ReadFull(&ir.lz, out); err != nil {
		return fmt.Errorf("%w: block at %d is less than %d bytes: %w", ErrCorrupt, e.offset, want, noEOF(err))
	}

	// The block must end there, and properly
	switch n, err := ir.lz.Read(make([]byte, 1)); {
	case n != 0:
		return fmt.Errorf("%w: block at %d is more than %d bytes", ErrCorrupt, e.offset, want)
	case !errors.Is(err, io.EOF):
		return fmt.Errorf("%w: block at %d: %w", ErrCorrupt, e.offset, err)
	}

	ir.buf = out

	return nil
}

// noEOF stops missing data looking like the end of the image.
func noEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}

	return err
}
