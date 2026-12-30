package ps1

import (
	"encoding/binary"
)

const (
	sfoMagic      = "\x00PSF"
	sfoVersion    = 0x101
	sfoHeaderSize = 20
	sfoEntrySize  = 16
	sfoAlign      = 4

	sfoString  = 0x0204
	sfoInteger = 0x0404

	// These are the values in PS1 Classics.
	regionAll     = 0x8000
	parentalLevel = 3
)

// sfoEntry is an entry in a PARAM.SFO, its value taking up size bytes.
type sfoEntry struct {
	key  string
	typ  uint16
	data []byte
	size int
}

func sfoText(key, value string, size int) sfoEntry {
	return sfoEntry{key, sfoString, append([]byte(value), 0), size}
}

func sfoNumber(key string, value uint32) sfoEntry {
	return sfoEntry{key, sfoInteger, binary.LittleEndian.AppendUint32(nil, value), 4}
}

// paramSFO returns the PARAM.SFO for a game. The entries must be sorted.
func paramSFO(id, title string) []byte {
	return buildSFO([]sfoEntry{
		sfoNumber("BOOTABLE", 1),
		sfoText("CATEGORY", "ME", 4),
		sfoText("DISC_ID", id, 16),
		sfoText("DISC_VERSION", "1.00", 8),
		sfoNumber("PARENTAL_LEVEL", parentalLevel),
		sfoText("PSP_SYSTEM_VER", "3.01", 8),
		sfoNumber("REGION", regionAll),
		sfoText("TITLE", title, titleSize),
	})
}

func buildSFO(entries []sfoEntry) []byte {
	var index, keys, values []byte

	le := binary.LittleEndian

	for _, e := range entries {
		index = le.AppendUint16(index, uint16(len(keys))) //nolint:gosec // all small
		index = le.AppendUint16(index, e.typ)
		index = le.AppendUint32(index, uint32(len(e.data))) //nolint:gosec
		index = le.AppendUint32(index, uint32(e.size))      //nolint:gosec
		index = le.AppendUint32(index, uint32(len(values))) //nolint:gosec

		keys = append(append(keys, e.key...), 0)
		values = append(append(values, e.data...), make([]byte, e.size-len(e.data))...)
	}

	keys = append(keys, make([]byte, -len(keys)&(sfoAlign-1))...)
	keyOffset := sfoHeaderSize + sfoEntrySize*len(entries)

	b := append([]byte(sfoMagic), le.AppendUint32(nil, sfoVersion)...)
	b = le.AppendUint32(b, uint32(keyOffset))           //nolint:gosec
	b = le.AppendUint32(b, uint32(keyOffset+len(keys))) //nolint:gosec
	b = le.AppendUint32(b, uint32(len(entries)))        //nolint:gosec

	return append(append(append(b, index...), keys...), values...)
}
