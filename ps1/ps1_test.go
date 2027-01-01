package ps1_test

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/bodgit/psp/edat"
	"github.com/bodgit/psp/pbp"
	"github.com/bodgit/psp/ps1"
)

const (
	blockSize = 16 * ps1.SectorSize

	// psarOffset is where DATA.PSAR is in the template.
	psarOffset   = 0x400
	blocksOffset = 0x100000
	gameID       = "SLUS01342"
	gameTitle    = "A Game™"
	config       = "BOOT = cdrom:\\SLUS_013.42;1\r\nTCB = 4\r\n"
)

// image returns a disc image of 40 sectors with the given SYSTEM.CNF, or none
// if it is empty. Sectors from 32 on are random, so don't compress.
func image(mode byte, cnf string) []byte {
	b := make([]byte, 40*ps1.SectorSize)
	rnd := rand.New(rand.NewSource(1)) //nolint:gosec

	data := func(n int) []byte {
		if mode == 1 {
			return b[n*ps1.SectorSize+16:][:2048]
		}

		return b[n*ps1.SectorSize+24:][:2048]
	}

	for i := range 40 {
		s := b[i*ps1.SectorSize:][:ps1.SectorSize]
		if i >= 32 {
			_, _ = rnd.Read(s)
		}

		copy(s, "\x00\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\x00")
		s[15] = mode
	}

	record := func(name string, extent, size uint32) []byte {
		r := make([]byte, 33+len(name)+(len(name)+1)%2)
		r[0] = byte(len(r)) //nolint:gosec
		binary.LittleEndian.PutUint32(r[2:], extent)
		binary.LittleEndian.PutUint32(r[10:], size)
		r[32] = byte(len(name)) //nolint:gosec
		copy(r[33:], name)

		return r
	}

	copy(data(16), "\x01CD001\x01")
	copy(data(16)[156:], record("\x00", 18, 4096))

	// The file is in the second sector of the directory
	copy(data(18), append(record("\x00", 18, 4096), record("\x01", 18, 4096)...))

	if cnf != "" {
		copy(data(19), append(record("AAA.BIN;1", 22, 1), record("SYSTEM.CNF;1", 21, uint32(len(cnf)))...)) //nolint:gosec
		copy(data(21), cnf)
	}

	return b
}

func disc(t *testing.T, b []byte) *ps1.Disc {
	t.Helper()

	d, err := ps1.NewDisc(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}

	return d
}

// startData returns the end of a template: a header, a PNG and a PGD.
func startData() []byte {
	b := make([]byte, 0x50, 0x100)
	copy(b, "STARTDAT")
	binary.LittleEndian.PutUint32(b[0x10:], 0x50)
	binary.LittleEndian.PutUint32(b[0x14:], 7)

	return append(b, "PNGDATA\x00PGDrest"...)
}

// loader returns a loader that checks for the given size of DATA.PSAR, with an
// instruction between the two that have it as Sony's have.
func loader(size int) string {
	b := []byte("\x7fELFnot really a program")
	b = binary.LittleEndian.AppendUint32(b, 0x3c020000|uint32(size>>16)) //nolint:gosec
	b = binary.LittleEndian.AppendUint32(b, 0x0088302b)
	b = binary.LittleEndian.AppendUint32(b, 0x34420000|uint32(size&0xffff))

	return string(b)
}

// templateSize is the size of the template's DATA.PSAR.
func templateSize() int {
	return 0x400 + edat.PGDSize + len(startData())
}

// pgd returns the PGD header of a PS1 Classic, which its key comes from.
func pgd() []byte {
	b := make([]byte, edat.PGDSize)
	copy(b, "\x00PGD\x01\x00\x00\x00\x01\x00\x00\x00anything")

	return b
}

// templateWith returns a PS1 Classic's EBOOT.PBP with the given loader, with
// padding after it.
func templateWith(t *testing.T, loader []byte) []byte {
	t.Helper()

	h := pbp.Header{Version: 0x10000, Offsets: [8]uint32{0x28, 0x28, 0x28, 0x28, 0x28, 0x28, 0x28, psarOffset}}

	b, err := h.AppendBinary(nil)
	if err != nil {
		t.Fatal(err)
	}

	b = append(b, loader...)
	b = append(b, make([]byte, psarOffset-len(b))...)

	psar := make([]byte, 0x400+edat.PGDSize)
	copy(psar, "PSISOIMG0000")
	copy(psar[0x400:], pgd())
	binary.LittleEndian.PutUint32(psar[0x0c:], uint32(len(psar))) //nolint:gosec

	return append(append(b, psar...), startData()...)
}

func key(t *testing.T) []byte {
	t.Helper()

	k, err := edat.PS1Keys(pgd())
	if err != nil {
		t.Fatal(err)
	}

	return k
}

func template(t *testing.T) []byte {
	t.Helper()

	return templateWith(t, ps1.EncryptLoader(t, []byte(loader(templateSize())), key(t), 0x30, true))
}

func newTemplate(t *testing.T) *ps1.Template {
	t.Helper()

	b := template(t)

	tmpl, err := ps1.NewTemplate(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}

	return tmpl
}

// convert returns what Convert writes after a prefix, which it must keep.
func convert(t *testing.T, tmpl *ps1.Template, o ps1.Options, discs ...*ps1.Disc) []byte {
	t.Helper()

	f, err := os.Create(filepath.Join(t.TempDir(), "EBOOT.PBP"))
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	const prefix = "prefix"

	if _, err := f.WriteString(prefix); err != nil {
		t.Fatal(err)
	}

	if err := ps1.Convert(f, tmpl, o, discs...); err != nil {
		t.Fatal(err)
	}

	if pos, err := f.Seek(0, io.SeekCurrent); err != nil {
		t.Fatal(err)
	} else if fi, err := f.Stat(); err != nil || fi.Size() != pos {
		t.Errorf("left at %d, not the end: %v", pos, err)
	}

	b, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}

	b, ok := bytes.CutPrefix(b, []byte(prefix))
	if !ok {
		t.Error("overwrote what was before the file")
	}

	return b
}

func section(t *testing.T, b []byte, s pbp.Section) []byte {
	t.Helper()

	h, err := pbp.ParseHeader(b)
	if err != nil {
		t.Fatal(err)
	}

	offset, size, err := h.Bounds(s, int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}

	return b[offset:][:size]
}

// checkStart checks that the start data follows blocks ending at end.
func checkStart(t *testing.T, psar []byte, end uint32, startPointer, pgdPointer int) {
	t.Helper()

	le := binary.LittleEndian

	start := le.Uint32(psar[startPointer:])
	if start < end || start >= end+16 || start%16 != 0 {
		t.Errorf("start data at %#x, blocks end at %#x", start, end)
	}

	if !bytes.HasPrefix(psar[start:], []byte("STARTDAT")) {
		t.Error("no start data")
	}

	if pgd := le.Uint32(psar[pgdPointer:]); !bytes.HasPrefix(psar[pgd:], []byte("\x00PGD")) {
		t.Errorf("no PGD at %#x", pgd)
	}
}

// unpack returns the disc image in a DATA.PSAR and how many of its blocks are
// stored, checking it's followed by the start data.
func unpack(t *testing.T, psar []byte) ([]byte, int) {
	t.Helper()

	img, stored, end := unpackDisc(t, psar)
	checkStart(t, psar, end, 0x0c, 0x1220)

	return img, stored
}

// unpackDisc also returns where the disc ends.
func unpackDisc(t *testing.T, psar []byte) ([]byte, int, uint32) {
	t.Helper()

	var (
		img    []byte
		stored int
		end    uint32
	)

	le := binary.LittleEndian

	for e := psar[0x4000:blocksOffset]; le.Uint32(e[4:]) != 0; e = e[32:] {
		offset, size := le.Uint32(e), uint32(le.Uint16(e[4:]))
		if offset != end {
			t.Errorf("block at %d, want %d", offset, end)
		}

		end = offset + size

		switch size {
		case blockSize:
			t.Error("block that isn't compressed")
		case blockSize + 5:
			stored++
		}

		b, err := io.ReadAll(flate.NewReader(bytes.NewReader(psar[blocksOffset+offset:][:size])))
		if err != nil {
			t.Fatal(err)
		}

		if len(b) != blockSize {
			t.Fatalf("block of %d bytes", len(b))
		}

		if e[6] == 1 {
			restoreBlock(b, len(img)/ps1.SectorSize)
		}

		img = append(img, b...)
	}

	// Any compressed audio is in between
	for e := psar[0xc00:0x1220]; le.Uint32(e) != 0; e = e[16:] {
		end = le.Uint32(e) + le.Uint32(e[4:])
	}

	return img, stored, blocksOffset + end
}

func TestConvert(t *testing.T) {
	t.Parallel()

	b := convert(t, newTemplate(t), ps1.Options{Title: gameTitle, Background: []byte("PIC1")}, disc(t, image(2, config)))

	h, err := pbp.ParseHeader(b)
	if err != nil {
		t.Fatal(err)
	}

	if o := h.Offsets[pbp.DataPSAR]; o%0x10000 != 0 {
		t.Errorf("DATA.PSAR at %#x isn't aligned", o)
	}

	for sec, want := range map[pbp.Section]string{
		pbp.DataPSP:  loader(len(section(t, b, pbp.DataPSAR))),
		pbp.Pic1PNG:  "PIC1",
		pbp.Icon0PNG: "\x89PNG",
	} {
		if got := section(t, b, sec); !bytes.HasPrefix(got, []byte(want)) {
			t.Errorf("%s: got %q", sec, got)
		}
	}

	if got := section(t, b, pbp.Pic0PNG); len(got) != 0 {
		t.Errorf("got overlay %q", got)
	}

	sfo := section(t, b, pbp.ParamSFO)
	for _, want := range []string{"SLUS01342\x00", gameTitle + "\x00", "ME\x00"} {
		if !bytes.Contains(sfo, []byte(want)) {
			t.Errorf("PARAM.SFO doesn't have %q", want)
		}
	}
}

func TestConvertDisc(t *testing.T) {
	t.Parallel()

	img := image(2, config)
	b := convert(t, newTemplate(t), ps1.Options{Title: gameTitle}, disc(t, img))
	psar := section(t, b, pbp.DataPSAR)

	if want := "_SLUS_01342\x00"; !bytes.HasPrefix(psar[0x400:], []byte(want)) {
		t.Errorf("got ID %q, want %q", psar[0x400:][:len(want)], want)
	}

	if want := gameTitle + "\x00"; !bytes.HasPrefix(psar[0x122c:], []byte(want)) {
		t.Errorf("got title %q, want %q", psar[0x122c:][:len(want)], want)
	}

	// 40 sectors and the 2 second pregap
	toc := []byte("\x41\x00\xa0\x00\x00\x00\x00\x01\x20\x00\x41\x00\xa1\x00\x00\x00\x00\x01\x00\x00" +
		"\x41\x00\xa2\x00\x00\x00\x00\x00\x02\x40\x41\x00\x01\x00\x00\x00\x00\x00\x02\x00\x00")
	if !bytes.HasPrefix(psar[0x800:], toc) {
		t.Errorf("got TOC % x", psar[0x800:][:len(toc)])
	}

	got, stored := unpack(t, psar)
	if want := append(bytes.Clone(img), make([]byte, 8*ps1.SectorSize)...); !bytes.Equal(got, want) {
		t.Error("disc image differs")
	}

	if stored != 0 {
		t.Errorf("%d blocks stored", stored)
	}
}

func TestConvertStored(t *testing.T) {
	t.Parallel()

	// The third block is now all random
	img := append(image(2, config), image(2, "")[32*ps1.SectorSize:]...)
	b := convert(t, newTemplate(t), ps1.Options{}, disc(t, img))

	got, stored := unpack(t, section(t, b, pbp.DataPSAR))
	if !bytes.Equal(got, img) || stored != 0 {
		// Two copies of the same random data compress
		t.Errorf("image same %v, %d stored", bytes.Equal(got, img), stored)
	}

	_, _ = rand.New(rand.NewSource(2)).Read(img[32*ps1.SectorSize:]) //nolint:gosec
	b = convert(t, newTemplate(t), ps1.Options{}, disc(t, img))

	if got, stored = unpack(t, section(t, b, pbp.DataPSAR)); !bytes.Equal(got, img) || stored != 1 {
		t.Errorf("image same %v, %d stored, want 1", bytes.Equal(got, img), stored)
	}
}

func TestConvertOptions(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		cnf  string
		o    ps1.Options
		want error
	}{
		"ID given":       {"", ps1.Options{ID: "SLPS00001"}, nil},
		"no ID":          {"", ps1.Options{}, ps1.ErrNoID},
		"bad ID":         {config, ps1.Options{ID: "../SLPS00"}, ps1.ErrOption},
		"longest title":  {config, ps1.Options{Title: strings.Repeat("a", 127)}, nil},
		"title too long": {config, ps1.Options{Title: strings.Repeat("a", 128)}, ps1.ErrOption},
		"title has NUL":  {config, ps1.Options{Title: "a\x00b"}, ps1.ErrOption},
		"title not UTF8": {config, ps1.Options{Title: "\xff"}, ps1.ErrOption},
	}

	for name, tt := range tests {
		f, err := os.Create(filepath.Join(t.TempDir(), "EBOOT.PBP"))
		if err != nil {
			t.Fatal(err)
		}

		if err := ps1.Convert(f, newTemplate(t), tt.o, disc(t, image(2, tt.cnf))); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", name, err, tt.want)
		}

		_ = f.Close()
	}
}

func TestDiscID(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		mode byte
		cnf  string
		want string
		err  error
	}{
		"mode 2":       {2, config, gameID, nil},
		"mode 1":       {1, config, gameID, nil},
		"directory":    {2, "BOOT=cdrom:\\GAME\\SCES_123.45;1", "SCES12345", nil},
		"no slash":     {2, "TCB = 4\nboot = cdrom:slps_000.01", "SLPS00001", nil},
		"other name":   {2, "BOOT = cdrom:\\MAIN.EXE;1", "", ps1.ErrNoID},
		"no BOOT":      {2, "TCB = 4", "", ps1.ErrNoID},
		"no SYSTEMCNF": {2, "", "", ps1.ErrNoID},
	}

	for name, tt := range tests {
		if got, err := disc(t, image(tt.mode, tt.cnf)).ID(); got != tt.want || !errors.Is(err, tt.err) {
			t.Errorf("%s: got %q, %v, want %q, %v", name, got, err, tt.want, tt.err)
		}
	}
}

func TestNewDiscInvalid(t *testing.T) {
	t.Parallel()

	img := image(2, config)

	badMode := bytes.Clone(img)
	badMode[15] = 3

	tests := map[string]struct {
		img  []byte
		size int64
		want error
	}{
		"empty":           {nil, 0, ps1.ErrFormat},
		"part of sector":  {img, 100, ps1.ErrFormat},
		"2048 sectors":    {make([]byte, 147*2048), 147 * 2048, ps1.ErrFormat},
		"no sync":         {make([]byte, 2352), 2352, ps1.ErrFormat},
		"bad mode":        {badMode, int64(len(badMode)), ps1.ErrFormat},
		"over 99 minutes": {img, 450000 * 2352, ps1.ErrUnsupported},
		"truncated":       {nil, 2352, io.ErrUnexpectedEOF},
	}

	for name, tt := range tests {
		if _, err := ps1.NewDisc(bytes.NewReader(tt.img), tt.size); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", name, err, tt.want)
		}
	}
}

func TestNewTemplateInvalid(t *testing.T) {
	t.Parallel()

	change := func(offset int, value string) []byte {
		b := template(t)
		copy(b[offset:], value)

		return b
	}

	const start = psarOffset + 0x400 + edat.PGDSize

	encrypt := func(elf string, key []byte) []byte {
		return templateWith(t, ps1.EncryptLoader(t, []byte(elf), key, 0, true))
	}

	tests := map[string][]byte{
		"not a PBP":                   change(0, "X"),
		"loader is ELF":               change(0x28, "\x7fELF"),
		"loader too long":             change(0x28+0x2c, "\x00\x10"),
		"loader too short":            change(0x28+0x2c, "\x40\x00"),
		"unknown loader":              change(0x28+0xd0, "X"),
		"loader ID":                   change(0x28+0x140, "X"),
		"loader name":                 change(0x28+0x0a, "X"),
		"loader data":                 change(0x28+0x150+0x30, "X"),
		"loader extra data":           change(0x28+0x150, "X"),
		"other game's loader":         encrypt(loader(templateSize()), make([]byte, 16)),
		"loader isn't an ELF":         encrypt("not an ELF", key(t)),
		"loader for a different size": encrypt(loader(templateSize()+1), key(t)),
		"no size check":               encrypt("\x7fELF", key(t)),
		"two size checks":             encrypt(loader(templateSize())+loader(templateSize()), key(t)),
		"no game key":                 change(psarOffset+0x400, "X"),
		"encrypted game":              change(psarOffset, "NPUMDIMG"),
		"multiple discs":              change(psarOffset, "PSTITLEIMG000000"),
		"start past end":              change(psarOffset+0x0c, "\x00\x10"),
		"no start data":               change(start, "X"),
		"no PGD":                      change(start+0x57, "X"),
		"PNG past end":                change(start+0x14, "\xff\xff\xff\xff"),
	}

	for name, b := range tests {
		if _, err := ps1.NewTemplate(bytes.NewReader(b), int64(len(b))); !errors.Is(err, ps1.ErrFormat) {
			t.Errorf("%s: got %v, want %v", name, err, ps1.ErrFormat)
		}
	}
}

func TestNewTemplateUncompressed(t *testing.T) {
	t.Parallel()

	b := templateWith(t, ps1.EncryptLoader(t, []byte(loader(templateSize())), key(t), 0, false))

	tmpl, err := ps1.NewTemplate(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}

	b = convert(t, tmpl, ps1.Options{ID: "SLUS01342"}, disc(t, image(2, "")))
	want := loader(len(section(t, b, pbp.DataPSAR)))

	if got := string(bytes.TrimRight(section(t, b, pbp.DataPSP), "\x00")); got != want {
		t.Errorf("got loader %q, want %q", got, want)
	}
}

// noise returns sectors of audio.
func noise(sectors int) []byte {
	b := make([]byte, sectors*ps1.SectorSize)
	_, _ = rand.New(rand.NewSource(int64(sectors))).Read(b) //nolint:gosec

	return b
}

func TestConvertAudio(t *testing.T) {
	t.Parallel()

	data, track2, track3 := image(2, config), noise(200), noise(33)

	const sheet = `FILE "1.bin" BINARY
  TRACK 01 MODE2/2352
    INDEX 01 00:00:00
FILE "2.bin" BINARY
  TRACK 02 AUDIO
    INDEX 00 00:00:00
    INDEX 01 00:02:00
FILE "3.bin" BINARY
  TRACK 03 AUDIO
    INDEX 01 00:00:00
`

	d, err := ps1.OpenCue(fstest.MapFS{
		"a.cue": {Data: []byte(sheet)}, "1.bin": {Data: data}, "2.bin": {Data: track2}, "3.bin": {Data: track3},
	}, "a.cue")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = d.Close() }()

	psar := section(t, convert(t, newTemplate(t), ps1.Options{}, d), pbp.DataPSAR)

	want := bytes.Join([][]byte{data, track2, track3}, nil)
	if got, _ := unpack(t, psar); int64(len(want)) != d.Size() || !bytes.HasPrefix(got, want) {
		t.Error("image isn't the tracks joined together")
	}

	// 40 sectors, then 200 with a gap of 150, then 33, all after 2 seconds
	toc := []byte{
		0x41, 0, 0xa0, 0, 0, 0, 0, 0x01, 0x20, 0x00,
		0x01, 0, 0xa1, 0, 0, 0, 0, 0x03, 0x00, 0x00,
		0x01, 0, 0xa2, 0, 0, 0, 0, 0x00, 0x05, 0x48,
		0x41, 0, 0x01, 0, 0, 0, 0, 0x00, 0x02, 0x00,
		0x01, 0, 0x02, 0, 0, 0, 0, 0x00, 0x04, 0x40,
		0x01, 0, 0x03, 0, 0, 0, 0, 0x00, 0x05, 0x15,
		0,
	}
	if got := psar[0x800:][:len(toc)]; !bytes.Equal(got, toc) {
		t.Errorf("got TOC % x, want % x", got, toc)
	}

	if got := psar[0x429]; got != 0x20 {
		t.Errorf("got audio setting %#x, want 0x20", got)
	}
}

// xorEncoder stands in for an ATRAC3 encoder: it's reversible, and buffers its
// input until it's closed.
type xorEncoder struct {
	bytes.Buffer

	w io.Writer
}

func (e *xorEncoder) Close() error {
	b := e.Bytes()
	for i := range b {
		b[i] ^= 0xff
	}

	_, err := e.w.Write(b[:len(b)-1]) // not a multiple of 16

	return err //nolint:wrapcheck
}

func audioDisc(t *testing.T) *ps1.Disc {
	t.Helper()

	d, err := ps1.OpenCue(cueFS(`FILE "a game.bin" BINARY
TRACK 01 MODE2/2352
INDEX 01 00:00:00
FILE "audio.bin" BINARY
TRACK 02 AUDIO
INDEX 00 00:00:00
INDEX 01 00:00:10
TRACK 03 AUDIO
INDEX 00 00:00:18
INDEX 01 00:00:20
`), "dir/a.cue")
	if err != nil {
		t.Fatal(err)
	}

	return d
}

func TestConvertAudioEncoder(t *testing.T) {
	t.Parallel()

	b := convert(t, newTemplate(t), ps1.Options{
		AudioEncoder: func(w io.Writer) (io.WriteCloser, error) { return &xorEncoder{w: w}, nil },
	}, audioDisc(t))
	psar := section(t, b, pbp.DataPSAR)
	pcm := noise(30)

	if psar[0x429] != 0 {
		t.Errorf("got setting %#x, want 0", psar[0x429])
	}

	// The image is the data track, and the gap after it
	want := append(image(2, config), pcm[:10*ps1.SectorSize]...)
	if got, _ := unpack(t, psar); !bytes.HasPrefix(got, want) || len(got)-len(want) >= 0x9300 {
		t.Errorf("got image of %d bytes, want %d", len(got), len(want))
	}

	for i, want := range [][]byte{pcm[10*ps1.SectorSize : 20*ps1.SectorSize], pcm[20*ps1.SectorSize:]} {
		entry := psar[0xc00+i*16:]
		offset, size := binary.LittleEndian.Uint32(entry), binary.LittleEndian.Uint32(entry[4:])

		got := bytes.Clone(psar[0x100000+offset:][:size])
		for i := range got {
			got[i] ^= 0xff
		}

		if offset%16 != 0 || !bytes.Equal(got, want[:len(want)-1]) {
			t.Errorf("track %d: wrong audio, %d bytes at %#x", i+2, size, offset)
		}
	}
}

func TestConvertAudioEncoderError(t *testing.T) {
	t.Parallel()

	f, err := os.Create(filepath.Join(t.TempDir(), "EBOOT.PBP"))
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	err = ps1.Convert(f, newTemplate(t), ps1.Options{
		AudioEncoder: func(io.Writer) (io.WriteCloser, error) { return nil, io.ErrNoProgress },
	}, audioDisc(t))
	if !errors.Is(err, io.ErrNoProgress) {
		t.Errorf("got error %v, want %v", err, io.ErrNoProgress)
	}
}

func cueFS(sheet string) fstest.MapFS {
	return fstest.MapFS{
		"dir/a.cue":      {Data: []byte(sheet)},
		"dir/a game.bin": {Data: image(2, config)},
		"dir/audio.bin":  {Data: noise(30)},
		"dir/short.bin":  {Data: noise(30)[1:]},
	}
}

func TestOpenCue(t *testing.T) {
	t.Parallel()

	const track = "FILE \"a game.bin\" BINARY\r\n  TRACK 01 MODE2/2352\r\n    INDEX 01 00:00:00\r\n"

	const audio = "  TRACK 02 AUDIO\r\n    INDEX 00 00:00:10\r\n    INDEX 01 00:00:20\r\n"

	tests := map[string]struct {
		cue  string
		want error
	}{
		"one track":    {track, nil},
		"BOM":          {"\ufeff" + track, nil},
		"unquoted":     {strings.ReplaceAll(track, `"`, ""), nil},
		"lower case":   {strings.ToLower(track), nil},
		"CD audio":     {track + "FILE \"audio.bin\" BINARY\r\n" + audio, nil},
		"audio in one": {track + audio, nil},
		"no index":     {track + "  TRACK 02 AUDIO\r\n", ps1.ErrFormat},
		"only index 0": {track + "  TRACK 02 AUDIO\r\n    INDEX 00 00:00:10\r\n", ps1.ErrFormat},
		"past the end": {strings.Replace(track+audio, "00:00:20", "00:00:40", 1), ps1.ErrFormat},
		"out of order": {strings.Replace(track+audio, "00:00:20", "00:00:00", 1), ps1.ErrFormat},
		"bad time":     {strings.Replace(track+audio, "00:00:20", "00:00:75", 1), ps1.ErrFormat},
		"track number": {strings.Replace(track+audio, "TRACK 02", "TRACK 03", 1), ps1.ErrFormat},
		"index first":  {"INDEX 01 00:00:00\r\n" + track, ps1.ErrFormat},
		"track first":  {audio + track, ps1.ErrFormat},
		"pregap":       {track + strings.Replace(audio, "INDEX 00", "PREGAP", 1), ps1.ErrUnsupported},
		"second data":  {track + strings.Replace(audio, "AUDIO", "MODE2/2352", 1), ps1.ErrUnsupported},
		"no audio":     {track + "FILE \"c.bin\" BINARY\r\n" + audio, os.ErrNotExist},
		"part sector":  {track + "FILE \"short.bin\" BINARY\r\n" + audio, ps1.ErrFormat},
		"empty file":   {"FILE \"b.bin\" BINARY\r\n" + track, ps1.ErrFormat},
		"audio only":   {strings.Replace(track, "MODE2/2352", "AUDIO", 1), ps1.ErrUnsupported},
		"2048 sectors": {strings.Replace(track, "2352", "2048", 1), ps1.ErrUnsupported},
		"WAVE":         {strings.Replace(track, "BINARY", "WAVE", 1), ps1.ErrUnsupported},
		"late start":   {strings.Replace(track, "00:00:00", "00:02:00", 1), ps1.ErrUnsupported},
		"no track":     {"FILE \"a game.bin\" BINARY", ps1.ErrFormat},
		"empty":        {"", ps1.ErrFormat},
		"missing file": {strings.Replace(track, "a game", "b", 1), os.ErrNotExist},
		"escapes":      {strings.Replace(track, "a game", "../../b", 1), os.ErrNotExist},
	}

	for name, tt := range tests {
		d, err := ps1.OpenCue(cueFS(tt.cue), "dir/a.cue")
		if !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", name, err, tt.want)
		}

		if err != nil {
			continue
		}

		if id, err := d.ID(); err != nil || id != gameID {
			t.Errorf("%s: got ID %q, %v", name, id, err)
		}

		if err := d.Close(); err != nil {
			t.Error(err)
		}
	}
}

// Set PSP_TEST_PS1_CUE to the cue sheet of a game with a single track, and
// PSP_TEST_PS1_TEMPLATE to the EBOOT.PBP of a PS1 Classic.
func TestConvertSample(t *testing.T) {
	t.Parallel()

	name, tmplName := os.Getenv("PSP_TEST_PS1_CUE"), os.Getenv("PSP_TEST_PS1_TEMPLATE")
	if name == "" || tmplName == "" {
		t.Skip("PSP_TEST_PS1_CUE and PSP_TEST_PS1_TEMPLATE not set")
	}

	b, err := os.ReadFile(tmplName) //nolint:gosec // chosen by whoever runs the test
	if err != nil {
		t.Fatal(err)
	}

	tmpl, err := ps1.NewTemplate(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}

	d, err := ps1.OpenCue(os.DirFS(filepath.Dir(name)), filepath.Base(name))
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = d.Close() }()

	img, _ := unpack(t, section(t, convert(t, tmpl, ps1.Options{}, d), pbp.DataPSAR))
	if int64(len(img)) < d.Size() || int64(len(img)) >= d.Size()+blockSize {
		t.Errorf("image is %d bytes, want %d", len(img), d.Size())
	}

	// With one file, the image is that file
	want, err := os.ReadFile(strings.TrimSuffix(name, ".cue") + ".bin") //nolint:gosec
	if err == nil && !bytes.HasPrefix(img, want) {
		t.Error("image doesn't match the disc")
	}
}
