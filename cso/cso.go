// Package cso reads and writes CSO (also called CISO) files, the compressed
// form of an ISO image used by PSP custom firmware and emulators. The image is
// split into blocks which are compressed separately with DEFLATE, so any part
// of it can be read without decompressing what comes before.
//
// Only version 1 is supported, which is what pkg2zip writes with its -c
// option. Version 2 and the similar ZSO format use LZ4 and aren't supported.
package cso

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

const (
	// BlockSize is the size of the blocks Writer compresses, an ISO sector.
	BlockSize = 2048

	magic      = "CISO"
	headerSize = 24
	version    = 1
	entrySize  = 4

	// Offsets of the header's fields; the two bytes after the shift are unused.
	offHeaderSize = 4
	offSize       = 8
	offBlockSize  = 16
	offVersion    = 20
	offShift      = 21

	// storedFlag marks an index entry whose block isn't compressed. The other
	// bits are the block's offset, shifted right by the header's shift.
	storedFlag = 1 << 31
	offsetMask = storedFlag - 1

	// maxBlocks limits the memory used for the index. It allows 32 GiB images
	// with 2 KiB blocks; the largest UMD is 1.8 GB.
	maxBlocks    = 1 << 24
	maxBlockSize = 1 << 20
	maxShift     = 31
)

var (
	// ErrFormat is returned for files that aren't CSO files, or are of a kind
	// that isn't supported.
	ErrFormat = errors.New("cso: unsupported format")
	// ErrCorrupt is returned for files that are damaged.
	ErrCorrupt = errors.New("cso: corrupt file")
	// ErrSize is returned by a Writer if the image isn't the size it was
	// given, or that size isn't supported.
	ErrSize = errors.New("cso: wrong image size")
	// ErrClosed is returned when writing to a closed Writer.
	ErrClosed = errors.New("cso: writer is closed")
)

type header struct {
	size      int64 // of the image
	blockSize int64
	shift     uint
}

// blocks returns the number of blocks in the image. The last may be short.
func (h *header) blocks() int64 {
	n := h.size / h.blockSize
	if h.size%h.blockSize != 0 {
		n++
	}

	return n
}

// dataOffset returns the offset of the end of the index, which has an entry
// for each block and one for the end of the last.
func (h *header) dataOffset() int64 {
	return headerSize + (h.blocks()+1)*entrySize
}

func (h *header) marshal() []byte {
	b := make([]byte, headerSize)
	copy(b, magic)
	binary.LittleEndian.PutUint32(b[offHeaderSize:], headerSize)
	binary.LittleEndian.PutUint64(b[offSize:], uint64(h.size))           //nolint:gosec // never negative
	binary.LittleEndian.PutUint32(b[offBlockSize:], uint32(h.blockSize)) //nolint:gosec // at most maxBlockSize
	b[offVersion] = version
	b[offShift] = byte(h.shift) //nolint:gosec // at most maxShift

	return b
}

// parseHeader parses the headerSize bytes in b. The header size field is
// ignored, as some tools leave it as zero.
func parseHeader(b []byte) (*header, error) {
	if string(b[:len(magic)]) != magic {
		return nil, fmt.Errorf("%w: no CISO header", ErrFormat)
	}

	// Some tools write version 0, which is the same
	if v := b[offVersion]; v > version {
		return nil, fmt.Errorf("%w: version %d", ErrFormat, v)
	}

	size := binary.LittleEndian.Uint64(b[offSize:])
	if size > math.MaxInt64 {
		return nil, fmt.Errorf("%w: image size %d", ErrCorrupt, size)
	}

	blockSize := binary.LittleEndian.Uint32(b[offBlockSize:])
	if blockSize == 0 || blockSize&(blockSize-1) != 0 || blockSize > maxBlockSize {
		return nil, fmt.Errorf("%w: block size %d", ErrFormat, blockSize)
	}

	h := &header{size: int64(size), blockSize: int64(blockSize), shift: uint(b[offShift])}

	if h.shift > maxShift {
		return nil, fmt.Errorf("%w: index shift %d", ErrCorrupt, h.shift)
	}

	if h.blocks() > maxBlocks {
		return nil, fmt.Errorf("%w: %d blocks", ErrFormat, h.blocks())
	}

	return h, nil
}
