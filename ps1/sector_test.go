package ps1_test

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"testing"

	"github.com/bodgit/psp/pbp"
	"github.com/bodgit/psp/ps1"
)

const edcOffset = 2072

// standardBlock returns a block of valid mode 2 sectors from the start of a
// disc. Every fourth is form 2.
func standardBlock() []byte {
	b := make([]byte, blockSize)

	for i := range 16 {
		s := b[i*ps1.SectorSize:][:ps1.SectorSize]
		copy(s, "\x00\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\x00\x00\x02")
		s[14] = byte(i/10<<4 | i%10) //nolint:gosec
		s[15] = 2

		for j := range s[24:edcOffset] {
			s[24+j] = byte(i * j) //nolint:gosec
		}

		if i%4 == 3 {
			s[18], s[22] = 0x20, 0x20
			copy(s[2348:], "EDC?")
		} else {
			codes := ps1.ErrorCodes(s)
			copy(s[edcOffset:], codes[:])
		}
	}

	return b
}

// restoreBlock is the reverse of StripBlock, as the emulator does it. first is
// the address of the first sector.
func restoreBlock(b []byte, first int) {
	bcd := func(n int) byte { return byte(n/10<<4 | n%10) } //nolint:gosec

	for i := range 16 {
		s := b[i*ps1.SectorSize:][:ps1.SectorSize]
		n := first + i + 150

		copy(s, "\x00\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\x00")
		s[12], s[13], s[14] = bcd(n/75/60), bcd(n/75%60), bcd(n%75)

		if s[18]&0x20 == 0 {
			codes := ps1.ErrorCodes(s)
			copy(s[edcOffset:], codes[:])
		}
	}
}

// TestErrorCodes checks a sector of zeros, apart from the subheader.
func TestErrorCodes(t *testing.T) {
	t.Parallel()

	s := make([]byte, ps1.SectorSize)
	if got := ps1.ErrorCodes(s); !bytes.Equal(got[:], make([]byte, len(got))) {
		t.Errorf("got %x for zeros", got)
	}

	// The codes are linear, so those of the sum of two sectors are the sum of
	// their codes
	other := bytes.Clone(s)

	for i := range s[16:edcOffset] {
		s[16+i], other[16+i] = byte(i*7), byte(i>>3) //nolint:gosec
	}

	a, b := ps1.ErrorCodes(s), ps1.ErrorCodes(other)

	for i := range s {
		s[i] ^= other[i]
	}

	sum := ps1.ErrorCodes(s)
	for i := range sum {
		if sum[i] != a[i]^b[i] {
			t.Fatalf("codes differ at %d", i)
		}
	}
}

func TestStripBlock(t *testing.T) {
	t.Parallel()

	b, want := standardBlock(), standardBlock()

	for i := range 16 {
		s := want[i*ps1.SectorSize:][:ps1.SectorSize]
		clear(s[:15])

		if i%4 != 3 {
			clear(s[edcOffset:])
		}
	}

	if !ps1.StripBlock(b, 0) || !bytes.Equal(b, want) {
		t.Error("standard sectors not stripped")
	}

	const last = 14 * ps1.SectorSize

	for name, offset := range map[string]int{
		"sync": last, "address": last + 14, "mode": last + 15, "data": last + 100,
		"EDC": last + edcOffset, "ECC": last + 2351,
	} {
		b := standardBlock()
		b[offset] ^= 1

		want := bytes.Clone(b)
		if ps1.StripBlock(b, 0) || !bytes.Equal(b, want) {
			t.Errorf("%s: block with a bad sector changed", name)
		}
	}

	if ps1.StripBlock(standardBlock(), 16) {
		t.Error("stripped sectors with the wrong address")
	}
}

// TestConvertStrip checks that only blocks that are stripped are marked.
func TestConvertStrip(t *testing.T) {
	t.Parallel()

	// The second block has the addresses of the first
	img := append(standardBlock(), standardBlock()...)
	psar := section(t, convert(t, newTemplate(t), ps1.Options{ID: gameID}, disc(t, img)), pbp.DataPSAR)

	if got, _ := unpack(t, psar); !bytes.Equal(got, img) {
		t.Error("wrong image")
	}

	for i, want := range []uint32{1, 0} {
		if got := binary.LittleEndian.Uint32(psar[0x4004+i*32:]) >> 16; got != want {
			t.Errorf("block %d has flag %d, want %d", i, got, want)
		}
	}
}

// TestErrorCodesSample checks the first data sectors of a real disc.
func TestErrorCodesSample(t *testing.T) {
	t.Parallel()

	name := os.Getenv("PSP_TEST_PS1_BIN")
	if name == "" {
		t.Skip("PSP_TEST_PS1_BIN not set")
	}

	f, err := os.Open(name) //nolint:gosec // chosen by whoever runs the test
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	s := make([]byte, ps1.SectorSize)

	for i := range 1000 {
		if _, err := io.ReadFull(f, s); err != nil {
			t.Fatal(err)
		}

		if got := ps1.ErrorCodes(s); s[18]&0x20 == 0 && !bytes.Equal(got[:], s[edcOffset:]) {
			t.Fatalf("sector %d: got %s", i, hex.EncodeToString(got[:]))
		}
	}
}
