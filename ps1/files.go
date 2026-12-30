package ps1

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sort"
)

// joinedFiles is one or more files, one after the other.
type joinedFiles struct {
	parts []filePart
	size  int64
}

type filePart struct {
	f   fs.File
	r   io.ReaderAt
	end int64 // offset in all of them
}

// ReadAt implements io.ReaderAt.
func (m *joinedFiles) ReadAt(b []byte, off int64) (int, error) {
	if off < 0 {
		return 0, fmt.Errorf("%w: negative offset", ErrFormat)
	}

	i := sort.Search(len(m.parts), func(i int) bool { return m.parts[i].end > off })
	n := 0

	for ; i < len(m.parts) && n < len(b); i++ {
		p := m.parts[i]

		var start int64
		if i > 0 {
			start = m.parts[i-1].end
		}

		pos := off + int64(n)
		want := min(int64(len(b)-n), p.end-pos)

		if err := readFullAt(p.r, b[n:][:want], pos-start); err != nil {
			return n, err
		}

		n += int(want)
	}

	if n < len(b) {
		return n, io.EOF
	}

	return n, nil
}

// Close closes all of the files.
func (m *joinedFiles) Close() error {
	errs := make([]error, 0, len(m.parts))
	for _, p := range m.parts {
		errs = append(errs, p.f.Close())
	}

	return errors.Join(errs...)
}

// add opens a file and adds it to the end, returning its size.
func (m *joinedFiles) add(fsys fs.FS, name string) (int64, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return 0, fmt.Errorf("ps1: %w", err)
	}

	// Closed with the rest even if there's an error
	m.parts = append(m.parts, filePart{f: f, end: m.size})
	part := &m.parts[len(m.parts)-1]

	fi, err := f.Stat()
	if err != nil {
		return 0, fmt.Errorf("ps1: %w", err)
	}

	var ok bool
	if part.r, ok = f.(io.ReaderAt); !ok {
		return 0, fmt.Errorf("%w: %s can't be read at an offset", ErrUnsupported, name)
	}

	size := fi.Size()
	if size <= 0 || size%SectorSize != 0 {
		return 0, fmt.Errorf("%w: %s, of %d bytes, isn't whole %d-byte sectors", ErrFormat, name, size, SectorSize)
	}

	if size > maxFrames*SectorSize-m.size {
		return 0, fmt.Errorf("%w: disc is too long", ErrUnsupported)
	}

	m.size += size
	part.end = m.size

	return size, nil
}
