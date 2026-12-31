package ps1

import (
	"errors"
	"slices"
)

const (
	deflateStored  = 0
	deflateFixed   = 1
	deflateDynamic = 2

	maxCodeBits  = 15
	endOfBlock   = 256
	firstLength  = 257 // symbol
	repeatLast   = 16  // code length symbols
	repeatZeros  = 17
	repeatZeros2 = 18
)

var errDeflate = errors.New("ps1: invalid deflate data")

// splitRepeats returns the deflate data b without any repeats of a code length
// that go from the literal codes into the distance codes. They're valid, and
// compress/flate writes them, but the decompressor in the PSP's kernel, which
// custom firmware uses, fails if there is one. zlib never writes them.
func splitRepeats(b []byte) ([]byte, error) {
	s := &deflateScanner{b: b}

	for last := false; !last; {
		last = s.bits(1) == 1

		switch s.bits(2) {
		case deflateStored:
			s.stored()
		case deflateFixed:
			s.codes(fixedCodes())
		case deflateDynamic:
			s.codes(s.tables())
		default:
			s.bad = true
		}

		if s.bad {
			return nil, errDeflate
		}
	}

	if !s.found {
		return b, nil
	}

	return s.rewrite(), nil
}

// deflateEdit replaces the bits between two positions, either with padding to
// a whole byte or with n copies of a code.
type deflateEdit struct {
	from, to int
	align    bool
	code     []byte
	n        int
}

// deflateScanner finds what to change in deflate data. Positions are in bits.
type deflateScanner struct {
	b     []byte
	pos   int
	bad   bool
	found bool
	edits []deflateEdit
}

func (s *deflateScanner) bit() int {
	if s.pos>>3 >= len(s.b) {
		s.bad = true

		return 0
	}

	v := int(s.b[s.pos>>3]>>(s.pos&7)) & 1
	s.pos++

	return v
}

func (s *deflateScanner) bits(n int) int {
	v := 0
	for i := range n {
		v |= s.bit() << i
	}

	return v
}

// symbol reads a symbol. Codes of each size follow on from the size before.
func (s *deflateScanner) symbol(h *huffman) int {
	code, first, index := 0, 0, 0

	for size := 1; size <= maxCodeBits; size++ {
		code |= s.bit()

		n := h.count[size]
		if code-first < n {
			return h.symbols[index+code-first]
		}

		index += n
		first = (first + n) << 1
		code <<= 1
	}

	s.bad = true

	return endOfBlock
}

// stored skips the rest of a stored block, which starts at a whole byte.
func (s *deflateScanner) stored() {
	from := s.pos
	s.pos = (s.pos + 7) &^ 7
	s.edits = append(s.edits, deflateEdit{from: from, to: s.pos, align: true})

	n := s.bits(16)
	s.pos += 16 + n*8

	if s.pos > len(s.b)*8 {
		s.bad = true
	}
}

// codes skips the rest of a compressed block.
func (s *deflateScanner) codes(literals, distances *huffman) {
	for !s.bad {
		symbol := s.symbol(literals)
		if symbol == endOfBlock {
			return
		}

		if symbol < firstLength {
			continue
		}

		// The numbers of extra bits follow a pattern, other than for the
		// longest length
		if n := symbol - firstLength; n >= 8 && n < 28 {
			s.bits(n/4 - 1)
		}

		if n := s.symbol(distances); n >= 4 {
			s.bits(n/2 - 1)
		}
	}
}

// tables reads the codes of a block, noting any repeats to split.
func (s *deflateScanner) tables() (*huffman, *huffman) {
	literals, distances := s.bits(5)+firstLength, s.bits(5)+1

	sizes := make([]int, 19)
	for _, i := range []int{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}[:s.bits(4)+4] {
		sizes[i] = s.bits(3)
	}

	h := newHuffman(sizes)
	lengths := make([]int, 0, literals+distances)

	// Where the code for the last length that wasn't a repeat is
	var code [2]int

	for len(lengths) < literals+distances && !s.bad {
		from, before := s.pos, len(lengths)

		symbol := s.symbol(h)
		end := s.pos
		length, n := s.repeat(symbol, lengths)
		lengths = append(lengths, slices.Repeat([]int{length}, n)...)

		switch {
		case symbol < repeatLast:
			code = [2]int{from, end}
		case symbol > repeatLast:
			code = [2]int{} // there might not be a code for one zero
		case before <= literals && len(lengths) > literals:
			s.split(from, code, n)
		}
	}

	if s.bad || len(lengths) != literals+distances {
		s.bad = true

		return nil, nil
	}

	return newHuffman(lengths[:literals]), newHuffman(lengths[literals:])
}

// repeat returns the code length that a symbol is for, and how many of them.
func (s *deflateScanner) repeat(symbol int, lengths []int) (int, int) {
	switch symbol {
	case repeatLast:
		if len(lengths) == 0 {
			s.bad = true

			return 0, 0
		}

		return lengths[len(lengths)-1], s.bits(2) + 3
	case repeatZeros:
		return 0, s.bits(3) + 3
	case repeatZeros2:
		return 0, s.bits(7) + 11
	default:
		return symbol, 1
	}
}

// split notes that the repeat from a position to the current one is to be
// written as n of the code instead.
func (s *deflateScanner) split(from int, code [2]int, n int) {
	if code[0] == code[1] {
		s.bad = true

		return
	}

	e := deflateEdit{from: from, to: s.pos, n: n}

	for i := code[0]; i < code[1]; i++ {
		e.code = append(e.code, s.b[i>>3]>>(i&7)&1)
	}

	s.edits = append(s.edits, e)
	s.found = true
}

// rewrite returns the data with the changes made.
func (s *deflateScanner) rewrite() []byte {
	w := &bitWriter{b: make([]byte, 0, len(s.b)+16)}
	pos := 0

	for _, e := range append(s.edits, deflateEdit{from: s.pos, to: s.pos}) {
		for ; pos < e.from; pos++ {
			w.bit(s.b[pos>>3] >> (pos & 7) & 1)
		}

		for range e.n {
			for _, b := range e.code {
				w.bit(b)
			}
		}

		if e.align {
			w.n = len(w.b) * 8
		}

		pos = e.to
	}

	return w.b
}

type bitWriter struct {
	b []byte
	n int
}

func (w *bitWriter) bit(b byte) {
	if w.n&7 == 0 {
		w.b = append(w.b, 0)
	}

	w.b[len(w.b)-1] |= b << (w.n & 7)
	w.n++
}

// huffman is a canonical Huffman code: the number of codes of each size, and
// the symbols in order of their code.
type huffman struct {
	count   [maxCodeBits + 1]int
	symbols []int
}

func newHuffman(sizes []int) *huffman {
	h := new(huffman)

	for size := 1; size <= maxCodeBits; size++ {
		for symbol, n := range sizes {
			if n == size {
				h.count[size]++
				h.symbols = append(h.symbols, symbol)
			}
		}
	}

	return h
}

func fixedCodes() (*huffman, *huffman) {
	sizes := slices.Concat(slices.Repeat([]int{8}, 144), slices.Repeat([]int{9}, 112),
		slices.Repeat([]int{7}, 24), slices.Repeat([]int{8}, 8))

	return newHuffman(sizes), newHuffman(slices.Repeat([]int{5}, 30))
}
