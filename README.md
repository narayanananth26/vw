# vw

`vw` is a user-space filesystem that mounts a _view_: a folder containing only
the files and folders you pick from anywhere on disk, left in place. Edits go
to the originals.

## Usage

Create a view from two folders, the second one read-only under another name,
then work inside it:

```sh
vw create work ~/code/api ~/notes --as notes --ro
vw shell work            # open $SHELL in the view, mounting it if needed
vw run work -- ls        # or run one command in it
```

`vw` with no arguments lists every command, and `vw help <command>` or
`vw <command> --help` shows a command's arguments and options.

| Command   | What it does                                          |
| --------- | ----------------------------------------------------- |
| `create`  | Create a view                                         |
| `edit`    | Open a view file in `$EDITOR`                         |
| `rename`  | Rename a view within its folder, moving its data      |
| `delete`  | Delete a view and its data                            |
| `list`    | List views, or one view's members                     |
| `path`    | Print a view's mount point                            |
| `add`     | Add a member to a view                                |
| `set`     | Replace a view's members, keeping its other settings  |
| `rm`      | Remove a member from a view                           |
| `mount`   | Mount a view, or members given as flags               |
| `unmount` | Unmount a view unless a run or shell is using it      |
| `run`     | Run a command inside a view, mounting it if needed    |
| `shell`   | Open `$SHELL` inside a view, mounting it if needed    |
| `status`  | Show whether views are mounted and what is using them |
| `prune`   | Remove the data of views whose file is gone           |
| `version` | Print the version and the FUSE backend in use         |

A view argument is a name, kept as `~/.config/vw/views/<name>.toml` (under
`$XDG_CONFIG_HOME` when that is set), or the path of a view file: an argument
with a slash, or ending in `.view` or `.toml`.

`list`, `status`, `delete`, `prune` and `version` take `-j`/`--json`.

Exit status: `2` usage error, `3` no such view, `4` view in use, `5` mount
failed, `1` anything else. `run` and `shell` exit with the command's own
status.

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
