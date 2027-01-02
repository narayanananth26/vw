package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"vw/core"
)

type viewMemberFile struct {
	Path    string   `toml:"path"`
	As      string   `toml:"as,omitempty"`
	Ro      bool     `toml:"ro,omitempty"`
	Include []string `toml:"include,omitempty"`
	Exclude []string `toml:"exclude,omitempty"`
}

type viewFile struct {
	Mount   string           `toml:"mount,omitempty"`
	Include []string         `toml:"include,omitempty"`
	Exclude []string         `toml:"exclude,omitempty"`
	Member  []viewMemberFile `toml:"member,omitempty"`
}

// view is a view file with every path made absolute.
type view struct {
	Name      string
	Path      string
	Mount     string
	Include   []string
	Exclude   []string
	Members   []core.Member
	FileMount string
}

// expandHome replaces a leading ~ with the home directory.
func expandHome(path string) (string, error) {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path, nil
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return "", e
	}
	return filepath.Join(home, path[1:]), nil
}

// resolveAgainst makes path absolute, taking a relative one as relative to dir.
func resolveAgainst(dir, path string) (string, error) {
	path, e := expandHome(path)
	if e != nil {
		return "", e
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	return filepath.Clean(path), nil
}

func decodeViewFile(path string, data []byte) (viewFile, error) {
	var v viewFile
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	e := dec.Decode(&v)
	if e == nil {
		return v, nil
	}
	if strict, ok := errors.AsType[*toml.StrictMissingError](e); ok {
		return v, fmt.Errorf("%s: %s", path, strict.String())
	}
	if decode, ok := errors.AsType[*toml.DecodeError](e); ok {
		return v, fmt.Errorf("%s: %s", path, decode.String())
	}
	return v, fmt.Errorf("%s: %w", path, e)
}

// decodes a TOML view file without resolving its paths
func readViewFile(path string) (viewFile, error) {
	data, e := os.ReadFile(path)
	if e != nil {
		return viewFile{}, noView(e)
	}
	return decodeViewFile(path, data)
}

// reads a TOML view file. Relative paths resolve against the file's directory
func loadViewFile(path string) (*view, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}

	f, err := readViewFile(abs)
	if err != nil {
		return nil, err
	}

	dir := filepath.Dir(abs)
	name := strings.TrimSuffix(filepath.Base(abs), filepath.Ext(abs))
	v := &view{Name: name, Path: abs, Include: f.Include, Exclude: f.Exclude}

	mount := f.Mount
	if mount == "" {
		mount = filepath.Join("~", "views", name)
	}

	if v.Mount, err = resolveAgainst(dir, mount); err != nil {
		return nil, err
	}
	v.FileMount = v.Mount

	for i, m := range f.Member {
		if m.Path == "" {
			return nil, fmt.Errorf("%s: member %d has no path", path, i+1)
		}

		real, err := resolveAgainst(dir, m.Path)
		if err != nil {
			return nil, err
		}

		memberName := m.As
		if memberName == "" {
			memberName = filepath.Base(real)
		}

		v.Members = append(v.Members, core.Member{
			Name:     memberName,
			Path:     real,
			ReadOnly: m.Ro,
			Include:  m.Include,
			Exclude:  m.Exclude,
		})
	}

	// mounted view keeps its mount point
	data, err := viewDataDir(v)
	if err != nil {
		return nil, err
	}

	if live := liveMount(data); live != "" {
		v.Mount = live
	}

	return v, nil
}

// saveViewFile overwrites path with f. Comments and formatting in the old file are lost.
func saveViewFile(path string, f viewFile) error {
	data, err := toml.Marshal(f)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// viewsDir is where central views live, ~/.config/vw/views unless XDG_CONFIG_HOME says otherwise.
func viewsDir() (string, error) {
	if config := os.Getenv("XDG_CONFIG_HOME"); config != "" {
		return filepath.Join(config, "vw", "views"), nil
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return "", e
	}
	return filepath.Join(home, ".config", "vw", "views"), nil
}

func isViewFilePath(arg string) bool {
	return strings.ContainsRune(arg, filepath.Separator) || strings.HasSuffix(arg, ".view") || strings.HasSuffix(arg, ".toml")
}

// resolveView turns a view argument into a view file path. An argument with a path separator or
// a .view or .toml suffix is a file, and anything else is the name of a central view.
func resolveView(arg string) (string, error) {
	if isViewFilePath(arg) {
		return arg, nil
	}
	dir, e := viewsDir()
	if e != nil {
		return "", e
	}
	return filepath.Join(dir, arg+".toml"), nil
}
