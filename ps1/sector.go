package ps1

import (
	"bytes"
	"encoding/binary"
	"sync"
)

const (
	// Layout of a mode 2 sector. Form 1 has 2048 bytes of data, then an
	// EDC and ECC. Form 2 has more data, and an EDC that's optional.
	addressOffset       = 12
	subheaderOffset     = 16
	subsectorModeOffset = 18
	edcOffset           = 2072
	eccPOffset          = 2076
	eccQOffset          = 2248

	mode2 = 2
	form2 = 0x20 // in the submode
)

// stripBlock clears the parts of each sector in a block that the emulator can
// work out again: the sync pattern and address, and the EDC and ECC of form 1.
// lba is the address of the first sector. If any sector has something else in
// those parts, or isn't mode 2, it returns false and the block isn't changed.
func stripBlock(block []byte, lba int64) bool {
	for i := range sectorsPerBlock {
		if !standardSector(block[i*SectorSize:][:SectorSize], lba+int64(i)) {
			return false
		}
	}

	for i := range sectorsPerBlock {
		s := block[i*SectorSize:][:SectorSize]
		clear(s[:sectorModeOffset])

		if s[subsectorModeOffset]&form2 == 0 {
			clear(s[edcOffset:])
		}
	}

	return true
}

// standardSector returns whether the parts of a mode 2 sector that stripBlock
// clears are what they should be.
func standardSector(s []byte, lba int64) bool {
	address := sectorAddress(lba)

	if string(s[:addressOffset]) != sectorSync || !bytes.Equal(s[addressOffset:sectorModeOffset], address[:]) ||
		s[sectorModeOffset] != mode2 {
		return false
	}

	if s[subsectorModeOffset]&form2 != 0 {
		return true
	}

	want := errorCodes(s)

	return bytes.Equal(s[edcOffset:], want[:])
}

// sectorAddress returns the minute, second and frame of a sector, in BCD.
func sectorAddress(sector int64) [3]byte {
	sector += pregapFrames
	seconds := sector / framesPerSecond

	return [3]byte{bcd(seconds / secondsPerMin), bcd(seconds % secondsPerMin), bcd(sector % framesPerSecond)}
}

func bcd(n int64) byte {
	return byte(n/10<<4 | n%10) //nolint:gosec // n < 100
}

// errorCodes returns the EDC and ECC of a mode 2 form 1 sector.
func errorCodes(s []byte) [SectorSize - edcOffset]byte {
	t := errorTables()

	var edc uint32
	for _, b := range s[subheaderOffset:edcOffset] {
		edc = edc>>8 ^ t.edc[byte(edc)^b]
	}

	// The ECC is worked out as if the address and mode were zero
	var b [SectorSize]byte

	copy(b[subheaderOffset:], s[subheaderOffset:edcOffset])
	binary.LittleEndian.PutUint32(b[edcOffset:], edc)

	t.parity(b[eccPOffset:eccQOffset], b[addressOffset:eccPOffset], 2, 86)
	t.parity(b[eccQOffset:], b[addressOffset:eccQOffset], 86, 88)

	return [SectorSize - edcOffset]byte(b[edcOffset:])
}

type tables struct {
	edc            [256]uint32
	double, divide [256]byte // in GF(2^8), the second dividing by 3
}

//nolint:gochecknoglobals
var errorTables = sync.OnceValue(func() *tables {
	const (
		edcPolynomial = 0xd8018001
		eccPolynomial = 0x11d
	)

	t := new(tables)

	for i := range 256 {
		v := uint32(i)
		for range 8 {
			v = v>>1 ^ v&1*edcPolynomial
		}

		t.edc[i] = v

		d := i<<1 ^ i>>7*eccPolynomial
		t.double[i] = byte(d)
		t.divide[byte(i^d)] = byte(i)
	}

	return t
})

// parity fills dst with the two parity bytes for each vector of src. Vectors
// start at pairs of bytes that are start apart, and step through src by step.
func (t *tables) parity(dst, src []byte, start, step int) {
	count := len(dst) / 2

	for i := range count {
		var a, b byte

		pos := i/2*start + i%2
		for range len(src) / count {
			a = t.double[a^src[pos]]
			b ^= src[pos]

			if pos += step; pos >= len(src) {
				pos -= len(src)
			}
		}

		a = t.divide[t.double[a]^b]
		dst[i], dst[count+i] = a, a^b
	}
}
