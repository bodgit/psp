package ps1

import (
	"bytes"
	"compress/gzip"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha1" //nolint:gosec
	"encoding/binary"
	"testing"

	"github.com/chmike/cmac-go"
)

// EncryptLoader is the reverse of decryptLoader, with extra bytes before the
// ELF as Sony's have.
func EncryptLoader(t *testing.T, elf, key []byte, extra int, compress bool) []byte {
	t.Helper()

	body, flags := elf, byte(0)
	if compress {
		body, flags = gzipped(t, elf), loaderGzip
	}

	padded := (len(body) + aes.BlockSize - 1) &^ (aes.BlockSize - 1)

	b := make([]byte, loaderHeaderSize+extra+padded)
	copy(b, loaderMagic)
	copy(b[loaderHeaderSize+extra:], body)

	b[loaderFlagsOffset] = flags

	for offset, v := range map[int]int{
		loaderELFSizeOffset:      len(elf),
		loaderSizeOffset:         len(b),
		loaderMetadataOffset:     len(body),
		loaderMetadataOffset + 4: loaderPrefixSize + extra,
		loaderTagOffset:          loaderTag,
	} {
		binary.LittleEndian.PutUint32(b[offset:], uint32(v)) //nolint:gosec
	}

	scrambleKeys(b, encryptBody(t, b, extra), key)

	return b
}

func gzipped(t *testing.T, b []byte) []byte {
	t.Helper()

	var buf bytes.Buffer

	w := gzip.NewWriter(&buf)
	if _, err := w.Write(b); err != nil {
		t.Fatal(err)
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func encryptCBC(key, data []byte) {
	iv := make([]byte, aes.BlockSize)
	cipher.NewCBCEncrypter(newCipher(key), iv).CryptBlocks(data, data) //nolint:gosec
}

// encryptBody is the reverse of loaderBody, returning its keys.
func encryptBody(t *testing.T, b []byte, extra int) []byte {
	t.Helper()

	// The encryption and CMAC keys
	keys := []byte("encryption key..CMAC key........")

	encryptCBC(keys[:aes.BlockSize], b[loaderHeaderSize+extra:])

	header := make([]byte, 0x30)
	header[0] = 1
	copy(header[0x10:], b[loaderMetadataOffset:loaderKeysEndOffset])

	mac := func(data ...[]byte) []byte {
		m, err := cmac.New(aes.NewCipher, keys[aes.BlockSize:])
		if err != nil {
			t.Fatal(err)
		}

		m.Write(bytes.Join(data, nil))

		return m.Sum(nil)
	}

	macs := append(mac(header), mac(header, b[:loaderPrefixSize], b[loaderHeaderSize:])...)

	encryptCBC([]byte(kirk1Key), keys)

	return append(keys, macs...)
}

// scrambleKeys is the reverse of loaderKeys, storing the result in b.
func scrambleKeys(b, keys, key []byte) {
	var mask []byte
	for i := range byte(9) {
		mask = append(append(mask, i), loaderKey[1:]...)
	}

	decryptCBC(newCipher([]byte(kirk7Key65)), mask)
	xor(mask, key)

	xor(keys, mask[0x50:])
	encryptCBC([]byte(kirk7Key65), keys)
	xor(keys, mask[0x10:0x50])

	id := []byte("0123456789abcdef")
	hash := sha1.Sum(bytes.Join([][]byte{ //nolint:gosec
		b[loaderTagOffset:][:4], mask[:0x10], make([]byte, 0x58), id, keys,
		b[loaderMetadataOffset:loaderKeysEndOffset], b[:loaderPrefixSize],
	}, nil))

	s := bytes.Join([][]byte{id, hash[:], keys}, nil)
	encryptCBC([]byte(kirk7Key65), s[:0x60])
	xor(s[:0x60], []byte(loaderXOR))

	first := append(bytes.Clone(s[0x24:]), s[0x10:0x20]...)
	encryptCBC([]byte(kirk7Key65), first)
	xor(first, []byte(loaderXOR))
	xor(first, key)

	copy(b[loaderKeysOffset:], first[:0x30])
	copy(b[loaderKeysEndOffset:], first[0x30:0x40])
	copy(b[loaderHashOffset:], first[0x40:])
	copy(b[loaderHashOffset+0x10:], s[0x20:0x24])
	copy(b[loaderIDOffset:], s[:0x10])
}

// SplitRepeats is splitRepeats.
var SplitRepeats = splitRepeats //nolint:gochecknoglobals

// ErrorCodes and StripBlock are errorCodes and stripBlock.
var (
	ErrorCodes = errorCodes //nolint:gochecknoglobals
	StripBlock = stripBlock //nolint:gochecknoglobals
)
