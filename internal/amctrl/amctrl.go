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
	"encoding/hex"

	"github.com/chmike/cmac-go"
)

var (
	// PSP KIRK command 7 keys 0x38, 0x39 and 0x63
	kirk7Key38 = mustHex("12468D7E1C42209BBA5426835EB03303")
	kirk7Key39 = mustHex("C43BB6D653EE67493EA95FBC0CED6F8A")
	kirk7Key63 = mustHex("9C9B1372F8C640CF1C62F5D592DDB582")

	// PSP AMCTRL hash keys 3, 4 and 5
	amHashKey3 = mustHex("E350ED1D910A1FD029BB1C3EF34077FB")
	amHashKey4 = mustHex("135FA47CAB395BA476B8CCA98F3A0445")
	amHashKey5 = mustHex("678D7FA32A9CA0D1508AD8385E4B017E")
)

// mustHex decodes a constant hex string.
func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}

	return b
}

// CMAC returns the AES-CMAC of b with KIRK key 0x38.
func CMAC(b []byte) ([]byte, error) {
	cm, err := cmac.New(aes.NewCipher, kirk7Key38)
	if err != nil {
		return nil, err
	}

	if _, err := cm.Write(b); err != nil {
		return nil, err
	}

	return cm.Sum(nil), nil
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
func NewDecrypter(eboot bool, mac, header []byte, offset1, offset2 int) (*Decrypter, error) {
	key63, err := aes.NewCipher(kirk7Key63)
	if err != nil {
		return nil, err
	}

	key38, err := aes.NewCipher(kirk7Key38)
	if err != nil {
		return nil, err
	}

	key39, err := aes.NewCipher(kirk7Key39)
	if err != nil {
		return nil, err
	}

	tmp := bytes.Clone(header[offset1 : offset1+aes.BlockSize])
	if eboot {
		key63.Decrypt(tmp, tmp)
	}

	key38.Decrypt(tmp, tmp)

	d := &Decrypter{block: key63}

	xor(d.iv[:], mac, tmp)
	xor(d.iv[:], d.iv[:], header[offset2:offset2+aes.BlockSize])
	xor(d.iv[:], d.iv[:], amHashKey3)
	xor(d.iv[:], d.iv[:], amHashKey5)

	key39.Decrypt(d.iv[:], d.iv[:])
	xor(d.iv[:], d.iv[:], amHashKey4)

	return d, nil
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
func PGDKey(mac, b []byte) ([]byte, error) {
	block, err := aes.NewCipher(kirk7Key38)
	if err != nil {
		return nil, err
	}

	key := make([]byte, aes.BlockSize)
	block.Decrypt(key, b[:aes.BlockSize])
	xor(key, key, mac)
	xor(key, key, amHashKey3)

	return key, nil
}
