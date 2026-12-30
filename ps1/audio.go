package ps1

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// writeAudio encodes the audio tracks to out, returning the table of them.
// Offsets in it are relative to base.
func (o *Options) writeAudio(out *sink, d *Disc, base int64) ([]byte, error) {
	table := make([]byte, 0, (len(d.tracks)-1)*audioEntrySize)

	for i := 1; i < len(d.tracks); i++ {
		// A track is played up to the start of the next, so that has any gap
		// between them
		end := d.sectors
		if i+1 < len(d.tracks) {
			end = d.tracks[i+1].start
		}

		start := d.tracks[i].start
		offset := out.align(base)

		if err := o.encode(out, io.NewSectionReader(d.r, start*SectorSize, (end-start)*SectorSize)); err != nil {
			return nil, fmt.Errorf("ps1: track %d: %w", i+1, err)
		}

		size := out.seek(0, io.SeekCurrent) - base - offset

		// The last field is a key the audio is scrambled with. Zero is for
		// audio that isn't. A disc is at most 1 GiB, so these can't overflow
		entry := make([]byte, audioEntrySize)
		binary.LittleEndian.PutUint32(entry, uint32(offset))   //nolint:gosec
		binary.LittleEndian.PutUint32(entry[4:], uint32(size)) //nolint:gosec
		table = append(table, entry...)
	}

	return table, out.err
}

func (o *Options) encode(out *sink, pcm io.Reader) error {
	w, err := o.AudioEncoder(sinkWriter{out})
	if err != nil {
		return err
	}

	_, err = io.Copy(w, pcm)

	return errors.Join(err, w.Close())
}

// sinkWriter is a sink as an io.Writer.
type sinkWriter struct {
	s *sink
}

func (w sinkWriter) Write(b []byte) (int, error) {
	if w.s.write(b); w.s.err != nil {
		return 0, w.s.err
	}

	return len(b), nil
}
