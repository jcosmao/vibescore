# Vendored: GuitarPro-to-Midi

Source: https://github.com/rageagainsthepc/GuitarPro-to-Midi
Commit: 58a6f77df9acfdd029dda3ec987c63eeee57f8fd
License: MIT (see LICENSE)

Only `src/` (the console app) is vendored. Built from source by the Docker base
image (.NET 9 AOT) into the `gp2midi` binary — the build does not fetch this tool
from GitHub. NuGet packages (NLog, Microsoft.Extensions.CommandLineUtils) are
still restored from nuget.org at build time.

To update: re-copy `src/`, `LICENSE`, `README.md` from the upstream repo and
bump the commit above.

**Local patch:** Native/Format.cs default case in the triplet-feel switch was
changed from `throw` to `break` — a triplet-feel bar can hold notes that do not
match the feel duration; those get no swing instead of crashing.
