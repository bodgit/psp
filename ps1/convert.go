package ps1

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/bodgit/psp/pbp"
)

const (
	pbpVersion = 0x10000

	// psarAlign is the alignment of DATA.PSAR, which POPS relies on.
	psarAlign = 0x10000

	// Layout of DATA.PSAR. Offsets are relative to it, other than those in
	// the index, which are relative to blocksOffset.
	discMagic      = "PSISOIMG0000"
	startOffset    = 0x0c // offset of the start data
	idOffset       = 0x400
	configOffset   = 0x420
	tocOffset      = 0x800
	blocksPointer  = 0xbfc // offset of blocksOffset itself
	audioOffset    = 0xc00 // table of compressed audio tracks
	audioEntrySize = 16
	pgdPointer     = 0x1220
	regionOffset   = 0x1228
	titleOffset    = 0x122c
	parentalOffset = 0x12ac
	indexOffset    = 0x4000
	indexEntrySize = 32

	// Set in the index for blocks that stripBlock changed.
	indexFlagOffset = 6
	blocksOffset    = 0x100000
	startAlign      = 16

	// The emulator plays the audio tracks in the image if configAudio is set
	// in the byte configAudioOffset of its settings, instead of expecting
	// them to be separate and compressed.
	configAudioOffset = 9
	configAudio       = 0x20

	titleSize = 128

	sectorsPerBlock = 16
	blockSize       = sectorsPerBlock * SectorSize

	iconWidth, iconHeight = 80, 80
)

var idRegexp = regexp.MustCompile(`^[A-Z]{4}[0-9]{5}$`)

// Options are the details of the converted game.
type Options struct {
	// ID is the game's ID, such as SLUS01342. If empty it's read from the
	// first disc, see Disc.ID. The game's directory should have the same
	// name. Each of the other discs uses its own ID, or this if it has none.
	ID string
	// Title is the name shown for the game, at most 127 bytes. If empty the
	// ID is used.
	Title string
	// Icon is a PNG shown for the game, normally 80x80 or 144x80. If empty
	// a plain one is used.
	Icon []byte
	// Overlay and Background are PNGs shown when the game is selected,
	// normally 310x180 and 480x272. Both are optional.
	Overlay, Background []byte
	// AudioEncoder returns a writer that encodes PCM, as it is on a CD, to
	// bare ATRAC3 frames at 132 kbps (LP2) on w. Close must write what is
	// left. If it's set the audio tracks are stored like that, as in Sony's
	// own conversions, which takes about a tenth of the space. If it's nil
	// they are kept as they are.
	AudioEncoder func(w io.Writer) (io.WriteCloser, error)
}

// Convert writes an EBOOT.PBP for a game to w, starting at its current
// position, with the parts that aren't specific to the game from t. A game can
// be on up to MaxDiscs discs, given in order. Parts of the file are only known
// once the discs have been written, so w doesn't hold a valid file until
// Convert returns.
func Convert(w io.WriteSeeker, t *Template, o Options, discs ...*Disc) error {
	if len(discs) == 0 || len(discs) > MaxDiscs {
		return fmt.Errorf("%w: %d discs", ErrOption, len(discs))
	}

	if err := o.complete(discs[0]); err != nil {
		return err
	}

	head, loader, err := o.pbpHead(t)
	if err != nil {
		return err
	}

	out := &sink{w: w}
	begin := out.seek(0, io.SeekCurrent)
	psar := begin + int64(len(head))

	out.write(head)

	if len(discs) == 1 {
		err = o.writeSingle(out, discs[0], t, psar)
	} else {
		err = o.writeMulti(out, discs, t, psar)
	}

	if err != nil {
		return err
	}

	end := out.seek(0, io.SeekCurrent)
	if end-psar > math.MaxUint32 {
		return fmt.Errorf("%w: discs are too large", ErrUnsupported)
	}

	t.check.set(loader, uint32(end-psar)) //nolint:gosec // checked above

	out.seek(begin, io.SeekStart)
	out.write(head)
	out.seek(end, io.SeekStart)

	return out.err
}

// writeSingle writes the DATA.PSAR of a game on one disc, at psar.
func (o *Options) writeSingle(out *sink, d *Disc, t *Template, psar int64) error {
	h, err := o.writeDisc(out, d, o.ID)
	if err != nil {
		return err
	}

	start := out.align(psar)
	out.write(t.start)

	// A disc is at most 1 GiB, so these can't overflow
	binary.LittleEndian.PutUint32(h[startOffset:], uint32(start))              //nolint:gosec
	binary.LittleEndian.PutUint32(h[pgdPointer:], uint32(start)+uint32(t.pgd)) //nolint:gosec

	out.writeAt(h, psar)

	return nil
}

// sink writes to w until there's an error, which it keeps.
type sink struct {
	w   io.WriteSeeker
	err error
}

func (s *sink) write(b []byte) {
	if s.err != nil {
		return
	}

	if _, err := s.w.Write(b); err != nil {
		s.err = fmt.Errorf("ps1: %w", err)
	}
}

func (s *sink) seek(offset int64, whence int) int64 {
	if s.err != nil {
		return 0
	}

	pos, err := s.w.Seek(offset, whence)
	if err != nil {
		s.err = fmt.Errorf("ps1: %w", err)
	}

	return pos
}

// writeAt writes b at offset, then returns to where it was.
func (s *sink) writeAt(b []byte, offset int64) {
	pos := s.seek(0, io.SeekCurrent)
	s.seek(offset, io.SeekStart)
	s.write(b)
	s.seek(pos, io.SeekStart)
}

// align pads to a multiple of startAlign from base, returning the offset from
// it.
func (s *sink) align(base int64) int64 {
	return s.alignTo(base, startAlign)
}

func (s *sink) alignTo(base, align int64) int64 {
	offset := s.seek(0, io.SeekCurrent) - base
	padding := -offset & (align - 1)
	s.write(make([]byte, padding))

	return offset + padding
}

// complete checks the options and fills in the defaults.
func (o *Options) complete(d *Disc) error {
	if o.ID == "" {
		var err error
		if o.ID, err = d.ID(); err != nil {
			return err
		}
	}

	if !idRegexp.MatchString(o.ID) {
		return fmt.Errorf("%w: ID %q isn't like SLUS01342", ErrOption, o.ID)
	}

	if o.Title == "" {
		o.Title = o.ID
	}

	if len(o.Title) >= titleSize || !utf8.ValidString(o.Title) || strings.ContainsRune(o.Title, 0) {
		return fmt.Errorf("%w: title %q", ErrOption, o.Title)
	}

	if len(o.Icon) == 0 {
		var err error
		if o.Icon, err = defaultIcon(); err != nil {
			return err
		}
	}

	return nil
}

func defaultIcon() ([]byte, error) {
	m := image.NewPaletted(image.Rect(0, 0, iconWidth, iconHeight), color.Palette{color.Gray{Y: 0x60}})

	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		return nil, fmt.Errorf("ps1: %w", err)
	}

	return b.Bytes(), nil
}

// pbpHead returns everything in the EBOOT.PBP before DATA.PSAR, and the part of
// it that is DATA.PSP.
func (o *Options) pbpHead(t *Template) ([]byte, []byte, error) {
	sections := map[pbp.Section][]byte{
		pbp.ParamSFO: paramSFO(o.ID, o.Title),
		pbp.Icon0PNG: o.Icon,
		pbp.Pic0PNG:  o.Overlay,
		pbp.Pic1PNG:  o.Background,
		pbp.DataPSP:  t.loader,
	}

	h := pbp.Header{Version: pbpVersion}

	var body []byte

	for s := range h.Offsets {
		offset := pbp.HeaderSize + len(body)
		if offset > maxTemplateSize*4 {
			return nil, nil, fmt.Errorf("%w: images are too large", ErrOption)
		}

		if pbp.Section(s) == pbp.DataPSAR {
			body = append(body, make([]byte, -offset&(psarAlign-1))...)
			offset = pbp.HeaderSize + len(body)
		}

		h.Offsets[s] = uint32(offset)
		body = append(body, sections[pbp.Section(s)]...)
	}

	head, err := h.AppendBinary(nil)
	if err != nil {
		return nil, nil, fmt.Errorf("ps1: %w", err)
	}

	head = append(head, body...)

	return head, head[h.Offsets[pbp.DataPSP]:], nil
}

// writeDisc writes a disc, leaving space for its header, which it returns.
func (o *Options) writeDisc(out *sink, d *Disc, id string) ([]byte, error) {
	base := out.seek(0, io.SeekCurrent) + blocksOffset
	out.write(make([]byte, blocksOffset))

	compressed := d.hasAudio() && o.AudioEncoder != nil

	size := d.Size()
	if compressed {
		size = d.tracks[1].start * SectorSize
	}

	index, err := writeBlocks(out, d, size)
	if err != nil {
		return nil, err
	}

	var audio []byte
	if compressed {
		if audio, err = o.writeAudio(out, d, base); err != nil {
			return nil, err
		}
	}

	return o.discHeader(d, id, index, audio), out.err
}

// discHeader returns the first blocksOffset bytes of a disc, other than the
// offsets of the start data. audio is the table of compressed audio tracks.
func (o *Options) discHeader(d *Disc, id string, index, audio []byte) []byte {
	b := make([]byte, blocksOffset)
	le := binary.LittleEndian

	copy(b, discMagic)
	copy(b[idOffset:], programID(id))
	copy(b[tocOffset:], d.toc())

	if d.hasAudio() && len(audio) == 0 {
		b[configOffset+configAudioOffset] = configAudio
	}

	le.PutUint32(b[blocksPointer:], blocksOffset)
	copy(b[audioOffset:], audio)
	le.PutUint32(b[regionOffset:], regionAll)
	copy(b[titleOffset:], o.Title)
	le.PutUint32(b[parentalOffset:], parentalLevel)
	copy(b[indexOffset:], index)

	return b
}

// programID returns an ID as it is in the headers, such as _SLUS_01342.
func programID(id string) string {
	return "_" + id[:4] + "_" + id[4:]
}

// writeBlocks compresses the first size bytes of the disc image to out, returning the index of its
// blocks.
func writeBlocks(out *sink, d *Disc, size int64) ([]byte, error) {
	var (
		index []byte
		pos   uint32
	)

	c, err := newCompressor()
	if err != nil {
		return nil, err
	}

	block := make([]byte, blockSize)

	for off := int64(0); off < size && out.err == nil; off += blockSize {
		// The last block is padded with zeros
		n := min(blockSize, size-off)
		clear(block[n:])

		if err := readFullAt(d.r, block[:n], off); err != nil {
			return nil, err
		}

		stripped := stripBlock(block, off/SectorSize)

		data, err := c.compress(block)
		if err != nil {
			return nil, err
		}

		out.write(data)

		n32 := uint32(len(data)) //nolint:gosec // at most blockSize
		entry := make([]byte, indexEntrySize)
		binary.LittleEndian.PutUint32(entry, pos)
		binary.LittleEndian.PutUint32(entry[4:], n32)

		if stripped {
			entry[indexFlagOffset] = 1
		}

		index = append(index, entry...)
		pos += n32
	}

	return index, nil
}

type compressor struct {
	b bytes.Buffer
	w *flate.Writer
}

func newCompressor() (*compressor, error) {
	c := new(compressor)

	var err error
	if c.w, err = flate.NewWriter(&c.b, flate.BestCompression); err != nil {
		return nil, fmt.Errorf("ps1: %w", err)
	}

	return c, nil
}

// compress returns block compressed. The result is only valid until the next
// call.
//
// Sony stores a block that doesn't get smaller as it is, which POPS tells from
// its size. That doesn't work with Adrenaline, which decompresses every block,
// so it's a single stored deflate block instead. That's slightly larger than
// the block, but as small as valid data can be.
func (c *compressor) compress(block []byte) ([]byte, error) {
	c.b.Reset()
	c.w.Reset(&c.b)

	if _, err := c.w.Write(block); err != nil {
		return nil, fmt.Errorf("ps1: %w", err)
	}

	if err := c.w.Close(); err != nil {
		return nil, fmt.Errorf("ps1: %w", err)
	}

	b, err := splitRepeats(c.b.Bytes())
	if err != nil {
		return nil, err
	}

	if len(b) >= len(block) {
		const final = 1

		n := uint16(len(block)) //nolint:gosec // blockSize

		c.b.Reset()
		c.b.WriteByte(final)
		c.b.Write(binary.LittleEndian.AppendUint16(nil, n))
		c.b.Write(binary.LittleEndian.AppendUint16(nil, ^n))
		c.b.Write(block)

		b = c.b.Bytes()
	}

	return b, nil
}
