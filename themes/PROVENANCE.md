# Theme provenance

The theme files in this directory are the `ghostty/` output of the
iTerm2-Color-Schemes collection:

- Upstream: <https://github.com/mbadolato/iTerm2-Color-Schemes>
- Directory: `ghostty/`
- Pinned commit: `86a776d947b6f0c95d35005cb67f3cea435362fc`
  (2026-10-18)
- License: MIT for the collection (`themes/LICENSE`); the copyright/license
  for each individual theme belongs to that theme's author.
- Snapshot: 819 theme files. Eight upstream file names contain an apostrophe,
  which Go rejects in embedded file names; those files are stored without it and
  `themes/embed.go` restores the upstream spelling in `DisplayNames`.

To update the collection, copy the upstream `ghostty/` directory over this one,
preserving the apostrophe workaround and this attribution, then run
`go test ./internal/themes` and `./bin/term -list-themes`.

`embed.go` and this file are local additions and are not part of the upstream
collection.
