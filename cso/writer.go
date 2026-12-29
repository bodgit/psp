package cso

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"io"
)

// Writer writes an image as a CSO file.
type Writer struct {
	w     io.WriteSeeker
	base  int64 // where the file starts in w
	hdr   header
	pos   int64    // length of the file so far
	left  int64    // image bytes still to be written
	index []uint32 // of the blocks so far
	block []byte   // the current block, until it is full
	comp  bytes.Buffer
	fw    *flate.Writer
	err   error // sticky, ErrClosed once closed
}

// NewWriter returns a Writer for an image of size bytes, using the best
// compression. See NewWriterLevel.
func NewWriter(w io.WriteSeeker, size int64) (*Writer, error) {
	return NewWriterLevel(w, size, flate.BestCompression)
}

// NewWriterLevel returns a Writer for an image of size bytes, using one of
// compress/flate's compression levels. Exactly size bytes must be written,
// followed by a call to Close.
//
// The file starts at w's current position. Its index comes before the image
// and is only known once that has been written, so space is left for it, and
// Close seeks back to fill it in. Until then w doesn't hold a valid file.
func NewWriterLevel(w io.WriteSeeker, size int64, level int) (*Writer, error) {
	cw := &Writer{
		w:     w,
		hdr:   header{size: size, blockSize: BlockSize},
		left:  size,
		block: make([]byte, 0, BlockSize),
	}

	if size < 0 || cw.hdr.blocks() > maxBlocks {
		return nil, fmt.Errorf("%w: %d bytes", ErrSize, size)
	}

	cw.hdr.shift = shift(&cw.hdr)

	var err error
	if cw.fw, err = flate.NewWriter(&cw.comp, level); err != nil {
		return nil, fmt.Errorf("cso: %w", err)
	}

	if cw.base, err = w.Seek(0, io.SeekCurrent); err != nil {
		return nil, fmt.Errorf("cso: %w", err)
	}

	cw.index = make([]uint32, 0, cw.hdr.blocks()+1)

	if err := cw.write(make([]byte, cw.hdr.dataOffset())); err != nil {
		return nil, err
	}

	return cw, nil
}

// shift returns the smallest shift with which every offset fits in the index
// even if nothing can be compressed. It is zero for anything under 2 GiB,
// which includes every UMD.
func shift(h *header) uint {
	for s := uint(0); ; s++ {
		// Every block, and the end of the last, may need padding
		padding := (h.blocks() + 1) * (1<<s - 1)
		if (h.dataOffset()+h.size+padding)>>s <= offsetMask {
			return s
		}
	}
}

// Write writes part of the image. It fails without writing anything if that
// would make the image larger than the size given to NewWriter.
func (cw *Writer) Write(p []byte) (int, error) {
	if cw.err != nil {
		return 0, cw.err
	}

	if int64(len(p)) > cw.left {
		return 0, fmt.Errorf("%w: more than %d bytes written", ErrSize, cw.hdr.size)
	}

	n := 0

	for n < len(p) {
		c := min(len(p)-n, BlockSize-len(cw.block))
		cw.block = append(cw.block, p[n:n+c]...)
		n += c
		cw.left -= int64(c)

		if len(cw.block) == BlockSize || cw.left == 0 {
			if cw.err = cw.flush(); cw.err != nil {
				return n, cw.err
			}
		}
	}

	return n, nil
}

// Close writes the header and index, leaving the underlying writer positioned
// at the end of the file. It doesn't close the underlying writer. It fails if
// the image is smaller than the size given to NewWriter, or if an earlier
// write failed.
func (cw *Writer) Close() error {
	if cw.err != nil {
		return cw.err
	}

	cw.err = ErrClosed

	if cw.left != 0 {
		return fmt.Errorf("%w: %d of %d bytes missing", ErrSize, cw.left, cw.hdr.size)
	}

	if err := cw.mark(0); err != nil {
		return err
	}

	b := cw.hdr.marshal()
	for _, e := range cw.index {
		b = binary.LittleEndian.AppendUint32(b, e)
	}

	end := cw.pos

	if _, err := cw.w.Seek(cw.base, io.SeekStart); err != nil {
		return fmt.Errorf("cso: %w", err)
	}

	if err := cw.write(b); err != nil {
		return err
	}

	if _, err := cw.w.Seek(cw.base+end, io.SeekStart); err != nil {
		return fmt.Errorf("cso: %w", err)
	}

	return nil
}

// flush writes the current block, compressed if that makes it smaller.
func (cw *Writer) flush() error {
	cw.comp.Reset()
	cw.fw.Reset(&cw.comp)

	if _, err := cw.fw.Write(cw.block); err != nil {
		return fmt.Errorf("cso: %w", err)
	}

	if err := cw.fw.Close(); err != nil {
		return fmt.Errorf("cso: %w", err)
	}

	b, flag := cw.comp.Bytes(), uint32(0)
	if len(b) >= len(cw.block) {
		b, flag = cw.block, storedFlag
	}

	if err := cw.mark(flag); err != nil {
		return err
	}

	cw.block = cw.block[:0]

	return cw.write(b)
}

// mark adds an index entry for the current position, first padding the file
// so that the position can be shifted without losing any bits.
func (cw *Writer) mark(flag uint32) error {
	if pad := -cw.pos & (1<<cw.hdr.shift - 1); pad != 0 {
		if err := cw.write(make([]byte, pad)); err != nil {
			return err
		}
	}

	cw.index = append(cw.index, uint32(cw.pos>>cw.hdr.shift)|flag) //nolint:gosec // see shift

	return nil
}

func (cw *Writer) write(b []byte) error {
	n, err := cw.w.Write(b)
	cw.pos += int64(n)

	if err != nil {
		return fmt.Errorf("cso: %w", err)
	}

	return nil
}
