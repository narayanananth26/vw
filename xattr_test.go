package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/winfsp/cgofuse/fuse"
	"golang.org/x/sys/unix"
)

func newXattrFS(t *testing.T) (fs *viewFS, file string) {
	t.Helper()
	fs, real, _ := newSidecarFS(t)
	file = filepath.Join(real, "f")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return fs, file
}

func listXattrs(fs *viewFS, path string) (int, []string) {
	var names []string
	errc := fs.Listxattr(path, func(name string) bool {
		names = append(names, name)
		return true
	})
	return errc, names
}

func TestXattrsPassThroughToTheOriginal(t *testing.T) {
	fs, file := newXattrFS(t)
	if errc := fs.Setxattr("/gw/f", "user.tag", []byte("red"), 0); errc != 0 {
		t.Fatalf("Setxattr = %d", errc)
	}
	buf := make([]byte, 16)
	if n, err := unix.Lgetxattr(file, "user.tag", buf); err != nil || string(buf[:n]) != "red" {
		t.Fatalf("original has %q, %v; want red", buf[:n], err)
	}
	if errc, value := fs.Getxattr("/gw/f", "user.tag"); errc != 0 || string(value) != "red" {
		t.Errorf("Getxattr = %d, %q; want 0, red", errc, value)
	}
	if errc, names := listXattrs(fs, "/gw/f"); errc != 0 || !slices.Contains(names, "user.tag") {
		t.Errorf("Listxattr = %d, %v; want user.tag listed", errc, names)
	}
	if errc := fs.Removexattr("/gw/f", "user.tag"); errc != 0 {
		t.Fatalf("Removexattr = %d", errc)
	}
	if _, err := unix.Lgetxattr(file, "user.tag", buf); err != unix.ENOATTR {
		t.Errorf("original still has user.tag: %v", err)
	}
}

func TestGetxattrMissingIsENOATTR(t *testing.T) {
	fs, _ := newXattrFS(t)
	if errc, _ := fs.Getxattr("/gw/f", "user.none"); errc != -int(unix.ENOATTR) {
		t.Errorf("Getxattr = %d, want -ENOATTR", errc)
	}
}

func TestGetxattrEmptyValue(t *testing.T) {
	fs, _ := newXattrFS(t)
	if errc := fs.Setxattr("/gw/f", "user.empty", nil, 0); errc != 0 {
		t.Fatalf("Setxattr = %d", errc)
	}
	if errc, value := fs.Getxattr("/gw/f", "user.empty"); errc != 0 || len(value) != 0 {
		t.Errorf("Getxattr = %d, %q; want 0, empty", errc, value)
	}
}

func TestSetxattrKeepsCreateAndReplaceFlags(t *testing.T) {
	fs, _ := newXattrFS(t)
	if errc := fs.Setxattr("/gw/f", "user.tag", []byte("a"), unix.XATTR_REPLACE); errc != -int(unix.ENOATTR) {
		t.Errorf("replace missing = %d, want -ENOATTR", errc)
	}
	fs.Setxattr("/gw/f", "user.tag", []byte("a"), 0)
	if errc := fs.Setxattr("/gw/f", "user.tag", []byte("b"), unix.XATTR_CREATE); errc != -int(unix.EEXIST) {
		t.Errorf("create existing = %d, want -EEXIST", errc)
	}
}

func TestXattrWritesRefusedOnReadOnlyMember(t *testing.T) {
	fs, _ := newXattrFS(t)
	if errc := fs.Setxattr("/ro/f", "user.tag", []byte("x"), 0); errc != -int(unix.EROFS) {
		t.Errorf("Setxattr = %d, want -EROFS", errc)
	}
	if errc := fs.Removexattr("/ro/f", "user.tag"); errc != -int(unix.EROFS) {
		t.Errorf("Removexattr = %d, want -EROFS", errc)
	}
}

func TestXattrsAtViewRoot(t *testing.T) {
	fs, _ := newXattrFS(t)
	if errc, _ := fs.Getxattr("/", "user.tag"); errc != -fuse.ENOATTR {
		t.Errorf("Getxattr = %d, want -ENOATTR", errc)
	}
	if errc, names := listXattrs(fs, "/"); errc != 0 || len(names) != 0 {
		t.Errorf("Listxattr = %d, %v; want 0, none", errc, names)
	}
}

func TestListxattrStopsWhenFillIsFull(t *testing.T) {
	fs, _ := newXattrFS(t)
	fs.Setxattr("/gw/f", "user.a", []byte("1"), 0)
	fs.Setxattr("/gw/f", "user.b", []byte("2"), 0)
	if errc := fs.Listxattr("/gw/f", func(string) bool { return false }); errc != -fuse.ERANGE {
		t.Errorf("Listxattr = %d, want -ERANGE", errc)
	}
}
