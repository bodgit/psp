package edat_test

import (
	"bytes"
	"crypto/sha1" //nolint:gosec // used by the No-Intro dats
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/bodgit/psp/edat"
)

func TestDecryptInvalid(t *testing.T) {
	t.Parallel()

	data := make([]byte, 0x130)
	data[0x0c] = 0x90
	copy(data[0x90:], "\x00PGD")

	badType := bytes.Clone(data)
	binary.LittleEndian.PutUint32(badType[0x94:], 1)
	binary.LittleEndian.PutUint32(badType[0x98:], 2)

	// Decrypts to a meaningless data offset
	badHeader := bytes.Clone(badType)
	binary.LittleEndian.PutUint32(badHeader[0x98:], 1)

	noPGD := make([]byte, 0x130)
	noPGD[0x0c] = 0x90

	tests := map[string]struct {
		data []byte
		want error
	}{
		"empty":         {nil, edat.ErrCorrupt},
		"no offset":     {data[:0x0c], edat.ErrCorrupt},
		"short":         {data[:0x11f], edat.ErrCorrupt},
		"no PGD header": {noPGD, edat.ErrFormat},
		"key index 0":   {data, edat.ErrFormat},
		"DRM type 2":    {badType, edat.ErrFormat},
		"bad header":    {badHeader, edat.ErrFormat},
	}

	for name, tt := range tests {
		if _, err := edat.Decrypt(tt.data); !errors.Is(err, tt.want) {
			t.Errorf("Decrypt: %s: got %v, want %v", name, err, tt.want)
		}

		if _, err := edat.DecryptKey(tt.data); !errors.Is(err, tt.want) {
			t.Errorf("DecryptKey: %s: got %v, want %v", name, err, tt.want)
		}
	}
}

// EDAT files are signed, so decrypting one can only be tested against a real
// file. Set PSP_TEST_EDAT to one from a PSP package, and
// PSP_TEST_EDAT_SHA1 to the SHA-1 of its contents, for example from the
// No-Intro Decrypted dat.
func TestDecryptSample(t *testing.T) {
	t.Parallel()

	name, want := os.Getenv("PSP_TEST_EDAT"), os.Getenv("PSP_TEST_EDAT_SHA1")
	if name == "" || want == "" {
		t.Skip("PSP_TEST_EDAT and PSP_TEST_EDAT_SHA1 not set")
	}

	data, err := os.ReadFile(name) //nolint:gosec // chosen by whoever runs the test
	if err != nil {
		t.Fatal(err)
	}

	orig := bytes.Clone(data)

	b, err := edat.Decrypt(data)
	if err != nil {
		t.Fatal(err)
	}

	if got := fmt.Sprintf("%x", sha1.Sum(b)); !strings.EqualFold(got, want) { //nolint:gosec
		t.Errorf("got SHA-1 %s, want %s", got, want)
	}

	if !bytes.Equal(data, orig) {
		t.Error("Decrypt modified its input")
	}

	if _, err := edat.Decrypt(data[:0x120]); !errors.Is(err, edat.ErrCorrupt) {
		t.Errorf("truncated: got %v, want %v", err, edat.ErrCorrupt)
	}
}
