package ps1

import (
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
)

// maxCueSize bounds the size of a cue sheet, which are at most a few KiB.
const maxCueSize = 1 << 20

// OpenCue opens the disc described by the cue sheet name in fsys, such as
// os.DirFS. Files in fsys must implement io.ReaderAt, which those in a zip
// don't. The Disc must be closed.
func OpenCue(fsys fs.FS, name string) (*Disc, error) {
	b, err := readCue(fsys, name)
	if err != nil {
		return nil, err
	}

	image, err := parseCue(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}

	f, err := fsys.Open(path.Join(path.Dir(name), image))
	if err != nil {
		return nil, fmt.Errorf("ps1: %w", err)
	}

	d, err := fileDisc(f)
	if err != nil {
		_ = f.Close()

		return nil, fmt.Errorf("%s: %w", image, err)
	}

	d.closer = f

	return d, nil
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

func fileDisc(f fs.File) (*Disc, error) {
	fi, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("ps1: %w", err)
	}

	r, ok := f.(io.ReaderAt)
	if !ok {
		return nil, fmt.Errorf("%w: file can't be read at an offset", ErrUnsupported)
	}

	return NewDisc(r, fi.Size())
}

// parseCue returns the name of the image in a cue sheet, which must have only
// a data track, starting at the beginning of it.
func parseCue(sheet string) (string, error) {
	var c cue

	for line := range strings.Lines(strings.TrimPrefix(sheet, "\ufeff")) {
		command, args, _ := strings.Cut(strings.TrimSpace(line), " ")
		args = strings.TrimSpace(args)

		var err error

		switch strings.ToUpper(command) {
		case "FILE":
			err = c.file(args)
		case "TRACK":
			err = c.track(args)
		case "INDEX":
			err = c.index(args)
		}

		if err != nil {
			return "", err
		}
	}

	if c.image == "" || c.tracks == 0 {
		return "", fmt.Errorf("%w: cue sheet has no track", ErrFormat)
	}

	return c.image, nil
}

type cue struct {
	image  string
	tracks int
}

func (c *cue) file(args string) error {
	if c.image != "" {
		return fmt.Errorf("%w: more than one track", ErrUnsupported)
	}

	i := strings.LastIndex(args, " ")
	if i < 0 || !strings.EqualFold(args[i+1:], "BINARY") {
		return fmt.Errorf("%w: FILE %s", ErrUnsupported, args)
	}

	c.image = strings.Trim(strings.TrimSpace(args[:i]), `"`)

	return nil
}

func (c *cue) track(args string) error {
	if c.tracks++; c.tracks > 1 {
		return fmt.Errorf("%w: more than one track", ErrUnsupported)
	}

	_, mode, _ := strings.Cut(args, " ")

	switch mode = strings.ToUpper(strings.TrimSpace(mode)); mode {
	case "MODE1/2352", "MODE2/2352":
		return nil
	default:
		return fmt.Errorf("%w: %s track", ErrUnsupported, mode)
	}
}

func (c *cue) index(args string) error {
	if n, at, _ := strings.Cut(args, " "); n == "01" && strings.TrimSpace(at) != "00:00:00" {
		return fmt.Errorf("%w: track starts at %s", ErrUnsupported, at)
	}

	return nil
}
