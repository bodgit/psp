package ps1

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1" //nolint:gosec
	"encoding/binary"
	"fmt"
	"io"
	"math"

	"github.com/chmike/cmac-go"
)

const (
	// The loader's tag selects the next three keys, which are the PSP's for
	// PS1 Classics.
	loaderTag  = 0x0daa06f0
	loaderKey  = "\xca\x26\x7d\xa2\xb9\xce\x24\x6e\xfd\x32\xa8\x97\xf4\x7c\x19\x19"
	loaderXOR  = "\x77\x32\x20\x31\xdf\x7f\x4b\x1c\x8d\xd7\xd2\xc3\x23\xa9\xf8\xa9"
	kirk7Key65 = "\xbc\xd7\xf9\xd3\x2f\xac\xf8\x47\xc0\xfb\x4d\x2f\x30\x9a\xbd\xa6"
	// PSP KIRK command 1 key.
	kirk1Key = "\x98\xc9\x40\x97\x5c\x1d\x10\xe8\x7f\xe6\x0e\xa3\xfd\x03\xa8\xba"

	loaderMagic      = "~PSP"
	elfMagic         = "\x7fELF"
	loaderHeaderSize = 0x150

	// Offsets in the loader's header.
	loaderFlagsOffset    = 0x06
	loaderELFSizeOffset  = 0x28
	loaderSizeOffset     = 0x2c
	loaderKeysOffset     = 0x80 // the last 16 bytes are at loaderKeysEndOffset
	loaderMetadataOffset = 0xb0
	loaderKeysEndOffset  = 0xc0
	loaderTagOffset      = 0xd0
	loaderHashOffset     = 0x12c
	loaderIDOffset       = 0x140

	loaderPrefixSize = loaderKeysOffset
	loaderKeysSize   = 0x40
	loaderGzip       = 1 // flag, set if the ELF is compressed
)

// decryptLoader returns the ELF in b, a PS1 Classic's DATA.PSP. It's encrypted
// with the game's own key, which custom firmware can't supply for a converted
// game, whereas it runs the ELF as it is.
//
// The steps and keys are those documented by PPSSPP's PrxDecrypter.cpp, where
// this is a type 5 PRX, and by libkirk.
func decryptLoader(b, key []byte) ([]byte, error) {
	if len(b) < loaderHeaderSize {
		return nil, fmt.Errorf("%w: template DATA.PSP is truncated", ErrFormat)
	}

	if tag := binary.LittleEndian.Uint32(b[loaderTagOffset:]); tag != loaderTag {
		return nil, fmt.Errorf("%w: template DATA.PSP has unknown tag %#08x", ErrFormat, tag)
	}

	keys, err := loaderKeys(b, key)
	if err != nil {
		return nil, err
	}

	body, err := loaderBody(b, keys)
	if err != nil {
		return nil, err
	}

	size := int64(binary.LittleEndian.Uint32(b[loaderELFSizeOffset:]))
	if size > maxTemplateSize {
		return nil, fmt.Errorf("%w: template DATA.PSP is %d bytes when decompressed", ErrFormat, size)
	}

	if binary.LittleEndian.Uint16(b[loaderFlagsOffset:])&loaderGzip != 0 {
		if body, err = gunzip(body, size); err != nil {
			return nil, err
		}
	}

	if int64(len(body)) != size || !bytes.HasPrefix(body, []byte(elfMagic)) {
		return nil, fmt.Errorf("%w: template DATA.PSP isn't an ELF file", ErrFormat)
	}

	return body, nil
}

func gunzip(b []byte, size int64) ([]byte, error) {
	r, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("%w: template DATA.PSP: %w", ErrFormat, err)
	}

	// There's padding after it
	r.Multistream(false)

	// One more byte shows if it's longer than it should be
	b, err = io.ReadAll(io.LimitReader(r, size+1))
	if err != nil {
		return nil, fmt.Errorf("%w: template DATA.PSP: %w", ErrFormat, err)
	}

	return b, nil
}

// loaderKeys returns the header for KIRK command 1 that the loader's header is
// a scrambled version of.
func loaderKeys(b, key []byte) ([]byte, error) {
	block := newCipher([]byte(kirk7Key65))

	const maskSize = aes.BlockSize + 2*loaderKeysSize

	mask := make([]byte, 0, maskSize)
	for i := range byte(maskSize / aes.BlockSize) {
		mask = append(append(mask, i), loaderKey[1:]...)
	}

	decryptCBC(block, mask)
	xor(mask, key)

	// The parts are 16 bytes of ID, the hash and then the keys
	const hash, keys = 0x10, 0x10 + sha1.Size

	s := bytes.Clone(b[loaderIDOffset:loaderHeaderSize])
	s = append(s, b[loaderHashOffset:loaderIDOffset]...)
	s = append(s, b[loaderKeysOffset:loaderMetadataOffset]...)
	s = append(s, b[loaderKeysEndOffset:loaderTagOffset]...)

	// First the keys followed by the start of the hash
	first := append(bytes.Clone(s[keys:]), s[hash:hash+aes.BlockSize]...)
	xor(first, []byte(loaderXOR))
	xor(first, key)
	decryptCBC(block, first)
	copy(s[keys:], first[:loaderKeysSize])
	copy(s[hash:], first[loaderKeysSize:])

	// Then everything but the last four bytes
	second := s[:len(s)&^(aes.BlockSize-1)]
	xor(second, []byte(loaderXOR))
	decryptCBC(block, second)

	h := sha1.New() //nolint:gosec
	h.Write(b[loaderTagOffset:][:4])
	h.Write(mask[:aes.BlockSize])
	h.Write(make([]byte, loaderHashOffset-loaderTagOffset-4))
	h.Write(s[:hash])
	h.Write(s[keys:])
	h.Write(b[loaderMetadataOffset:loaderKeysEndOffset])
	h.Write(b[:loaderPrefixSize])

	if !bytes.Equal(h.Sum(nil), s[hash:keys]) {
		return nil, fmt.Errorf("%w: template DATA.PSP isn't encrypted with the game's key", ErrFormat)
	}

	out := s[keys:]
	xor(out, mask[aes.BlockSize:][:loaderKeysSize])
	decryptCBC(block, out)
	xor(out, mask[aes.BlockSize+loaderKeysSize:])

	return out, nil
}

// loaderBody decrypts everything after the header, as KIRK command 1 does. keys
// are an encryption and a CMAC key, both encrypted, and then the CMACs of the
// header and of everything.
func loaderBody(b, keys []byte) ([]byte, error) {
	const (
		encrypted = 2 * aes.BlockSize
		headerMAC = encrypted
		dataMAC   = headerMAC + aes.BlockSize
		metadata  = 0x10
	)

	metadataBytes := b[loaderMetadataOffset:loaderKeysEndOffset]
	size := int64(binary.LittleEndian.Uint32(metadataBytes))
	padded := (size + aes.BlockSize - 1) &^ (aes.BlockSize - 1)

	// Counts the start of the loader's header, but not the rest of it. What
	// comes before the ELF is only there to be covered by the CMAC.
	start := int64(binary.LittleEndian.Uint32(metadataBytes[4:])) - loaderPrefixSize

	if start < 0 || start+padded > int64(len(b)-loaderHeaderSize) {
		return nil, fmt.Errorf("%w: template DATA.PSP is truncated", ErrFormat)
	}

	keys = bytes.Clone(keys)
	decryptCBC(newCipher([]byte(kirk1Key)), keys[:encrypted])

	// Only the part of the header that is covered by the CMACs
	header := make([]byte, 0x30)
	header[0] = 1
	copy(header[metadata:], metadataBytes)

	body := bytes.Clone(b[loaderHeaderSize:][:start+padded])

	for offset, data := range map[int][]byte{
		headerMAC: header,
		dataMAC:   bytes.Join([][]byte{header, b[:loaderPrefixSize], body}, nil),
	} {
		m, err := cmac.New(aes.NewCipher, keys[aes.BlockSize:encrypted])
		if err != nil {
			return nil, fmt.Errorf("ps1: %w", err)
		}

		m.Write(data)

		if !bytes.Equal(m.Sum(nil), keys[offset:][:aes.BlockSize]) {
			return nil, fmt.Errorf("%w: template DATA.PSP is corrupt", ErrFormat)
		}
	}

	body = body[start:]
	decryptCBC(newCipher(keys[:aes.BlockSize]), body)

	return body[:size], nil
}

// newCipher returns the AES cipher for a 16-byte key.
func newCipher(key []byte) cipher.Block {
	b, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}

	return b
}

func decryptCBC(b cipher.Block, data []byte) {
	cipher.NewCBCDecrypter(b, make([]byte, aes.BlockSize)).CryptBlocks(data, data)
}

// xor applies key to b, repeated if it is shorter.
func xor(b, key []byte) {
	for i := range b {
		b[i] ^= key[i%len(key)]
	}
}

const (
	// MIPS instructions, each with a register and a 16-bit constant.
	mipsLUI = 0x3c000000 // load upper half
	mipsORI = 0x34000000 // set lower half
	mipsReg = 0x1f

	mipsSize = 4
	// mipsWindow is how many instructions apart the two are at most.
	mipsWindow = 4
)

// sizeCheck is where the loader has the size of DATA.PSAR, as it doesn't start
// the game if that has changed. Each is the offset of an instruction, for the
// upper and lower halves.
type sizeCheck struct {
	upper, lower int
}

// findSizeCheck returns where the loader checks for the given size.
func findSizeCheck(loader []byte, psar int64) (sizeCheck, error) {
	if psar > math.MaxUint32 {
		return sizeCheck{}, fmt.Errorf("%w: template is too large", ErrFormat)
	}

	size := uint32(psar) //nolint:gosec

	var found []sizeCheck

	le := binary.LittleEndian

	for i := 0; i+mipsSize <= len(loader); i += mipsSize {
		upper := le.Uint32(loader[i:])
		reg := upper >> 16 & mipsReg

		if upper != mipsLUI|reg<<16|size>>16 {
			continue
		}

		// Sets the lower half of the same register
		want := mipsORI | reg<<21 | reg<<16 | size&0xffff

		for j := i + mipsSize; j <= i+mipsWindow*mipsSize && j+mipsSize <= len(loader); j += mipsSize {
			if le.Uint32(loader[j:]) == want {
				found = append(found, sizeCheck{i, j})
			}
		}
	}

	if len(found) != 1 {
		return sizeCheck{}, fmt.Errorf("%w: template DATA.PSP checks the size %d times, not once", ErrFormat, len(found))
	}

	return found[0], nil
}

// set changes the size the loader checks for.
func (c sizeCheck) set(loader []byte, size uint32) {
	le := binary.LittleEndian

	le.PutUint16(loader[c.upper:], uint16(size>>16))
	le.PutUint16(loader[c.lower:], uint16(size)) //nolint:gosec
}
