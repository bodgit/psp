package vmp_test

import (
	"bytes"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"

	"github.com/bodgit/psp/vmp"
)

// blankCard returns a memory card as the PS1 emulator on the Vita formats it.
func blankCard() []byte {
	b := make([]byte, vmp.CardSize)
	frame := func(i int) []byte { return b[i*128:][:128] }

	copy(frame(0), "MC")
	frame(0)[127] = 'M' ^ 'C'

	for i := 1; i < 16; i++ {
		copy(frame(i), "\xa0\x00\x00\x00\x00\x00\x00\x00\xff\xff")
		frame(i)[127] = 0xa0
	}

	for i := 16; i < 36; i++ {
		copy(frame(i), "\xff\xff\xff\xff\x00\x00\x00\x00\xff\xff")
	}

	return b
}

// blankFile returns blankCard with a header made by a Vita.
func blankFile(t *testing.T) []byte {
	t.Helper()

	b, err := hex.DecodeString("00504d568000000000000000" +
		"1415161718191a1b1c1d1e1f2021222324252627" + "4f22eec1d95719a0f291eb8e2a202ff681fdb7bd")
	if err != nil {
		t.Fatal(err)
	}

	return append(append(b, make([]byte, vmp.HeaderSize-len(b))...), blankCard()...)
}

func write(t *testing.T, card []byte) []byte {
	t.Helper()

	var b bytes.Buffer

	w := vmp.NewWriter(&b)
	if _, err := io.Copy(w, iotest.HalfReader(bytes.NewReader(card))); err != nil {
		t.Fatal(err)
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	return b.Bytes()
}

func read(t *testing.T, file []byte) []byte {
	t.Helper()

	r, err := vmp.NewReader(iotest.HalfReader(bytes.NewReader(file)))
	if err != nil {
		t.Fatal(err)
	}

	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}

	return b
}

func TestReader(t *testing.T) {
	t.Parallel()

	if !bytes.Equal(read(t, blankFile(t)), blankCard()) {
		t.Error("wrong memory card")
	}
}

func TestWriter(t *testing.T) {
	t.Parallel()

	b := write(t, blankCard())
	if len(b) != vmp.Size {
		t.Errorf("got %d bytes, want %d", len(b), vmp.Size)
	}

	if !bytes.Equal(read(t, b), blankCard()) {
		t.Error("wrong memory card")
	}
}

func TestReaderInvalid(t *testing.T) {
	t.Parallel()

	change := func(i int) []byte {
		b := blankFile(t)
		b[i] ^= 1

		return b
	}

	tables := map[string]struct {
		file []byte
		want error
	}{
		"empty":     {nil, vmp.ErrFormat},
		"raw card":  {blankCard(), vmp.ErrFormat},
		"short":     {blankFile(t)[1:], vmp.ErrFormat},
		"long":      {append(blankFile(t), 0), vmp.ErrFormat},
		"magic":     {change(1), vmp.ErrFormat},
		"header":    {change(4), vmp.ErrFormat},
		"seed":      {change(0x0c), vmp.ErrSignature},
		"seed end":  {change(0x1f), vmp.ErrSignature},
		"signature": {change(0x33), vmp.ErrSignature},
		"padding":   {change(0x34), vmp.ErrSignature},
		"card":      {change(vmp.Size - 1), vmp.ErrSignature},
	}

	for name, tt := range tables {
		if _, err := vmp.NewReader(bytes.NewReader(tt.file)); !errors.Is(err, tt.want) {
			t.Errorf("%s: got error %v, want %v", name, err, tt.want)
		}
	}

	if _, err := vmp.NewReader(iotest.ErrReader(io.ErrNoProgress)); !errors.Is(err, io.ErrNoProgress) {
		t.Errorf("got error %v, want %v", err, io.ErrNoProgress)
	}
}

func TestWriterInvalid(t *testing.T) {
	t.Parallel()

	var b bytes.Buffer

	w := vmp.NewWriter(&b)
	if err := w.Close(); !errors.Is(err, vmp.ErrFormat) {
		t.Errorf("empty: got error %v, want %v", err, vmp.ErrFormat)
	}

	if _, err := w.Write(nil); !errors.Is(err, vmp.ErrClosed) {
		t.Errorf("closed: got error %v, want %v", err, vmp.ErrClosed)
	}

	w = vmp.NewWriter(&b)
	if _, err := w.Write(make([]byte, vmp.CardSize+1)); !errors.Is(err, vmp.ErrFormat) {
		t.Errorf("long: got error %v, want %v", err, vmp.ErrFormat)
	}

	if b.Len() != 0 {
		t.Errorf("wrote %d bytes", b.Len())
	}
}

// TestSamples checks real files, matching the pattern in PSP_TEST_VMP.
func TestSamples(t *testing.T) {
	t.Parallel()

	pattern := os.Getenv("PSP_TEST_VMP")
	if pattern == "" {
		t.Skip("PSP_TEST_VMP isn't set")
	}

	files, err := filepath.Glob(pattern)
	if err != nil || len(files) == 0 {
		t.Fatalf("no files: %v", err)
	}

	for _, name := range files {
		b, err := os.ReadFile(name) //nolint:gosec
		if err != nil {
			t.Fatal(err)
		}

		card := read(t, b)
		if !bytes.Equal(card, b[vmp.HeaderSize:]) || !bytes.Equal(read(t, write(t, card)), card) {
			t.Errorf("%s: wrong memory card", name)
		}
	}
}
