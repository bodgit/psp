package ps1_test

import (
	"bytes"
	"compress/flate"
	"io"
	"math/rand"
	"slices"
	"testing"

	"github.com/bodgit/psp/ps1"
)

type deflateBits struct {
	b []byte
	n int
}

func (w *deflateBits) bits(v, n int) {
	for i := range n {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}

		w.b[len(w.b)-1] |= byte(v>>i&1) << (w.n % 8)
		w.n++
	}
}

// code writes a Huffman code, which has its first bit at the top.
func (w *deflateBits) code(v, n int) {
	for i := n - 1; i >= 0; i-- {
		w.bits(v>>i, 1)
	}
}

// repeatData returns deflate data with a dynamic block whose code lengths use
// repeats from start onwards, then a compressed copy of rest. The block is 32
// zeros. There are 257 literal codes and then 16 distance codes.
func repeatData(t *testing.T, start int, rest []byte) []byte {
	t.Helper()

	// 131 codes of 8 bits, 122 of 9 and 4 of 4 use all of the literal codes,
	// as 16 of 4 do for distances. The lengths 4, 8, 9 and a repeat each
	// have a 2-bit code.
	lengths := slices.Concat(slices.Repeat([]int{8}, 131), slices.Repeat([]int{9}, 122), slices.Repeat([]int{4}, 4+16))
	codes := map[int]int{4: 0, 8: 1, 9: 2}

	w := new(deflateBits)
	w.bits(2<<1, 3)
	w.bits(0, 5)
	w.bits(15, 5)
	w.bits(8, 4)

	for _, size := range []int{2, 0, 0, 0, 2, 0, 2, 0, 0, 0, 0, 2} {
		w.bits(size, 3)
	}

	for i := 0; i < len(lengths); {
		n := 0
		for i >= start && n < min(6, len(lengths)-i) && lengths[i+n] == lengths[i-1] {
			n++
		}

		if n >= 3 {
			w.code(3, 2)
			w.bits(n-3, 2)
			i += n
		} else {
			w.code(codes[lengths[i]], 2)
			i++
		}
	}

	// The 4-bit codes are 0 to 3, the last of which ends the block, and the
	// first 8-bit code follows them
	for range 32 {
		w.code(4<<4, 8)
	}

	w.code(3, 4)

	// An empty stored block, so that what follows starts at a whole byte
	w.bits(0, 3)

	return append(append(w.b, 0, 0, 0xff, 0xff), deflate(t, rest)...)
}

func deflate(t *testing.T, data []byte) []byte {
	t.Helper()

	b := new(bytes.Buffer)

	w, err := flate.NewWriter(b, flate.BestCompression)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	return b.Bytes()
}

func inflate(t *testing.T, b []byte) []byte {
	t.Helper()

	got, err := io.ReadAll(flate.NewReader(bytes.NewReader(b)))
	if err != nil {
		t.Fatal(err)
	}

	return got
}

// TestSplitRepeats checks the two kinds of repeat that a Vita can't read, and
// that data without them isn't changed.
func TestSplitRepeats(t *testing.T) {
	t.Parallel()

	rnd := rand.New(rand.NewSource(1)) //nolint:gosec

	rest := make([]byte, 20000)
	for i := range rest[:10000] {
		rest[i] = byte(rnd.Intn(20)) //nolint:gosec
	}

	for name, tt := range map[string]struct {
		start   int
		changed bool
	}{
		"none":              {257 + 16, false},
		"in distances":      {258, false},
		"starts distances":  {257, true},
		"into distances":    {254, true},
		"several, one into": {240, true},
	} {
		b := repeatData(t, tt.start, rest)
		want := append(make([]byte, 32), rest...)

		if !bytes.Equal(inflate(t, b), want) {
			t.Fatalf("%s: test data is wrong", name)
		}

		got, err := ps1.SplitRepeats(b)
		if err != nil {
			t.Errorf("%s: %v", name, err)

			continue
		}

		if bytes.Equal(got, b) == tt.changed {
			t.Errorf("%s: changed is %t", name, !tt.changed)
		}

		if !bytes.Equal(inflate(t, got), want) {
			t.Errorf("%s: doesn't decompress to the same data", name)
		}

		// Nothing is left to change
		if again, err := ps1.SplitRepeats(got); err != nil || !bytes.Equal(again, got) {
			t.Errorf("%s: changed a second time, %v", name, err)
		}
	}
}

// TestSplitRepeatsInvalid checks that bad data is an error, not a panic.
func TestSplitRepeatsInvalid(t *testing.T) {
	t.Parallel()

	b := repeatData(t, 257, []byte("some more data"))

	for n := range len(b) - 1 {
		if _, err := ps1.SplitRepeats(b[:n]); err == nil {
			t.Errorf("no error for %d of %d bytes", n, len(b))
		}
	}

	rnd := rand.New(rand.NewSource(1)) //nolint:gosec

	for range 2000 {
		c := bytes.Clone(b)
		c[rnd.Intn(len(c))] ^= byte(1 + rnd.Intn(255)) //nolint:gosec
		_, _ = ps1.SplitRepeats(c)
	}
}
