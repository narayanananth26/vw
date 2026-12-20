# vw

`vw` is a user-space filesystem that mounts a _view_: a folder containing only
the files and folders you pick from anywhere on disk, left in place. Edits go
to the originals.

## How it works

A view is a TOML file listing _members_, each a path on disk shown under a
name at the view's root. `vw` mounts the view and maps every call on a view
path to the real path behind it, so reads and writes go straight to the
original files. Members can be read-only or filtered with gitignore-style
include and exclude patterns.

### macOS

![Architecture on macFUSE and FUSE-T](docs/architecture.png)

Written in Go on [cgofuse](https://github.com/winfsp/cgofuse). Runs on
[macFUSE](https://macfuse.github.io/), falling back to
[FUSE-T](https://www.fuse-t.org/).
