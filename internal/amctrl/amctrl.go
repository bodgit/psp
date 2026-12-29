// Package amctrl implements the parts of the PSP's AMCTRL encryption used by
// PGD files and NPUMDIMG images.
//
// It is a port of pkg2zip (public domain).
package amctrl

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"

	"github.com/chmike/cmac-go"
)

const (
	// PSP KIRK command 7 keys 0x38, 0x39 and 0x63.
	kirk7Key38 = "\x12\x46\x8d\x7e\x1c\x42\x20\x9b\xba\x54\x26\x83\x5e\xb0\x33\x03"
	kirk7Key39 = "\xc4\x3b\xb6\xd6\x53\xee\x67\x49\x3e\xa9\x5f\xbc\x0c\xed\x6f\x8a"
	kirk7Key63 = "\x9c\x9b\x13\x72\xf8\xc6\x40\xcf\x1c\x62\xf5\xd5\x92\xdd\xb5\x82"

	// PSP AMCTRL hash keys 3, 4 and 5.
	amHashKey3 = "\xe3\x50\xed\x1d\x91\x0a\x1f\xd0\x29\xbb\x1c\x3e\xf3\x40\x77\xfb"
	amHashKey4 = "\x13\x5f\xa4\x7c\xab\x39\x5b\xa4\x76\xb8\xcc\xa9\x8f\x3a\x04\x45"
	amHashKey5 = "\x67\x8d\x7f\xa3\x2a\x9c\xa0\xd1\x50\x8a\xd8\x38\x5e\x4b\x01\x7e"
)

// newCipher returns the AES cipher for one of the keys above, which are all
// valid so it can't fail.
func newCipher(key string) cipher.Block {
	b, err := aes.NewCipher([]byte(key))
	if err != nil {
		panic(err)
	}

	return b
}

// CMAC returns the AES-CMAC of b with KIRK key 0x38.
func CMAC(b []byte) []byte {
	cm, err := cmac.New(aes.NewCipher, []byte(kirk7Key38))
	if err != nil {
		panic(err) // As with newCipher
	}

	_, _ = cm.Write(b) // A hash.Hash never returns an error

	return cm.Sum(nil)
}

// Decrypter decrypts data encrypted with the PSP's AMCTRL scheme.
type Decrypter struct {
	block cipher.Block
	iv    [aes.BlockSize]byte
}

func xor(dst, a, b []byte) {
	for i := range dst {
		dst[i] = a[i] ^ b[i]
	}
}

// NewDecrypter derives the key and IV from the 16 bytes at offset1 and
// offset2 in header and the header's mac. offset1 is first decrypted with
// KIRK key 0x63 for an EBOOT.PBP.
func NewDecrypter(eboot bool, mac, header []byte, offset1, offset2 int) *Decrypter {
	key63, key38, key39 := newCipher(kirk7Key63), newCipher(kirk7Key38), newCipher(kirk7Key39)

	tmp := bytes.Clone(header[offset1 : offset1+aes.BlockSize])
	if eboot {
		key63.Decrypt(tmp, tmp)
	}

	key38.Decrypt(tmp, tmp)

	d := &Decrypter{block: key63}

	xor(d.iv[:], mac, tmp)
	xor(d.iv[:], d.iv[:], header[offset2:offset2+aes.BlockSize])
	xor(d.iv[:], d.iv[:], []byte(amHashKey3))
	xor(d.iv[:], d.iv[:], []byte(amHashKey5))

	key39.Decrypt(d.iv[:], d.iv[:])
	xor(d.iv[:], d.iv[:], []byte(amHashKey4))

	return d
}

// Decrypt decrypts b in place, starting from block index. len(b) must be a
// multiple of the AES block size.
func (d *Decrypter) Decrypt(index uint32, b []byte) {
	var prev, block, out [aes.BlockSize]byte

	if index != 0 {
		copy(prev[:12], d.iv[:12])
		binary.LittleEndian.PutUint32(prev[12:], index)
	}

	block = d.iv
	binary.LittleEndian.PutUint32(block[12:], index)

	for i := 0; i < len(b); i += aes.BlockSize {
		binary.LittleEndian.PutUint32(block[12:], binary.LittleEndian.Uint32(block[12:])+1)
		d.block.Decrypt(out[:], block[:])

		chunk := b[i : i+aes.BlockSize]
		xor(chunk, chunk, prev[:])
		xor(chunk, chunk, out[:])

		prev = block
	}
}

// PGDKey returns the key of a PGD file from its header's mac and the 16
// encrypted bytes that follow what the mac covers.
func PGDKey(mac, b []byte) []byte {
	key := make([]byte, aes.BlockSize)
	newCipher(kirk7Key38).Decrypt(key, b[:aes.BlockSize])
	xor(key, key, mac)
	xor(key, key, []byte(amHashKey3))

	return key
}
