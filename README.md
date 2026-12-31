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

## Licence

This module is licensed under the BSD 3-Clause License.

The `iso` package depends on
[github.com/bodgit/lzrc](https://github.com/bodgit/lzrc), which is licensed
under the Creative Commons Attribution-Share Alike 3.0 License. The other
packages don't use it, so it is only part of programs that import `iso`.
