package cso

// Shift returns the index shift used for an image of size bytes.
func Shift(size int64) uint {
	return shift(&header{size: size, blockSize: BlockSize})
}

// SetShift overrides the index shift, before anything is written, as only an
// image of 2 GiB or more needs one.
func (cw *Writer) SetShift(s uint) {
	cw.hdr.shift = s
}
