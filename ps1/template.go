package ps1

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/bodgit/psp/edat"
	"github.com/bodgit/psp/pbp"
)

const (
	// maxTemplateSize bounds each part read from a template, which are tens
	// of KiB.
	maxTemplateSize = 4 << 20

	// The start data has a header giving its size, a PNG shown while the
	// game starts, and a PGD file.
	startMagic            = "STARTDAT"
	startHeaderSizeOffset = 0x10
	startImageSizeOffset  = 0x14
	startMinSize          = 0x50
	pgdMagic              = "\x00PGD"
)

// Template holds the parts of a PS1 Classic that are the same for any game.
type Template struct {
	loader []byte    // DATA.PSP, decrypted
	check  sizeCheck // in loader
	start  []byte    // the start data
	pgd    int       // offset of the PGD file in start
}

// NewTemplate reads a template from r, the EBOOT.PBP of a PS1 Classic from the
// PlayStation Store, which is size bytes long. It must be a game on a single
// disc. Nothing of the game itself is used other than its key, to decrypt the
// program that starts the emulator.
func NewTemplate(r io.ReaderAt, size int64) (*Template, error) {
	b := make([]byte, pbp.HeaderSize)
	if err := readFullAt(r, b, 0); err != nil {
		return nil, err
	}

	h, err := pbp.ParseHeader(b)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	}

	t := new(Template)

	if t.loader, t.check, err = readLoader(r, h, size); err != nil {
		return nil, err
	}

	if t.start, err = readStart(r, h, size); err != nil {
		return nil, err
	}

	header := int64(binary.LittleEndian.Uint32(t.start[startHeaderSizeOffset:]))
	image := int64(binary.LittleEndian.Uint32(t.start[startImageSizeOffset:]))

	if header+image+int64(len(pgdMagic)) > int64(len(t.start)) {
		return nil, fmt.Errorf("%w: template start data is truncated", ErrFormat)
	}

	t.pgd = int(header + image)
	if !bytes.HasPrefix(t.start[t.pgd:], []byte(pgdMagic)) {
		return nil, fmt.Errorf("%w: template start data has no PGD", ErrFormat)
	}

	return t, nil
}

// readLoader returns the decrypted DATA.PSP and where it checks the size of
// DATA.PSAR.
func readLoader(r io.ReaderAt, h *pbp.Header, size int64) ([]byte, sizeCheck, error) {
	encrypted, err := readEncryptedLoader(r, h, size)
	if err != nil {
		return nil, sizeCheck{}, err
	}

	key, err := readKey(r, h)
	if err != nil {
		return nil, sizeCheck{}, err
	}

	loader, err := decryptLoader(encrypted, key)
	if err != nil {
		return nil, sizeCheck{}, err
	}

	_, psar, err := h.Bounds(pbp.DataPSAR, size)
	if err != nil {
		return nil, sizeCheck{}, fmt.Errorf("%w: %w", ErrFormat, err)
	}

	check, err := findSizeCheck(loader, psar)

	return loader, check, err
}

// readKey returns the key of the template's game.
func readKey(r io.ReaderAt, h *pbp.Header) ([]byte, error) {
	b := make([]byte, edat.PGDSize)
	if err := readFullAt(r, b, int64(h.Offsets[pbp.DataPSAR])+idOffset); err != nil {
		return nil, err
	}

	key, err := edat.PS1Keys(b)
	if err != nil {
		return nil, fmt.Errorf("%w: template: %w", ErrFormat, err)
	}

	return key, nil
}

func readEncryptedLoader(r io.ReaderAt, h *pbp.Header, size int64) ([]byte, error) {
	offset, length, err := h.Bounds(pbp.DataPSP, size)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	}

	if length < loaderSizeOffset+4 || length > maxTemplateSize {
		return nil, fmt.Errorf("%w: template DATA.PSP is %d bytes", ErrFormat, length)
	}

	b := make([]byte, length)
	if err := readFullAt(r, b, offset); err != nil {
		return nil, err
	}

	if !bytes.HasPrefix(b, []byte(loaderMagic)) {
		return nil, fmt.Errorf("%w: template DATA.PSP isn't a program", ErrFormat)
	}

	// The rest is padding
	n := int64(binary.LittleEndian.Uint32(b[loaderSizeOffset:]))
	if n < loaderSizeOffset || n > length {
		return nil, fmt.Errorf("%w: template DATA.PSP is truncated", ErrFormat)
	}

	return b[:n], nil
}

func readStart(r io.ReaderAt, h *pbp.Header, size int64) ([]byte, error) {
	offset, length, err := h.Bounds(pbp.DataPSAR, size)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	}

	b := make([]byte, startOffset+4)
	if err := readFullAt(r, b, offset); err != nil {
		return nil, err
	}

	if !bytes.HasPrefix(b, []byte(discMagic)) {
		return nil, fmt.Errorf("%w: template isn't a single-disc PS1 game", ErrFormat)
	}

	start := int64(binary.LittleEndian.Uint32(b[startOffset:]))
	if n := length - start; n < startMinSize || n > maxTemplateSize {
		return nil, fmt.Errorf("%w: template start data is %d bytes", ErrFormat, n)
	}

	b = make([]byte, length-start)
	if err := readFullAt(r, b, offset+start); err != nil {
		return nil, err
	}

	if !bytes.HasPrefix(b, []byte(startMagic)) {
		return nil, fmt.Errorf("%w: template has no start data", ErrFormat)
	}

	return b, nil
}
