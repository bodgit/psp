package ps1_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/bodgit/psp/pbp"
	"github.com/bodgit/psp/ps1"
)

// checkDisc checks a disc of several, returning its size.
func checkDisc(t *testing.T, d []byte, id string, want []byte) uint32 {
	t.Helper()

	if got := d[0x400:][:len(id)]; string(got) != id {
		t.Errorf("got ID %q, want %q", got, id)
	}

	// The offsets of the start data are only in the title header
	if !bytes.Equal(d[0x0c:0x10], make([]byte, 4)) || !bytes.Equal(d[0x1220:0x1224], make([]byte, 4)) {
		t.Errorf("%s has start data", id)
	}

	img, _, size := unpackDisc(t, d)
	if !bytes.HasPrefix(img, want) || len(img)-len(want) >= blockSize {
		t.Errorf("%s: wrong image", id)
	}

	return size
}

// TestConvertMulti checks a game on several discs, the last of which doesn't
// have its own ID.
func TestConvertMulti(t *testing.T) {
	t.Parallel()

	images := [][]byte{
		image(2, config),
		append(image(2, "BOOT = cdrom:\\SLUS_013.43;1\r\n"), noise(30)...),
		image(2, ""),
	}
	ids := []string{"_SLUS_01342", "_SLUS_01343", "_SLUS_01342"}

	discs := make([]*ps1.Disc, len(images))
	for i, img := range images {
		discs[i] = disc(t, img)
	}

	b := convert(t, newTemplate(t), ps1.Options{Title: gameTitle}, discs...)
	psar := section(t, b, pbp.DataPSAR)

	for offset, want := range map[int]string{
		0:     "PSTITLEIMG000000",
		0x264: ids[0] + "\x00",
		0x30c: gameTitle + "\x00",
		0x38c: string(psar[0x8000+0x12ac:][:4]),
	} {
		if got := psar[offset:][:len(want)]; string(got) != want {
			t.Errorf("got %q at %#x, want %q", got, offset, want)
		}
	}

	end := uint32(0x400)

	for i, want := range images {
		offset := binary.LittleEndian.Uint32(psar[0x200+i*4:])
		if offset < end || offset >= end+0x8000 || offset%0x8000 != 0 {
			t.Fatalf("disc %d at %#x, the one before ends at %#x", i+1, offset, end)
		}

		end = offset + checkDisc(t, psar[offset:], ids[i], want)
	}

	if next := binary.LittleEndian.Uint32(psar[0x200+len(images)*4:]); next != 0 {
		t.Errorf("another disc at %#x", next)
	}

	checkStart(t, psar, end, 0x10, 0x284)
}

func TestConvertDiscCount(t *testing.T) {
	t.Parallel()

	for _, n := range []int{0, ps1.MaxDiscs + 1} {
		f, err := os.Create(filepath.Join(t.TempDir(), "EBOOT.PBP"))
		if err != nil {
			t.Fatal(err)
		}

		if err := ps1.Convert(f, newTemplate(t), ps1.Options{}, make([]*ps1.Disc, n)...); !errors.Is(err, ps1.ErrOption) {
			t.Errorf("%d discs: got %v, want %v", n, err, ps1.ErrOption)
		}

		_ = f.Close()
	}
}
