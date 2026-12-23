package main

import (
	"bytes"
	"os"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

type dataOwner struct {
	View  string `toml:"view"`
	Mount string `toml:"mount"`
}

func recordOwner(dir string, v *view) error {
	data, err := toml.Marshal(dataOwner{
		View:  v.Path,
		Mount: v.Mount,
	})
	if err != nil {
		return err
	}

	path := filepath.Join(dir, "owner.toml")
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	return os.WriteFile(path, data, 0o644)
}

func lockView(v *view) (string, *os.File, error) {
	dir, err := viewDataDir(v)
	if err != nil {
		return "", nil, err
	}

	lock, err := lockExclusive(filepath.Join(dir, "start.lock"))
	if err != nil {
		return "", nil, err
	}

	if err := recordOwner(dir, v); err != nil {
		lock.Close()
		return "", nil, err
	}

	return dir, lock, nil
}
