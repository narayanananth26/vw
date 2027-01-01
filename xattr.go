package main

import (
	"bytes"
	"errors"
	"syscall"
	"vw/core"

	"github.com/winfsp/cgofuse/fuse"
	"golang.org/x/sys/unix"
)

func (self *viewFS) Getxattr(path string, name string) (errc int, value []byte) {
	defer trace(path, name)(&errc, &value)

	v := self.view.Load()
	if v.Resolve(path).Kind == core.Root {
		return -fuse.ENOATTR, nil
	}

	real, errc := self.real(v, path)
	if errc != 0 {
		return errc, nil
	}

	for {
		size, e := unix.Lgetxattr(real, name, nil)
		if e != nil {
			return errno(e), nil
		}
		buf := make([]byte, size)
		n, e := unix.Lgetxattr(real, name, buf)
		if errors.Is(e, syscall.ERANGE) {
			continue
		}
		if e != nil {
			return errno(e), nil
		}

		return 0, buf[:n]
	}
}

func (self *viewFS) Setxattr(path string, name string, value []byte, flags int) (errc int) {
	defer trace(path, name, value, flags)(&errc)

	v := self.view.Load()
	real, errc := self.realWrite(v, path)
	if errc != 0 {
		return
	}

	return errno(unix.Lsetxattr(real, name, value, flags&(unix.XATTR_CREATE|unix.XATTR_REPLACE)))
}

func (self *viewFS) Removexattr(path string, name string) (errc int) {
	defer trace(path, name)(&errc)

	v := self.view.Load()
	real, errc := self.realWrite(v, path)
	if errc != 0 {
		return
	}

	return errno(unix.Lremovexattr(real, name))
}

func (self *viewFS) Listxattr(path string, fill func(name string) bool) (errc int) {
	defer trace(path, fill)(&errc)

	v := self.view.Load()
	if v.Resolve(path).Kind == core.Root {
		return 0
	}

	real, errc := self.real(v, path)
	if errc != 0 {
		return
	}

	for {
		size, e := unix.Llistxattr(real, nil)
		if e != nil {
			return errno(e)
		}

		buf := make([]byte, size)
		n, e := unix.Llistxattr(real, buf)
		if errors.Is(e, syscall.ERANGE) {
			continue
		}
		if e != nil {
			return errno(e)
		}

		for _, name := range bytes.Split(buf[:n], []byte{0}) {
			if len(name) > 0 && !fill(string(name)) {
				return -fuse.ERANGE
			}
		}

		return 0
	}
}
