package cso_test

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/iotest"

	"github.com/bodgit/psp/cso"
)

// testImage returns size bytes in which blocks alternate between ones that
// compress and ones that don't.
func testImage(size int) []byte {
	b := make([]byte, size)
	rand.New(rand.NewSource(1)).Read(b) //nolint:gosec

	for i := range b {
		if i/cso.BlockSize%2 == 0 {
			b[i] = byte(i / 100)
		}
	}

	return b
}

func create(t *testing.T) *os.File {
	t.Helper()

	f, err := os.Create(filepath.Join(t.TempDir(), "test.cso"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = f.Close() })

	return f
}

func deflate(t *testing.T, b []byte) []byte {
	t.Helper()

	var buf bytes.Buffer

	fw, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := fw.Write(b); err != nil {
		t.Fatal(err)
	}

	if err := fw.Close(); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

// build lays out a file by hand, so that Reader isn't only tested against
// Writer. index holds the entries as they are stored.
func build(size uint64, blockSize uint32, version, shift byte, index []uint32, data []byte) []byte {
	b := []byte("CISO")
	b = binary.LittleEndian.AppendUint32(b, 0) // as some tools write
	b = binary.LittleEndian.AppendUint64(b, size)
	b = binary.LittleEndian.AppendUint32(b, blockSize)
	b = append(b, version, shift, 0, 0)

	for _, e := range index {
		b = binary.LittleEndian.AppendUint32(b, e)
	}

	return append(b, data...)
}

func TestRoundTrip(t *testing.T) {
	t.Parallel()

	for _, size := range []int{0, 1, 2047, 2048, 2049, 4096, 10*2048 + 5} {
		for _, shift := range []uint{0, 5} {
			t.Run(fmt.Sprintf("size %d shift %d", size, shift), func(t *testing.T) {
				t.Parallel()
				testRoundTrip(t, size, shift)
			})
		}
	}
}

func testRoundTrip(t *testing.T, size int, shift uint) {
	t.Helper()

	want := testImage(size)
	f := create(t)

	// The file needn't start at the start of w
	const prefix = "prefix"
	if _, err := f.WriteString(prefix); err != nil {
		t.Fatal(err)
	}

	w, err := cso.NewWriter(f, int64(size))
	if err != nil {
		t.Fatal(err)
	}

	w.SetShift(shift)

	// Writes don't line up with blocks
	if _, err := io.CopyBuffer(struct{ io.Writer }{w}, struct{ io.Reader }{bytes.NewReader(want)},
		make([]byte, 777)); err != nil {
		t.Fatal(err)
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	end, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		t.Fatal(err)
	}

	fi, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}

	if fi.Size() != end {
		t.Errorf("left at offset %d of %d", end, fi.Size())
	}

	r, err := cso.NewReader(io.NewSectionReader(f, int64(len(prefix)), end))
	if err != nil {
		t.Fatal(err)
	}

	// Covers Read, Seek and ReadAt
	if err := iotest.TestReader(r, want); err != nil {
		t.Error(err)
	}
}

// TestWriterLayout checks the bytes written for an image of one block that
// compresses and one that doesn't.
func TestWriterLayout(t *testing.T) {
	t.Parallel()

	image := testImage(2 * cso.BlockSize)
	comp := deflate(t, image[:cso.BlockSize])
	f := create(t)

	w, err := cso.NewWriter(f, int64(len(image)))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := w.Write(image); err != nil {
		t.Fatal(err)
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}

	const data = 24 + 3*4

	second := data + uint32(len(comp)) //nolint:gosec
	want := build(uint64(len(image)), cso.BlockSize, 1, 0,
		[]uint32{data, second | 1<<31, second + cso.BlockSize},
		append(bytes.Clone(comp), image[cso.BlockSize:]...))
	want[4] = 24 // Writer does fill in the header size

	if !bytes.Equal(got, want) {
		t.Error("file differs from the expected layout")
	}
}

func TestReaderVariants(t *testing.T) {
	t.Parallel()

	image := testImage(4096 + 10)
	comp := deflate(t, image)

	// Version 0, 8 KiB blocks and a shift, with padding around the block
	padded := make([]byte, (32+len(comp)+64)&^63)
	copy(padded[32:], comp)

	const index = 24 + 2*4 // 32, so the block is at 64

	end := uint32(index + len(padded)) //nolint:gosec
	if end%32 != 0 {
		t.Fatalf("end %d isn't aligned", end)
	}

	r, err := cso.NewReader(bytes.NewReader(build(uint64(len(image)), 8192, 0, 5, []uint32{64 >> 5, end >> 5}, padded)))
	if err != nil {
		t.Fatal(err)
	}

	if r.Size() != int64(len(image)) {
		t.Errorf("got size %d, want %d", r.Size(), len(image))
	}

	if err := iotest.TestReader(r, image); err != nil {
		t.Error(err)
	}
}

func TestReaderConcurrent(t *testing.T) {
	t.Parallel()

	image := testImage(20 * cso.BlockSize)
	f := create(t)

	w, err := cso.NewWriter(f, int64(len(image)))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := w.Write(image); err != nil {
		t.Fatal(err)
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	r, err := cso.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup

	for i := range 16 {
		wg.Go(func() {
			b := make([]byte, 5000)
			off := i * 2000

			if _, err := r.ReadAt(b, int64(off)); err != nil {
				t.Error(err)
			} else if !bytes.Equal(b, image[off:off+len(b)]) {
				t.Errorf("wrong contents at %d", off)
			}
		})
	}

	wg.Wait()
}

func TestNewReaderInvalid(t *testing.T) {
	t.Parallel()

	badMagic := build(0, 2048, 1, 0, []uint32{28}, nil)
	copy(badMagic, "ZISO")

	tests := map[string]struct {
		b    []byte
		want error
	}{
		"empty":            {nil, cso.ErrCorrupt},
		"short header":     {[]byte("CISO"), cso.ErrCorrupt},
		"ZSO":              {badMagic, cso.ErrFormat},
		"version 2":        {build(0, 2048, 2, 0, []uint32{28}, nil), cso.ErrFormat},
		"block size 0":     {build(0, 0, 1, 0, []uint32{28}, nil), cso.ErrFormat},
		"block size 3000":  {build(0, 3000, 1, 0, []uint32{28}, nil), cso.ErrFormat},
		"huge block size":  {build(0, 1<<31, 1, 0, []uint32{28}, nil), cso.ErrFormat},
		"huge shift":       {build(0, 2048, 1, 32, []uint32{28}, nil), cso.ErrCorrupt},
		"negative size":    {build(1<<63, 2048, 1, 0, []uint32{28}, nil), cso.ErrCorrupt},
		"too many blocks":  {build(1<<62, 2048, 1, 0, []uint32{28}, nil), cso.ErrFormat},
		"truncated index":  {build(4096, 2048, 1, 0, []uint32{36, 36}, nil), cso.ErrCorrupt},
		"block in index":   {build(2048, 2048, 1, 0, []uint32{31, 100}, nil), cso.ErrCorrupt},
		"blocks backwards": {build(4096, 2048, 1, 0, []uint32{36, 100, 99}, nil), cso.ErrCorrupt},
	}

	for name, tt := range tests {
		if _, err := cso.NewReader(bytes.NewReader(tt.b)); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", name, err, tt.want)
		}
	}
}

func TestReaderCorruptBlock(t *testing.T) {
	t.Parallel()

	comp := deflate(t, make([]byte, 2048))
	short := deflate(t, make([]byte, 2047))
	size := uint32(len(comp)) //nolint:gosec

	tests := map[string][]byte{
		"bad deflate":      build(2048, 2048, 1, 0, []uint32{32, 36}, []byte{0xff, 0xff, 0xff, 0xff}),
		"empty block":      build(2048, 2048, 1, 0, []uint32{32, 32}, nil),
		"truncated block":  build(2048, 2048, 1, 0, []uint32{32, 32 + size}, comp[:4]),
		"block too short":  build(2048, 2048, 1, 0, []uint32{32, 32 + uint32(len(short))}, short), //nolint:gosec
		"short stored":     build(2048, 2048, 1, 0, []uint32{32 | 1<<31, 32 + 2047}, make([]byte, 2048)),
		"truncated stored": build(2048, 2048, 1, 0, []uint32{32 | 1<<31, 32 + 2048}, make([]byte, 2047)),
	}

	for name, b := range tests {
		r, err := cso.NewReader(bytes.NewReader(b))
		if err != nil {
			t.Errorf("%s: %v", name, err)

			continue
		}

		// Twice, as a block that failed mustn't be kept
		for range 2 {
			if _, err := r.ReadAt(make([]byte, 2048), 0); !errors.Is(err, cso.ErrCorrupt) || errors.Is(err, io.EOF) {
				t.Errorf("%s: got %v, want ErrCorrupt", name, err)
			}
		}
	}
}

func TestWriterSize(t *testing.T) {
	t.Parallel()

	for _, size := range []int64{-1, 1<<35 + 1, 1<<63 - 1} {
		if _, err := cso.NewWriter(create(t), size); !errors.Is(err, cso.ErrSize) {
			t.Errorf("size %d: got %v, want ErrSize", size, err)
		}
	}

	w, err := cso.NewWriter(create(t), 10)
	if err != nil {
		t.Fatal(err)
	}

	if n, err := w.Write(make([]byte, 11)); n != 0 || !errors.Is(err, cso.ErrSize) {
		t.Errorf("too much: got %d, %v, want ErrSize", n, err)
	}

	if _, err := w.Write(make([]byte, 9)); err != nil {
		t.Fatal(err)
	}

	if err := w.Close(); !errors.Is(err, cso.ErrSize) {
		t.Errorf("too little: got %v, want ErrSize", err)
	}

	if _, err := w.Write([]byte{0}); !errors.Is(err, cso.ErrClosed) {
		t.Errorf("write after Close: got %v, want ErrClosed", err)
	}

	if err := w.Close(); !errors.Is(err, cso.ErrClosed) {
		t.Errorf("second Close: got %v, want ErrClosed", err)
	}
}

func TestShift(t *testing.T) {
	t.Parallel()

	for size, want := range map[int64]uint{
		0:              0,
		1800 << 20:     0,
		2 << 30:        1, // the index takes it over
		4<<30 - 32<<20: 1,
		32 << 30:       5,
	} {
		if got := cso.Shift(size); got != want {
			t.Errorf("size %d: got shift %d, want %d", size, got, want)
		}
	}
}
