package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
	"vw/core"

	"github.com/pelletier/go-toml/v2"
)

type reloadResult struct {
	Error   string   `toml:"error,omitempty"`
	Skipped []string `toml:"skipped,omitempty"`
}

func recordReload(dir string, skipped []error, err error) error {
	var result reloadResult

	if err != nil {
		result.Error = err.Error()
	}

	for _, err := range skipped {
		result.Skipped = append(result.Skipped, err.Error())
	}

	data, err := toml.Marshal(result)
	if err != nil {
		return err
	}

	return os.WriteFile(filepath.Join(dir, "reload.toml"), data, 0o644)
}

func rebuildView(spec mountSpec, b backend) (*core.View, []error, error) {
	v, err := loadViewFile(spec.viewPath)
	if err != nil {
		return nil, nil, err
	}

	spec.members, spec.include, spec.exclude = v.Members, v.Include, v.Exclude

	return buildView(spec, b)
}

func reloadView(fs *viewFS, spec mountSpec, b backend) error {
	view, skipped, err := rebuildView(spec, b)
	if err == nil {
		fs.view.Store(view)
	}

	if e := recordReload(spec.dataDir, skipped, err); err == nil {
		err = e
	}

	return err
}

type reloader struct {
	fs      *viewFS
	spec    mountSpec
	backend backend

	mut  sync.Mutex
	seen bool
	last []byte
	stop func()
}

func (self *reloader) check() {
	self.mut.Lock()
	defer self.mut.Unlock()

	data, _ := os.ReadFile(self.spec.viewPath)
	if self.seen && bytes.Equal(data, self.last) {
		return
	}
	self.seen, self.last = true, data

	if err := reloadView(self.fs, self.spec, self.backend); err != nil {
		fmt.Fprintf(os.Stderr, "vw: warning: view not reloaded: %v\n", err)
	}
}

func (self *reloader) start() error {
	path := self.spec.viewPath
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}

	stop, err := watchDir(filepath.Dir(path), 100*time.Millisecond, self.check)
	if err != nil {
		return err
	}
	self.stop = stop
	self.check()

	return nil
}
