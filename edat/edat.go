// Package edat decrypts EDAT files, found in the packages of PSP themes and
// downloadable content, and derives the keys pkg2zip writes for PC Engine, Neo
// Geo and PS1 games.
package edat

import (
	"bytes"
	"crypto/aes"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/bodgit/psp/internal/amctrl"
)

var (
	// ErrFormat is returned for files that aren't in a supported format.
	ErrFormat = errors.New("edat: unsupported format")
	// ErrCorrupt is returned for files that are damaged.
	ErrCorrupt = errors.New("edat: corrupt file")
)

// EDAT layout: the offset of a PGD header is in the byte at edatPGDOffset. The
// data follows that header, encrypted in blocks of aes.BlockSize.
const (
	edatPGDOffset = 0x0c
	pgdDataSize   = 0x44
	pgdDataOffset = 0x4c
	keySize       = 0x10
)

// Decrypt decrypts an EDAT file, such as those in DLC packages and the
// PTF file in a theme package, returning the file it holds, as pkg2zip writes
// in place of the file. It doesn't check the EDAT's signatures.
func Decrypt(edat []byte) ([]byte, error) {
	if len(edat) <= edatPGDOffset {
		return nil, fmt.Errorf("%w: EDAT is %d bytes", ErrCorrupt, len(edat))
	}

	offset := int(edat[edatPGDOffset])
	if len(edat) < offset+PGDSize {
		return nil, fmt.Errorf("%w: EDAT is %d bytes", ErrCorrupt, len(edat))
	}

	h := bytes.Clone(edat[offset : offset+PGDSize])
	data := edat[offset+PGDSize:]

	if err := checkPGD(h); err != nil {
		return nil, err
	}

	mac, err := amctrl.CMAC(h[:0x70])
	if err != nil {
		return nil, err
	}

	d, err := amctrl.NewDecrypter(false, mac, h, 0x70, 0x10)
	if err != nil {
		return nil, err
	}

	d.Decrypt(0, h[0x30:0x60])

	if o := binary.LittleEndian.Uint32(h[pgdDataOffset:]); o != PGDSize {
		return nil, fmt.Errorf("%w: EDAT data offset %d", ErrFormat, o)
	}

	size := uint64(binary.LittleEndian.Uint32(h[pgdDataSize:]))

	padded := (size + aes.BlockSize - 1) / aes.BlockSize * aes.BlockSize
	if padded > uint64(len(data)) {
		return nil, fmt.Errorf("%w: EDAT data is %d bytes, want %d", ErrCorrupt, len(data), padded)
	}

	// The data key comes from the header as just decrypted
	if d, err = amctrl.NewDecrypter(false, mac, h, 0x70, 0x30); err != nil {
		return nil, err
	}

	out := bytes.Clone(data[:padded])
	d.Decrypt(0, out)

	return out[:size], nil
}

// DecryptKey decrypts a PSP-KEY.EDAT, returning the 16-byte key it holds, as
// pkg2zip writes in place of the file.
func DecryptKey(edat []byte) ([]byte, error) {
	key, err := Decrypt(edat)
	if err != nil {
		return nil, fmt.Errorf("PSP-KEY.EDAT: %w", err)
	}

	if len(key) != keySize {
		return nil, fmt.Errorf("%w: PSP-KEY.EDAT holds %d bytes", ErrFormat, len(key))
	}

	return key, nil
}

// checkPGD checks the start of a PGD header is of the supported type.
func checkPGD(pgd []byte) error {
	if !bytes.Equal(pgd[:4], []byte("\x00PGD")) {
		return fmt.Errorf("%w: no PGD header", ErrFormat)
	}

	keyIndex, drmType := binary.LittleEndian.Uint32(pgd[4:]), binary.LittleEndian.Uint32(pgd[8:])
	if keyIndex != 1 || drmType != 1 {
		return fmt.Errorf("%w: PGD key index %d, DRM type %d", ErrFormat, keyIndex, drmType)
	}

	return nil
}

// PGDSize is the size of the PGD header PS1Keys reads.
const PGDSize = 0x90

// PS1Keys returns the 16-byte KEYS.BIN pkg2zip writes beside a PS1 Classic's
// EBOOT.PBP, derived from the PGD header that follows its PSISOIMG or
// PSTITLEIMG header.
func PS1Keys(pgd []byte) ([]byte, error) {
	if len(pgd) < PGDSize {
		return nil, fmt.Errorf("%w: PGD header is %d bytes", ErrCorrupt, len(pgd))
	}

	if err := checkPGD(pgd); err != nil {
		return nil, err
	}

	mac, err := amctrl.CMAC(pgd[:0x70])
	if err != nil {
		return nil, err
	}

	return amctrl.PGDKey(mac, pgd[0x70:0x80])
}
