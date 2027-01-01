[![GitHub release](https://img.shields.io/github/v/release/bodgit/psp)](https://github.com/bodgit/psp/releases)
[![Build Status](https://img.shields.io/github/actions/workflow/status/bodgit/psp/build.yml?branch=main)](https://github.com/bodgit/psp/actions?query=workflow%3ABuild)
[![Coverage Status](https://coveralls.io/repos/github/bodgit/psp/badge.svg?branch=main)](https://coveralls.io/github/bodgit/psp?branch=main)
[![GoDoc](https://godoc.org/github.com/bodgit/psp?status.svg)](https://godoc.org/github.com/bodgit/psp)
![GitHub go.mod Go version](https://img.shields.io/github/go-mod/go-version/bodgit/psp)

# psp

Golang packages for the file formats used by the Sony PSP.

| Package | Description |
|---|---|
| [`pbp`](pbp) | Reads and writes the header of PBP files, the container for games and applications |
| [`iso`](iso) | Reads the ISO image in the `EBOOT.PBP` of a game from the PlayStation Store |
| [`cso`](cso) | Reads and writes CSO (CISO) compressed ISO images |
| [`ps1`](ps1) | Converts PS1 disc images (`.bin/.cue`), including games on several discs, to an `EBOOT.PBP` |
| [`vmp`](vmp) | Reads and writes VMP files, the memory cards of PS1 games |
| [`edat`](edat) | Decrypts EDAT files, and derives the keys used by PC Engine, Neo Geo and PS1 games |

To get these files out of a `.pkg` file, use
[github.com/bodgit/vitapkg](https://github.com/bodgit/vitapkg).

## Converting PS1 games

The `ps1` package needs the `EBOOT.PBP` of any single-disc PS1 Classic from the
PlayStation Store, as converted games use the same program to start the PS1
emulator and it can't be included here. Converted games aren't signed, so they
need custom firmware on a PSP, or Adrenaline on a Vita.

## Credits

These packages were written from what other projects have worked out about the
formats:

* [pkg2zip](https://github.com/mmozeiko/pkg2zip): `internal/amctrl`, `iso` and
  `edat` are ports of parts of it
* [PPSSPP](https://github.com/hrydgard/ppsspp) and libkirk: how the program
  that starts the PS1 emulator is encrypted
* [pop-fe](https://github.com/sahlberg/pop-fe) and
  [psxtract-2](https://github.com/has207/psxtract-2): the layout of converted PS1
  games
* [vita-mcr2vmp](https://github.com/dots-tb/vita-mcr2vmp): the signature of VMP
  files

## Licence

This module is licensed under the BSD 3-Clause License.

The `iso` package depends on
[github.com/bodgit/lzrc](https://github.com/bodgit/lzrc), which is licensed
under the Creative Commons Attribution-Share Alike 3.0 License. The other
packages don't use it, so it is only part of programs that import `iso`.
