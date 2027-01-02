package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"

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

func holdMount(dir, mountpoint string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	file, err := os.OpenFile(filepath.Join(dir, "mount.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}

	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return nil, errors.New("another vw mount is serving this view")
	}

	if err := file.Truncate(0); err != nil {
		file.Close()
		return nil, err
	}
	if _, err := file.WriteString(mountpoint); err != nil {
		file.Close()
		return nil, err
	}

	return file, nil
}

func liveMount(dir string) string {
	file, err := os.Open(filepath.Join(dir, "mount.lock"))
	if err != nil {
		return ""
	}
	defer file.Close()

	if syscall.Flock(int(file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) == nil {
		return ""
	}

	data, _ := io.ReadAll(file)
	return string(data)
}
