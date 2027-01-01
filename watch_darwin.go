package main

/*
#cgo LDFLAGS: -framework CoreServices
#include <CoreServices/CoreServices.h>
#include <dispatch/dispatch.h>
#include <stdint.h>

extern void vwWatchEvent(uintptr_t handle);

typedef struct {
	FSEventStreamRef stream;
	dispatch_queue_t queue;
} vwWatch;

static void vwWatchCallback(ConstFSEventStreamRef stream, void *info, size_t count, void *paths, const FSEventStreamEventFlags flags[], const FSEventStreamEventId ids[]) {
	vwWatchEvent((uintptr_t)info);
}

static void vwWatchNoop(void *context) {}

static int vwWatchStart(vwWatch *w, const char *dir, double latency, uintptr_t handle) {
	CFStringRef path = CFStringCreateWithCString(NULL, dir, kCFStringEncodingUTF8);

	if (path == NULL) {
		return -1;
	}

	CFArrayRef paths = CFArrayCreate(NULL, (const void **)&path, 1, &kCFTypeArrayCallBacks);
	FSEventStreamContext context = {0, (void *)handle, NULL, NULL, NULL};
	w->stream = FSEventStreamCreate(NULL, vwWatchCallback, &context, paths, kFSEventStreamEventIdSinceNow, latency, kFSEventStreamCreateFlagFileEvents);
	CFRelease(paths);
	CFRelease(path);

	if(w->stream == NULL) {
		return -1;
	}

	w->queue = dispatch_queue_create("vw.watch", DISPATCH_QUEUE_SERIAL);
	FSEventStreamSetDispatchQueue(w->stream, w->queue);
	if (!FSEventStreamStart(w->stream)) {
		FSEventStreamInvalidate(w->stream);
		FSEventStreamRelease(w->stream);
		dispatch_release(w->queue);
		return -1;
	}

    return 0;
}

// returns once no callback is running or will run
static void vwWatchStop(vwWatch *w) {
	FSEventStreamStop(w->stream);
	FSEventStreamInvalidate(w->stream);
	dispatch_sync_f(w->queue, NULL, vwWatchNoop);
	FSEventStreamRelease(w->stream);
	dispatch_release(w->queue);
}
*/
import "C"
import (
	"fmt"
	"runtime/cgo"
	"time"
	"unsafe"
)

//export vwWatchEvent
func vwWatchEvent(handle C.uintptr_t) {
	cgo.Handle(handle).Value().(func())()
}

func watchDir(dir string, latency time.Duration, changed func()) (func(), error) {
	handle := cgo.NewHandle(changed)
	path := C.CString(dir)
	defer C.free(unsafe.Pointer(path))

	w := new(C.vwWatch)
	if C.vwWatchStart(w, path, C.double(latency.Seconds()), C.uintptr_t(handle)) != 0 {
		handle.Delete()
		return nil, fmt.Errorf("cannot watch %s", dir)
	}

	return func() {
		C.vwWatchStop(w)
		handle.Delete()
	}, nil
}
