// Package ps1 converts PS1 disc images to the EBOOT.PBP files the PSP and
// Vita run PS1 games from. The result isn't signed, so it needs custom
// firmware on a PSP, or Adrenaline on a Vita.
//
// The converted file needs a program to start the PSP's PS1 emulator, which
// isn't included as it belongs to Sony. It's copied from the EBOOT.PBP of any
// single-disc PS1 Classic from the PlayStation Store, see NewTemplate, and is
// left decrypted as Sony encrypts it with a different key for each game. It
// only starts a game of the right size, so that is changed too.
//
// A game can be on up to MaxDiscs discs, which all go in the same file and are
// changed from the emulator's menu. The template can still be a single-disc
// game.
//
// The parts of a sector that the emulator can work out again, such as its
// error correction, are left out, as Sony does. A block of sectors is kept
// whole if any of them doesn't have the usual values.
//
// CD audio is kept as it is, so takes about 10 MB a minute, and needs firmware
// that lets the emulator play it, as Adrenaline does. Options.AudioEncoder
// compresses it instead, but the package doesn't include an encoder. European
// games with LibCrypt protection are converted, but need the firmware to work
// around it.
package ps1

import "errors"

var (
	// ErrFormat is returned for files that aren't in the expected format.
	ErrFormat = errors.New("ps1: invalid format")
	// ErrUnsupported is returned for discs that can't be converted.
	ErrUnsupported = errors.New("ps1: unsupported disc")
	// ErrNoID is returned if the disc doesn't say what its ID is.
	ErrNoID = errors.New("ps1: no disc ID found")
	// ErrOption is returned for Options that can't be used.
	ErrOption = errors.New("ps1: invalid option")
)
