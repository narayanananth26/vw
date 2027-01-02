package main

/*
#include <dlfcn.h>
#include <stdlib.h>

struct fuse;

struct vwContext {
        struct fuse *fuse;
};

static struct fuse *vwFuse;
static int (*vwInvalidatePath)(struct fuse *, const char *);

// cgofuse has already loaded libfuse, so no path is needed
static int vwCapture(void) {
        struct vwContext *(*context)(void) = dlsym(RTLD_DEFAULT,
"fuse_get_context");
        vwInvalidatePath = dlsym(RTLD_DEFAULT, "fuse_invalidate_path");
        if (context == NULL || vwInvalidatePath == NULL) {
                return -1;
        }

        vwFuse = context()->fuse;
        return vwFuse == NULL ? -1 : 0;
}

static int vwInvalidate(const char *path) {
        return vwInvalidatePath(vwFuse, path);
}
*/
import "C"

import (
	"errors"
	"sync"
	"syscall"
	"unsafe"
)

// makes the kernel drop its cache for a view path
type invalidator struct {
	mut   sync.RWMutex
	ready bool
}

func (self *invalidator) capture() error {
	self.mut.Lock()
	defer self.mut.Unlock()

	if C.vwCapture() != 0 {
		return errors.New("libfuse gave no handle for this mount")
	}
	self.ready = true

	return nil
}

func (self *invalidator) release() {
	self.mut.Lock()
	defer self.mut.Unlock()

	self.ready = false
}

func (self *invalidator) invalidate(path string) error {
	self.mut.RLock()
	defer self.mut.RUnlock()

	if !self.ready {
		return nil
	}

	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))

	if rc := C.vwInvalidate(cpath); rc < 0 {
		return syscall.Errno(-rc)
	}

	return nil
}
