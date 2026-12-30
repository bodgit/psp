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
func convert(t *testing.T, d *ps1.Disc, tmpl *ps1.Template, o ps1.Options) []byte {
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

	if err := ps1.Convert(f, d, tmpl, o); err != nil {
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
func checkStart(t *testing.T, psar []byte, end uint32) {
	t.Helper()

	le := binary.LittleEndian

	start := le.Uint32(psar[0x0c:])
	if start < end || start >= end+16 || start%16 != 0 {
		t.Errorf("start data at %#x, blocks end at %#x", start, end)
	}

	if !bytes.HasPrefix(psar[start:], []byte("STARTDAT")) {
		t.Error("no start data")
	}

	if pgd := le.Uint32(psar[0x1220:]); !bytes.HasPrefix(psar[pgd:], []byte("\x00PGD")) {
		t.Errorf("no PGD at %#x", pgd)
	}
}

// unpack returns the disc image in a DATA.PSAR and how many of its blocks are
// stored, checking it's followed by the start data.
func unpack(t *testing.T, psar []byte) ([]byte, int) {
	t.Helper()

	var (
		img    []byte
		stored int
		end    uint32
	)

	le := binary.LittleEndian

	for e := psar[0x4000:blocksOffset]; le.Uint32(e[4:]) != 0; e = e[32:] {
		offset, size := le.Uint32(e), le.Uint32(e[4:])
		if offset != end {
			t.Errorf("block at %d, want %d", offset, end)
		}

		end = offset + size

		b := psar[blocksOffset+offset:][:size]
		if size == blockSize {
			stored++
		} else {
			var err error
			if b, err = io.ReadAll(flate.NewReader(bytes.NewReader(b))); err != nil {
				t.Fatal(err)
			}
		}

		if len(b) != blockSize {
			t.Fatalf("block of %d bytes", len(b))
		}

		img = append(img, b...)
	}

	checkStart(t, psar, blocksOffset+end)

	return img, stored
}

func TestConvert(t *testing.T) {
	t.Parallel()

	b := convert(t, disc(t, image(2, config)), newTemplate(t), ps1.Options{Title: "A Game™", Background: []byte("PIC1")})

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
	for _, want := range []string{"SLUS01342\x00", "A Game™\x00", "ME\x00"} {
		if !bytes.Contains(sfo, []byte(want)) {
			t.Errorf("PARAM.SFO doesn't have %q", want)
		}
	}
}

func TestConvertDisc(t *testing.T) {
	t.Parallel()

	img := image(2, config)
	b := convert(t, disc(t, img), newTemplate(t), ps1.Options{Title: "A Game™"})
	psar := section(t, b, pbp.DataPSAR)

	if want := "_SLUS_01342\x00"; !bytes.HasPrefix(psar[0x400:], []byte(want)) {
		t.Errorf("got ID %q, want %q", psar[0x400:][:len(want)], want)
	}

	if want := "A Game™\x00"; !bytes.HasPrefix(psar[0x122c:], []byte(want)) {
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
	b := convert(t, disc(t, img), newTemplate(t), ps1.Options{})

	got, stored := unpack(t, section(t, b, pbp.DataPSAR))
	if !bytes.Equal(got, img) || stored != 0 {
		// Two copies of the same random data compress
		t.Errorf("image same %v, %d stored", bytes.Equal(got, img), stored)
	}

	_, _ = rand.New(rand.NewSource(2)).Read(img[32*ps1.SectorSize:]) //nolint:gosec
	b = convert(t, disc(t, img), newTemplate(t), ps1.Options{})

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

		if err := ps1.Convert(f, disc(t, image(2, tt.cnf)), newTemplate(t), tt.o); !errors.Is(err, tt.want) {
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

	b = convert(t, disc(t, image(2, "")), tmpl, ps1.Options{ID: "SLUS01342"})
	want := loader(len(section(t, b, pbp.DataPSAR)))

	if got := string(bytes.TrimRight(section(t, b, pbp.DataPSP), "\x00")); got != want {
		t.Errorf("got loader %q, want %q", got, want)
	}
}

func TestOpenCue(t *testing.T) {
	t.Parallel()

	const track = "FILE \"a game.bin\" BINARY\r\n  TRACK 01 MODE2/2352\r\n    INDEX 01 00:00:00\r\n"

	tests := map[string]struct {
		cue  string
		want error
	}{
		"one track":    {track, nil},
		"BOM":          {"\ufeff" + track, nil},
		"unquoted":     {strings.ReplaceAll(track, `"`, ""), nil},
		"lower case":   {strings.ToLower(track), nil},
		"CD audio":     {track + "FILE \"b.bin\" BINARY\r\n  TRACK 02 AUDIO\r\n", ps1.ErrUnsupported},
		"audio in one": {track + "  TRACK 02 AUDIO\r\n", ps1.ErrUnsupported},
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
		fsys := fstest.MapFS{"dir/a.cue": {Data: []byte(tt.cue)}, "dir/a game.bin": {Data: image(2, config)}}

		d, err := ps1.OpenCue(fsys, "dir/a.cue")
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

	img, _ := unpack(t, section(t, convert(t, d, tmpl, ps1.Options{}), pbp.DataPSAR))
	if int64(len(img)) < d.Size() || int64(len(img)) >= d.Size()+blockSize {
		t.Errorf("image is %d bytes, want %d", len(img), d.Size())
	}
}
