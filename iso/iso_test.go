package iso_test

import (
	"bytes"
	"crypto/sha1" //nolint:gosec
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/bodgit/psp/iso"
)

// pbp returns a PBP header giving psarOffset, followed by psar at that
// offset, or straight after the header if that's past psarOffset.
func pbp(psarOffset uint32, psar []byte) []byte {
	size := max(int(psarOffset), 0x28)

	b := make([]byte, size+len(psar))
	copy(b, "\x00PBP")
	binary.LittleEndian.PutUint32(b[0x24:], psarOffset)
	copy(b[size:], psar)

	return b
}

func TestNewReaderInvalid(t *testing.T) {
	t.Parallel()

	umd := make([]byte, 0x100)
	copy(umd, "NPUMDIMG")

	tests := map[string]struct {
		pbp  []byte
		want error
	}{
		"empty":           {nil, io.ErrUnexpectedEOF},
		"not a PBP":       {make([]byte, 0x200), iso.ErrFormat},
		"PSAR overlaps":   {pbp(0x10, umd), iso.ErrCorrupt},
		"no PSAR":         {pbp(0x28, nil), iso.ErrFormat},
		"PSAR past end":   {pbp(0x30, nil)[:0x28], iso.ErrCorrupt},
		"not NPUMDIMG":    {pbp(0x30, make([]byte, 0x100)), iso.ErrFormat},
		"truncated PSAR":  {pbp(0x30, umd[:0x80]), io.ErrUnexpectedEOF},
		"0 block sectors": {pbp(0x30, umd), iso.ErrFormat},
	}

	for name, tt := range tests {
		// The PBP is read sequentially, so it must fail without needing to seek
		if _, err := iso.NewReader(bytes.NewReader(tt.pbp), int64(len(tt.pbp))); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", name, err, tt.want)
		}
	}
}

// The conversion can only be tested end to end against a real game. Set
// PSP_TEST_EBOOT to an EBOOT.PBP from the PlayStation Store, and optionally
// PSP_TEST_ISO_SHA1 to the SHA-1 of its ISO image, for example from the
// No-Intro Decrypted dat.
func TestReaderSample(t *testing.T) {
	t.Parallel()

	name := os.Getenv("PSP_TEST_EBOOT")
	if name == "" {
		t.Skip("PSP_TEST_EBOOT not set")
	}

	f, err := os.Open(name) //nolint:gosec // chosen by whoever runs the test
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	fi, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}

	ir, err := iso.NewReader(f, fi.Size())
	if err != nil {
		t.Fatal(err)
	}

	h := sha1.New() //nolint:gosec

	n, err := io.Copy(h, ir)
	if err != nil {
		t.Fatal(err)
	}

	if n != ir.Size() {
		t.Errorf("read %d bytes, Size reports %d", n, ir.Size())
	}

	if n%iso.SectorSize != 0 {
		t.Errorf("image of %d bytes isn't whole sectors", n)
	}

	if want := os.Getenv("PSP_TEST_ISO_SHA1"); want != "" {
		if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, want) {
			t.Errorf("SHA-1 %s, want %s", got, want)
		}
	}
}
