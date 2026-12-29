package main

/*
#include <libproc.h>
#include <stdlib.h>
#include <sys/param.h>
*/
import "C"

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

var holdersOf = mountHolders

// lists the processes using the mount, empty when nothing is mounted on the path
func mountHolders(mount string) ([]sessionInfo, error) {
	mounted, err := isMounted(mount)
	if err != nil || !mounted {
		return []sessionInfo{}, err
	}

	path := C.CString(mount)
	defer C.free(unsafe.Pointer(path))

	size := 1024
	for {
		pids := make([]C.int, size)
		used := C.proc_listpidspath(C.PROC_ALL_PIDS, 0, path, C.PROC_LISTPIDSPATH_PATH_IS_VOLUME, unsafe.Pointer(&pids[0]), C.int(size*C.sizeof_int))

		if used < 0 {
			return nil, fmt.Errorf("listing the processes using %s failed", mount)
		}

		count := int(used) / C.sizeof_int
		if count == size {
			size *= 2
			continue
		}

		list := []sessionInfo{}
		for _, pid := range pids[:count] {
			if pid > 0 {
				list = append(list, sessionInfo{
					int(pid),
					processCommand(int(pid)),
				})
			}
		}
		sort.Slice(list, func(i, j int) bool {
			return list[i].PID < list[j].PID
		})

		return list, nil
	}
}

func processCommand(pid int) []string {
	if raw, err := unix.SysctlRaw("kern.procargs2", pid); err == nil {
		if argv := parseProcArgs(raw); len(argv) > 0 {
			return argv
		}
	}

	var name [2 * C.MAXCOMLEN]C.char
	if n := C.proc_name(C.int(pid), unsafe.Pointer(&name[0]), C.uint32_t(len(name))); n > 0 {
		return []string{C.GoStringN(&name[0], n)}
	}

	return []string{}
}

// kern.procargs2 holds the arg count, exec path, padding, then args
func parseProcArgs(raw []byte) []string {
	if len(raw) < 4 {
		return nil
	}

	argc := int(binary.LittleEndian.Uint32(raw))
	rest := raw[4:]

	end := bytes.IndexByte(rest, 0)
	if end < 0 {
		return nil
	}
	rest = bytes.TrimLeft(rest[end:], "\x00")

	argv := []string{}
	for len(argv) < argc {
		end := bytes.IndexByte(rest, 0)
		if end < 0 {
			break
		}

		argv = append(argv, string(rest[:end]))
		rest = rest[end+1:]
	}

	return argv
}

// for errors
func describeHolders(list []sessionInfo) string {
	names := make([]string, len(list))
	for i, p := range list {
		names[i] = fmt.Sprintf("%d (%s)", p.PID, strings.Join(p.Command, " "))
	}

	return strings.Join(names, ", ")
}
