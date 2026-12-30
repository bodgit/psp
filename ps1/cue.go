package ps1

import (
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// maxCueSize bounds the size of a cue sheet, which are at most a few KiB.
const maxCueSize = 1 << 20

// timeRegexp matches minutes, seconds and frames.
var timeRegexp = regexp.MustCompile(`^([0-9]{2}):([0-5][0-9]):([0-6][0-9]|7[0-4])$`)

// OpenCue opens the disc described by the cue sheet name in fsys, such as
// os.DirFS. The tracks can be in one file or several, and must be a data track
// followed by any number of audio tracks. Files in fsys must implement
// io.ReaderAt, which those in a zip don't. The Disc must be closed.
func OpenCue(fsys fs.FS, name string) (*Disc, error) {
	b, err := readCue(fsys, name)
	if err != nil {
		return nil, err
	}

	c, err := parseCue(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}

	img := new(joinedFiles)

	d, err := c.open(fsys, path.Dir(name), img)
	if err != nil {
		_ = img.Close()

		return nil, fmt.Errorf("%s: %w", name, err)
	}

	d.closer = img

	return d, nil
}

// open opens the files, adding them to img.
func (c *cue) open(fsys fs.FS, dir string, img *joinedFiles) (*Disc, error) {
	var tracks []track

	for _, file := range c.files {
		start := img.size / SectorSize

		size, err := img.add(fsys, path.Join(dir, file.name))
		if err != nil {
			return nil, err
		}

		for _, t := range file.tracks {
			if t.start >= size/SectorSize {
				return nil, fmt.Errorf("%w: track %d starts after the end of %s", ErrFormat, len(tracks)+1, file.name)
			}

			t.start += start
			tracks = append(tracks, t)
		}
	}

	return newDisc(img, img.size, tracks)
}

func readCue(fsys fs.FS, name string) (string, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return "", fmt.Errorf("ps1: %w", err)
	}

	defer func() { _ = f.Close() }()

	b, err := io.ReadAll(io.LimitReader(f, maxCueSize+1))
	if err != nil {
		return "", fmt.Errorf("ps1: %w", err)
	}

	if len(b) > maxCueSize {
		return "", fmt.Errorf("%w: %s isn't a cue sheet", ErrFormat, name)
	}

	return string(b), nil
}

// parseCue returns the files and tracks in a cue sheet.
func parseCue(sheet string) (*cue, error) {
	c := new(cue)

	for line := range strings.Lines(strings.TrimPrefix(sheet, "\ufeff")) {
		command, args, _ := strings.Cut(strings.TrimSpace(line), " ")
		args = strings.TrimSpace(args)

		var err error

		switch command = strings.ToUpper(command); command {
		case "FILE":
			err = c.file(args)
		case "TRACK":
			err = c.track(args)
		case "INDEX":
			err = c.index(args)
		case "PREGAP", "POSTGAP":
			err = fmt.Errorf("%w: %s that isn't in the image", ErrUnsupported, command)
		}

		if err != nil {
			return nil, err
		}
	}

	if err := c.finishTrack(); err != nil {
		return nil, err
	}

	if c.tracks == 0 {
		return nil, fmt.Errorf("%w: cue sheet has no track", ErrFormat)
	}

	return c, nil
}

type cue struct {
	files  []cueFile
	tracks int
	start  int64 // of the current track, or -1 if not known yet
}

type cueFile struct {
	name   string
	tracks []track // with start being relative to the file
}

func (c *cue) file(args string) error {
	if err := c.finishTrack(); err != nil {
		return err
	}

	i := strings.LastIndex(args, " ")
	if i < 0 || !strings.EqualFold(args[i+1:], "BINARY") {
		return fmt.Errorf("%w: FILE %s", ErrUnsupported, args)
	}

	c.files = append(c.files, cueFile{name: strings.Trim(strings.TrimSpace(args[:i]), `"`)})

	return nil
}

func (c *cue) track(args string) error {
	if len(c.files) == 0 {
		return fmt.Errorf("%w: TRACK before FILE", ErrFormat)
	}

	f := &c.files[len(c.files)-1]
	if len(f.tracks) > 0 {
		if err := c.finishTrack(); err != nil {
			return err
		}
	}

	audio, err := c.parseTrack(args)
	if err != nil {
		return err
	}

	c.tracks++
	c.start = -1

	f.tracks = append(f.tracks, track{audio: audio})

	return nil
}

// parseTrack checks a track is the next one, returning whether it's audio.
func (c *cue) parseTrack(args string) (bool, error) {
	number, mode, _ := strings.Cut(args, " ")

	if n, err := strconv.Atoi(number); err != nil || n != c.tracks+1 || n > maxTracks {
		return false, fmt.Errorf("%w: unexpected TRACK %s", ErrFormat, args)
	}

	// The first is the only data track
	audio := c.tracks > 0

	switch mode = strings.ToUpper(strings.TrimSpace(mode)); {
	case audio && mode == "AUDIO", !audio && (mode == "MODE1/2352" || mode == "MODE2/2352"):
	default:
		return false, fmt.Errorf("%w: track %d is %s", ErrUnsupported, c.tracks+1, mode)
	}

	return audio, nil
}

// index reads where a track starts. Index 0 is the gap before it, which is
// part of the image.
func (c *cue) index(args string) error {
	n, at, _ := strings.Cut(args, " ")
	if number, err := strconv.Atoi(n); err != nil || c.tracks == 0 || number != 1 {
		if err != nil || c.tracks == 0 {
			return fmt.Errorf("%w: unexpected INDEX %s", ErrFormat, args)
		}

		return nil
	}

	at = strings.TrimSpace(at)

	m := timeRegexp.FindStringSubmatch(at)
	if m == nil {
		return fmt.Errorf("%w: INDEX %s", ErrFormat, args)
	}

	var v [3]int64
	for i := range v {
		v[i], _ = strconv.ParseInt(m[i+1], 10, 64) // Always digits
	}

	c.start = (v[0]*secondsPerMin+v[1])*framesPerSecond + v[2]

	if c.tracks == 1 && c.start != 0 {
		return fmt.Errorf("%w: track 1 starts at %s", ErrUnsupported, at)
	}

	return nil
}

// finishTrack records where the current track starts.
func (c *cue) finishTrack() error {
	if len(c.files) == 0 {
		return nil
	}

	f := &c.files[len(c.files)-1]

	if len(f.tracks) == 0 {
		return fmt.Errorf("%w: no track in %s", ErrFormat, f.name)
	}

	if c.start < 0 {
		return fmt.Errorf("%w: track %d has no INDEX 01", ErrFormat, c.tracks)
	}

	f.tracks[len(f.tracks)-1].start = c.start

	return nil
}
