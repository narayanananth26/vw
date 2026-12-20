package main

import (
	"os"
	"vw/core"
)

type backend int

const (
	noBackend backend = iota
	macFUSE
	fuseT
)

var backendLibs = []struct {
	path string
	kind backend
}{
	{"/usr/local/lib/libfuse.2.dylib", macFUSE},
	{"/usr/local/lib/libosxfuse.2.dylib", macFUSE},
	{"/usr/local/lib/libfuse-t.dylib", fuseT},
}

func sidecarOpts(b backend, scratch string) []core.Option {
	if b == macFUSE {
		return nil
	}

	return []core.Option{core.WithSidecars(sidecarDir(scratch))}
}

func detectBackend(exists func(string) bool) backend {
	for _, lib := range backendLibs {
		if exists(lib.path) {
			return lib.kind
		}
	}
	return noBackend
}

func fileExists(path string) bool {
	_, e := os.Stat(path)
	return e == nil
}

func defaultFuseOpts(b backend) []string {
	if b == macFUSE {
		return []string{"-o", "allow_root"}
	}

	return nil
}
