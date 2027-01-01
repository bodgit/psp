// Package vmp reads and writes VMP files, the PS1 memory cards of the PSP and
// Vita. They are SCEVMC0.VMP and SCEVMC1.VMP in the directory of a game's
// saved data.
//
// A VMP file is a plain image of a memory card after a signed header. The
// header doesn't say which game it's for. Use a package such as
// github.com/bodgit/psx to read and write the saves on the card.
package vmp

import (
	"bytes"
	"crypto/aes"
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // part of the format
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	// CardSize is the size of the image of a memory card.
	CardSize = 128 << 10
	// HeaderSize is the size of the header before it.
	HeaderSize = 0x80
	// Size is the size of a VMP file.
	Size = HeaderSize + CardSize

	magic           = "\x00PMV"
	headerPointer   = 4 // offset of HeaderSize itself
	seedOffset      = 0x0c
	seedSize        = 20
	signatureOffset = seedOffset + seedSize
)

var (
	// ErrFormat is returned for data that isn't a VMP file or, when writing,
	// a memory card.
	ErrFormat = errors.New("vmp: invalid format")
	// ErrSignature is returned for a VMP file whose signature is wrong, as
	// it's been changed or damaged.
	ErrSignature = errors.New("vmp: wrong signature")
	// ErrClosed is returned when writing after Close.
	ErrClosed = errors.New("vmp: write after close")
)

// NewReader returns a reader of the memory card in the VMP file r. It reads
// and checks the whole file first.
func NewReader(r io.Reader) (io.Reader, error) {
	// One more byte shows if it's too long
	b, err := io.ReadAll(io.LimitReader(r, Size+1))
	if err != nil {
		return nil, fmt.Errorf("vmp: %w", err)
	}

	if len(b) != Size || !bytes.HasPrefix(b, []byte(magic)) ||
		binary.LittleEndian.Uint32(b[headerPointer:]) != HeaderSize {
		return nil, ErrFormat
	}

	sum, err := signature(b)
	if err != nil {
		return nil, err
	}

	if !hmac.Equal(sum, b[signatureOffset:][:len(sum)]) {
		return nil, ErrSignature
	}

	return bytes.NewReader(b[HeaderSize:]), nil
}

type writer struct {
	w      io.Writer
	b      []byte
	closed bool
}

// NewWriter returns a writer that makes a VMP file from a memory card, which
// must be exactly CardSize bytes. Nothing is written to w until Close, which
// doesn't close w.
func NewWriter(w io.Writer) io.WriteCloser {
	b := make([]byte, HeaderSize, Size)
	copy(b, magic)
	binary.LittleEndian.PutUint32(b[headerPointer:], HeaderSize)

	// Any seed will do, so it's left as zero to always give the same file

	return &writer{w: w, b: b}
}

func (w *writer) Write(p []byte) (int, error) {
	if w.closed {
		return 0, ErrClosed
	}

	if len(w.b)+len(p) > Size {
		return 0, fmt.Errorf("%w: memory card is more than %d bytes", ErrFormat, CardSize)
	}

	w.b = append(w.b, p...)

	return len(p), nil
}

func (w *writer) Close() error {
	if w.closed {
		return nil
	}

	w.closed = true

	if len(w.b) != Size {
		return fmt.Errorf("%w: memory card is %d bytes, not %d", ErrFormat, len(w.b)-HeaderSize, CardSize)
	}

	sum, err := signature(w.b)
	if err != nil {
		return err
	}

	copy(w.b[signatureOffset:], sum)

	if _, err := w.w.Write(w.b); err != nil {
		return fmt.Errorf("vmp: %w", err)
	}

	return nil
}

// signature returns the signature of the VMP file b. It's a HMAC of the file,
// without the signature, using a key made from the seed. The method and keys
// were found by the authors of vita-mcr2vmp.
func signature(b []byte) ([]byte, error) {
	var (
		aesKey = []byte("\xab\x5a\xbc\x9f\xc1\xf4\x9d\xe6\xa0\x51\xdb\xae\xfa\x51\x88\x59")
		mask   = []byte("\xb3\x0f\xfe\xed\xb7\xdc\x5e\xb7\x13\x3d\xa6\x0d\x1b\x6b\x2c\xdc")
	)

	c, err := aes.NewCipher(aesKey)
	if err != nil {
		return nil, fmt.Errorf("vmp: %w", err)
	}

	seed := b[seedOffset:][:seedSize]
	key := make([]byte, 2*aes.BlockSize)

	c.Decrypt(key, seed)
	c.Encrypt(key[aes.BlockSize:], seed)

	for i, m := range mask {
		key[i] ^= m
	}

	key = key[:seedSize]
	for i := aes.BlockSize; i < seedSize; i++ {
		key[i] ^= seed[i]
	}

	h := hmac.New(sha1.New, key)
	h.Write(b[:signatureOffset])
	h.Write(make([]byte, sha1.Size))
	h.Write(b[signatureOffset+sha1.Size:])

	return h.Sum(nil), nil
}
