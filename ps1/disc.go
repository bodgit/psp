package ps1

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

const (
	// SectorSize is the size of a raw CD sector, with its headers and error
	// correction.
	SectorSize = 2352

	framesPerSecond = 75
	secondsPerMin   = 60
	pregapFrames    = 2 * framesPerSecond
	maxFrames       = 100*secondsPerMin*framesPerSecond - 1 // 99:59:74
	maxTracks       = 99

	// Layout of a raw sector. The data of a mode 2 sector follows an extra
	// subheader.
	sectorSync       = "\x00\xff\xff\xff\xff\xff\xff\xff\xff\xff\xff\x00"
	sectorModeOffset = 15
	mode1DataOffset  = 16
	mode2DataOffset  = 24
	dataSize         = 2048

	// Layout of an ISO 9660 filesystem.
	volumeSector     = 16
	volumeMagic      = "\x01CD001"
	volumeRootOffset = 156
	recordExtent     = 2
	recordSize       = 10
	recordNameLength = 32
	recordName       = 33
	maxRootSectors   = 64

	configName = "SYSTEM.CNF"
)

// discIDRegexp matches the name of a game's program, such as SLUS_013.42.
var discIDRegexp = regexp.MustCompile(`(?i)\b([A-Z]{4})[_-]([0-9]{3})\.?([0-9]{2})\b`)

// Disc is an image of a disc, of raw sectors. It has a data track and maybe
// audio tracks.
type Disc struct {
	r       io.ReaderAt
	sectors int64
	tracks  []track
	mode    byte
	closer  io.Closer
}

type track struct {
	start int64 // sector, after any gap before it
	audio bool
}

// NewDisc returns the disc with a single data track whose image is the first
// size bytes of r. The image must be of raw 2352-byte sectors.
func NewDisc(r io.ReaderAt, size int64) (*Disc, error) {
	return newDisc(r, size, []track{{}})
}

func newDisc(r io.ReaderAt, size int64, tracks []track) (*Disc, error) {
	if size <= 0 || size%SectorSize != 0 {
		return nil, fmt.Errorf("%w: image of %d bytes isn't whole %d-byte sectors", ErrFormat, size, SectorSize)
	}

	d := &Disc{r: r, sectors: size / SectorSize, tracks: tracks}

	for i := 1; i < len(tracks); i++ {
		if tracks[i].start <= tracks[i-1].start {
			return nil, fmt.Errorf("%w: track %d starts before track %d", ErrFormat, i+1, i)
		}
	}

	if d.sectors > maxFrames-pregapFrames {
		return nil, fmt.Errorf("%w: %d sectors is too long", ErrUnsupported, d.sectors)
	}

	b, err := d.sector(0)
	if err != nil {
		return nil, err
	}

	if !bytes.HasPrefix(b, []byte(sectorSync)) {
		return nil, fmt.Errorf("%w: image doesn't start with a data sector", ErrFormat)
	}

	if d.mode = b[sectorModeOffset]; d.mode != 1 && d.mode != 2 {
		return nil, fmt.Errorf("%w: sector mode %d", ErrFormat, d.mode)
	}

	return d, nil
}

// Size returns the size of the image.
func (d *Disc) Size() int64 {
	return d.sectors * SectorSize
}

// Close closes the image, if it was opened by OpenCue.
func (d *Disc) Close() error {
	if d.closer == nil {
		return nil
	}

	if err := d.closer.Close(); err != nil {
		return fmt.Errorf("ps1: %w", err)
	}

	return nil
}

// ID returns the ID of the game on the disc, such as SLUS01342, from the name
// of the program its SYSTEM.CNF says to run. It returns ErrNoID if there isn't
// one, as with some early games.
func (d *Disc) ID() (string, error) {
	volume, err := d.data(volumeSector)
	if err != nil {
		return "", err
	}

	if !bytes.HasPrefix(volume, []byte(volumeMagic)) {
		return "", fmt.Errorf("%w: no ISO 9660 filesystem", ErrNoID)
	}

	root := volume[volumeRootOffset:]
	start := int64(binary.LittleEndian.Uint32(root[recordExtent:]))
	sectors := (int64(binary.LittleEndian.Uint32(root[recordSize:])) + dataSize - 1) / dataSize

	for i := range min(sectors, maxRootSectors) {
		b, err := d.data(start + i)
		if err != nil {
			return "", err
		}

		extent, size, ok := findFile(b, configName)
		if !ok {
			continue
		}

		if b, err = d.data(extent); err != nil {
			return "", err
		}

		return parseConfig(b[:min(size, dataSize)])
	}

	return "", fmt.Errorf("%w: no %s", ErrNoID, configName)
}

// findFile returns the first sector and size of the named file, if it is in
// the directory sector b.
func findFile(b []byte, name string) (int64, int64, bool) {
	// A record can't cross a sector, so the rest is zero-filled
	for len(b) > recordName && int(b[0]) > recordName && int(b[0]) <= len(b) {
		r := b[:b[0]]
		b = b[b[0]:]

		n := r[recordName:]
		n = n[:min(len(n), int(r[recordNameLength]))]

		// Names have a version, such as ;1
		if got, _, _ := strings.Cut(string(n), ";"); !strings.EqualFold(got, name) {
			continue
		}

		return int64(binary.LittleEndian.Uint32(r[recordExtent:])),
			int64(binary.LittleEndian.Uint32(r[recordSize:])), true
	}

	return 0, 0, false
}

// parseConfig returns the disc ID from the BOOT line of a SYSTEM.CNF, such as
// BOOT = cdrom:\SLUS_013.42;1.
func parseConfig(b []byte) (string, error) {
	for line := range strings.Lines(string(b)) {
		k, v, ok := strings.Cut(line, "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(k), "BOOT") {
			continue
		}

		if m := discIDRegexp.FindStringSubmatch(v); m != nil {
			return strings.ToUpper(m[1] + m[2] + m[3]), nil
		}

		return "", fmt.Errorf("%w: program is %q", ErrNoID, strings.TrimSpace(v))
	}

	return "", fmt.Errorf("%w: no BOOT in %s", ErrNoID, configName)
}

// sector returns the raw sector n.
func (d *Disc) sector(n int64) ([]byte, error) {
	if n < 0 || n >= d.sectors {
		return nil, fmt.Errorf("%w: no sector %d", ErrFormat, n)
	}

	b := make([]byte, SectorSize)
	if err := readFullAt(d.r, b, n*SectorSize); err != nil {
		return nil, err
	}

	return b, nil
}

// data returns the data in the sector n.
func (d *Disc) data(n int64) ([]byte, error) {
	b, err := d.sector(n)
	if err != nil {
		return nil, err
	}

	if b[sectorModeOffset] == 1 {
		return b[mode1DataOffset:][:dataSize], nil
	}

	return b[mode2DataOffset:][:dataSize], nil
}

// hasAudio returns whether there are any audio tracks.
func (d *Disc) hasAudio() bool {
	return len(d.tracks) > 1
}

// toc returns the table of contents, as in the lead-in of the disc: the first
// and last tracks, the end of the disc, and then each track.
func (d *Disc) toc() []byte {
	const (
		dataTrack  = 0x41
		audioTrack = 0x01
		typeXA     = 0x20
		first      = 0xa0
		last       = 0xa1
		end        = 0xa2
		entrySize  = 10
	)

	bcd := func(n int64) byte { return byte(n/10<<4 | n%10) } //nolint:gosec // n < 100

	kind := func(t track) byte {
		if t.audio {
			return audioTrack
		}

		return dataTrack
	}

	b := make([]byte, 0, (len(d.tracks)+3)*entrySize)
	position := func(kind, point byte, sector int64) {
		sector += pregapFrames
		b = append(b, kind, 0, point, 0, 0, 0, 0,
			bcd(sector/framesPerSecond/secondsPerMin), bcd(sector/framesPerSecond%secondsPerMin), bcd(sector%framesPerSecond))
	}

	var discType byte
	if d.mode == 2 {
		discType = typeXA
	}

	lastKind := kind(d.tracks[len(d.tracks)-1])

	b = append(b, dataTrack, 0, first, 0, 0, 0, 0, 1, discType, 0)
	b = append(b, lastKind, 0, last, 0, 0, 0, 0, bcd(int64(len(d.tracks))), 0, 0)
	position(lastKind, end, d.sectors)

	for i, t := range d.tracks {
		position(kind(t), bcd(int64(i+1)), t.start)
	}

	return b
}

func readFullAt(r io.ReaderAt, b []byte, off int64) error {
	// ReadAt can return io.EOF with the last of the data
	n, err := r.ReadAt(b, off)
	if n == len(b) {
		return nil
	}

	if err == nil || errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}

	return fmt.Errorf("ps1: %w", err)
}
