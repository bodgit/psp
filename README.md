# psp

Golang packages for the file formats used by the Sony PSP.

| Package | Description |
|---|---|
| [`pbp`](pbp) | Reads the header of PBP files, the container for games and applications |
| [`iso`](iso) | Reads the ISO image in the `EBOOT.PBP` of a game from the PlayStation Store |
| [`cso`](cso) | Reads and writes CSO (CISO) compressed ISO images |
| [`edat`](edat) | Decrypts EDAT files, and derives the keys used by PC Engine, Neo Geo and PS1 games |

To get these files out of a `.pkg` file, use
[github.com/bodgit/vitapkg](https://github.com/bodgit/vitapkg).

## Licence

This module is licensed under the BSD 3-Clause License.

The `iso` package depends on
[github.com/bodgit/lzrc](https://github.com/bodgit/lzrc), which is licensed
under the Creative Commons Attribution-Share Alike 3.0 License. The other
packages don't use it, so it is only part of programs that import `iso`.
