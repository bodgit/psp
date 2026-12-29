package cso

import (
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
)

// Reader reads the image held in a CSO file. It implements io.Reader,
// io.Seeker and io.ReaderAt. ReadAt may be called concurrently; Read and Seek
// share a position, so may not.
type Reader struct {
	sr *io.SectionReader // over image
}

// NewReader returns a Reader for the CSO file read from r, which must start
// at offset zero. It reads the file's header and index before returning.
//
// CSO files have no checksums, so damage isn't always detected.
func NewReader(r io.ReaderAt) (*Reader, error) {
	b := make([]byte, headerSize)
	if err := readFullAt(r, b, 0); err != nil {
		return nil, err
	}

	h, err := parseHeader(b)
	if err != nil {
		return nil, err
	}

	// The buffer grows as the index is read, so a damaged size can't make it
	// much larger than the file
	want := h.dataOffset() - headerSize

	b, err = io.ReadAll(io.NewSectionReader(r, headerSize, want))
	if err != nil {
		return nil, fmt.Errorf("cso: reading index: %w", err)
	}

	if int64(len(b)) != want {
		return nil, fmt.Errorf("%w: index is truncated", ErrCorrupt)
	}

	im := &image{r: r, hdr: h, index: make([]uint32, len(b)/entrySize), cached: -1}
	for i := range im.index {
		im.index[i] = binary.LittleEndian.Uint32(b[i*entrySize:])
	}

	pos := h.dataOffset()

	for i := range im.index {
		off := im.offset(int64(i))
		if off < pos {
			return nil, fmt.Errorf("%w: block %d at offset %d is before %d", ErrCorrupt, i, off, pos)
		}

		pos = off
	}

	return &Reader{io.NewSectionReader(im, 0, h.size)}, nil
}

// Size returns the size of the image.
func (r *Reader) Size() int64 {
	return r.sr.Size()
}

// Read implements io.Reader.
func (r *Reader) Read(p []byte) (int, error) {
	return r.sr.Read(p) //nolint:wrapcheck
}

// Seek implements io.Seeker.
func (r *Reader) Seek(offset int64, whence int) (int64, error) {
	return r.sr.Seek(offset, whence) //nolint:wrapcheck
}

// ReadAt implements io.ReaderAt.
func (r *Reader) ReadAt(p []byte, off int64) (int, error) {
	return r.sr.ReadAt(p, off) //nolint:wrapcheck
}

// image is the uncompressed image.
type image struct {
	r     io.ReaderAt
	hdr   *header
	index []uint32

	mu     sync.Mutex // guards the rest
	buf    []byte     // the last block read
	cached int64      // its number, or -1
	fr     io.ReadCloser
}

// ReadAt implements io.ReaderAt.
func (im *image) ReadAt(p []byte, off int64) (int, error) {
	im.mu.Lock()
	defer im.mu.Unlock()

	n := 0

	for n < len(p) {
		if off >= im.hdr.size {
			return n, io.EOF
		}

		if err := im.load(off / im.hdr.blockSize); err != nil {
			return n, err
		}

		c := copy(p[n:], im.buf[off%im.hdr.blockSize:])
		n += c
		off += int64(c)
	}

	return n, nil
}

// offset returns the offset in the file of block i.
func (im *image) offset(i int64) int64 {
	return int64(im.index[i]&offsetMask) << im.hdr.shift
}

// load reads block i into buf.
func (im *image) load(i int64) error {
	if i == im.cached {
		return nil
	}

	im.cached = -1

	if im.buf == nil {
		im.buf = make([]byte, im.hdr.blockSize)
	}

	im.buf = im.buf[:min(im.hdr.blockSize, im.hdr.size-i*im.hdr.blockSize)]

	start, end := im.offset(i), im.offset(i+1)

	if im.index[i]&storedFlag != 0 {
		if end-start < int64(len(im.buf)) {
			return fmt.Errorf("%w: block %d is only %d bytes", ErrCorrupt, i, end-start)
		}

		if err := readFullAt(im.r, im.buf, start); err != nil {
			return err
		}
	} else if err := im.inflate(io.NewSectionReader(im.r, start, end-start)); err != nil {
		return fmt.Errorf("block %d: %w", i, err)
	}

	im.cached = i

	return nil
}

// inflate fills buf from the compressed block sr, which may have padding
// after it.
func (im *image) inflate(sr *io.SectionReader) error {
	if im.fr == nil {
		im.fr = flate.NewReader(sr)
	} else if err := im.fr.(flate.Resetter).Reset(sr, nil); err != nil { //nolint:forcetypeassert // documented
		return fmt.Errorf("cso: %w", err)
	}

	if _, err := io.ReadFull(im.fr, im.buf); err != nil {
		var ce flate.CorruptInputError

		if errors.As(err, &ce) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return fmt.Errorf("%w: %w", ErrCorrupt, noEOF(err))
		}

		return fmt.Errorf("cso: %w", err)
	}

	return nil
}

// noEOF stops a truncated block looking like the end of the image.
func noEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}

	return err
}

// readFullAt fills b from r at off, failing with ErrCorrupt if r is too short.
func readFullAt(r io.ReaderAt, b []byte, off int64) error {
	n, err := r.ReadAt(b, off)

	switch {
	case n == len(b):
		return nil
	case err == nil, errors.Is(err, io.EOF):
		return fmt.Errorf("%w: %w", ErrCorrupt, io.ErrUnexpectedEOF)
	default:
		return fmt.Errorf("cso: %w", err)
	}
}
