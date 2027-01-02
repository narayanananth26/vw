package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"

	"github.com/winfsp/cgofuse/examples/shared"
	"github.com/winfsp/cgofuse/fuse"

	"vw/core"
)

func trace(vals ...any) func(vals ...any) {
	if shared.TracePattern == "" {
		return func(...any) {}
	}
	uid, gid, _ := fuse.Getcontext()
	return shared.Trace(1, fmt.Sprintf("[uid=%v,gid=%v]", uid, gid), vals...)
}

func errno(err error) int {
	if err == nil {
		return 0
	}
	if en, ok := errors.AsType[syscall.Errno](err); ok {
		return -int(en)
	}
	return -fuse.EIO
}

var (
	_host *fuse.FileSystemHost
)

type viewFS struct {
	fuse.FileSystemBase
	view     atomic.Pointer[core.View]
	scratch  string
	mounted  fuse.Timespec
	ready    *os.File
	reloader *reloader
	held     *os.File
	backend  backend
	inval    invalidator
}

// runs once the filesystem is up. It tells whoever started this process by writing one byte
// to the ready descriptor, so a parent that sees the pipe close without a byte knows the mount failed
func (self *viewFS) Init() {
	if self.backend == macFUSE {
		if err := self.inval.capture(); err != nil {
			fmt.Fprintf(os.Stderr, "vw: warning: outside edits will not refresh the view: %v\n", err)
		}
	}

	if self.reloader != nil {
		if err := self.reloader.start(); err != nil {
			fmt.Fprintf(os.Stderr, "vw: warning: the view will not reload: %v\n", err)
		}
	}

	if self.ready == nil {
		return
	}

	self.ready.Write([]byte{1})
	self.ready.Close()
}

func (self *viewFS) Destroy() {
	self.inval.release()
}

func (self *viewFS) real(v *core.View, path string) (string, int) {
	r := v.Resolve(path)
	if r.Real == "" {
		return "", -fuse.ENOENT
	}

	return r.Real, 0
}

func (self *viewFS) realWrite(v *core.View, path string) (string, int) {
	real, err := v.ResolveWrite(path)
	if err == nil && v.IsSidecar(path) {
		err = os.MkdirAll(filepath.Dir(real), 0o755)
	}

	return real, errno(err)
}

func (self *viewFS) realRemove(v *core.View, path string) (string, int) {
	real, err := v.ResolveRemove(path)

	return real, errno(err)
}

func (self *viewFS) realPair(v *core.View, oldpath, newpath string) (string, string, bool, int) {
	oldreal, newreal, replace, err := v.ResolvePair(oldpath, newpath)
	if err == nil && v.IsSidecar(newpath) {
		err = os.MkdirAll(filepath.Dir(newreal), 0o755)
	}

	return oldreal, newreal, replace, errno(err)
}

// describes the view root, which has no real directory behind it
func (self *viewFS) rootStat(v *core.View, stat *fuse.Stat_t) {
	*stat = fuse.Stat_t{}
	stat.Mode = fuse.S_IFDIR | 0755
	stat.Nlink = uint32(2 + len(v.Names()))
	stat.Uid, stat.Gid = uint32(os.Getuid()), uint32(os.Getgid())
	stat.Atim, stat.Mtim, stat.Ctim, stat.Birthtim = self.mounted, self.mounted, self.mounted, self.mounted
}

func (self *viewFS) Statfs(path string, stat *fuse.Statfs_t) (errc int) {
	defer trace(path)(&errc, stat)

	v := self.view.Load()
	r := v.Resolve(path)
	if r.Kind == core.Root {
		r = v.Resolve("/" + v.Names()[0])
	}
	if r.Real == "" {
		return -fuse.ENOENT
	}

	stgo := syscall.Statfs_t{}
	errc = errno(syscall_Statfs(r.Real, &stgo))
	copyFusestatfsFromGostatfs(stat, &stgo)

	return
}

func (self *viewFS) Mknod(path string, mode uint32, dev uint64) (errc int) {
	defer trace(path, mode, dev)(&errc)
	defer setuidgid()()

	v := self.view.Load()
	path, errc = self.realWrite(v, path)
	if errc != 0 {
		return
	}

	return errno(syscall.Mknod(path, mode, int(dev)))
}

func (self *viewFS) Mkdir(path string, mode uint32) (errc int) {
	defer trace(path, mode)(&errc)
	defer setuidgid()()

	v := self.view.Load()
	path, errc = self.realWrite(v, path)
	if errc != 0 {
		return
	}
	return errno(syscall.Mkdir(path, mode))
}

func (self *viewFS) Unlink(path string) (errc int) {
	defer trace(path)(&errc)

	v := self.view.Load()
	path, errc = self.realRemove(v, path)
	if errc != 0 {
		return
	}

	return errno(syscall.Unlink(path))
}

func (self *viewFS) Rmdir(path string) (errc int) {
	defer trace(path)(&errc)

	v := self.view.Load()
	real, errc := self.realRemove(v, path)
	if errc != 0 {
		return
	}

	errc = errno(syscall.Rmdir(real))
	if errc == 0 {
		self.dropSidecarTree(v, path)
	}

	return
}

func (self *viewFS) Link(oldpath string, newpath string) (errc int) {
	defer trace(oldpath, newpath)(&errc)
	defer setuidgid()()

	v := self.view.Load()
	oldpath, newpath, replace, errc := self.realPair(v, oldpath, newpath)
	if errc != 0 {
		return
	}

	if replace {
		return -fuse.EEXIST
	}

	return errno(syscall.Link(oldpath, newpath))
}

func (self *viewFS) Symlink(target string, newpath string) (errc int) {
	defer trace(target, newpath)(&errc)
	defer setuidgid()()

	v := self.view.Load()
	newpath, errc = self.realWrite(v, newpath)
	if errc != 0 {
		return
	}

	return errno(syscall.Symlink(target, newpath))
}

func (self *viewFS) Readlink(path string) (errc int, target string) {
	defer trace(path)(&errc, &target)

	v := self.view.Load()
	path, errc = self.real(v, path)
	if errc != 0 {
		return
	}

	buff := [1024]byte{}
	n, e := syscall.Readlink(path, buff[:])
	if e != nil {
		return errno(e), ""
	}

	return 0, string(buff[:n])
}

func (self *viewFS) Rename(oldpath string, newpath string) (errc int) {
	defer trace(oldpath, newpath)(&errc)
	defer setuidgid()()

	v := self.view.Load()
	oldreal, newreal, replace, errc := self.realPair(v, oldpath, newpath)
	if errc != 0 {
		return
	}

	if replace {
		return errno(replaceFile(oldreal, newreal))
	}

	errc = errno(syscall.Rename(oldreal, newreal))
	if errc == 0 {
		self.moveSidecarTree(v, oldpath, newpath)
	}
	return
}

// writes in place. dst keeps inode and mode. not atomic: failed copy leaves dst short
func replaceFile(src, dst string) error {
	fi, err := os.Lstat(src)
	if err != nil {
		return err
	}

	if fi.IsDir() {
		return syscall.ENOTDIR
	}

	if !fi.Mode().IsRegular() {
		return syscall.EINVAL
	}

	if dfi, err := os.Stat(dst); err == nil && os.SameFile(fi, dfi) {
		return nil
	}

	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, fi.Mode().Perm())
	if err != nil {
		return err
	}

	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		return err
	}

	if err = out.Close(); err != nil {
		return err
	}

	return os.Remove(src)
}

func (self *viewFS) moveSidecarTree(v *core.View, oldpath, newpath string) {
	oldTree, ok := v.SidecarTree(oldpath)
	if !ok {
		return
	}

	newTree, ok := v.SidecarTree(newpath)
	if !ok {
		return
	}

	if fi, e := os.Stat(oldTree); e != nil || !fi.IsDir() {
		return
	}

	if os.MkdirAll(filepath.Dir(newTree), 0o755) == nil {
		os.Rename(oldTree, newTree)
	}
}

func (self *viewFS) dropSidecarTree(v *core.View, path string) {
	if tree, ok := v.SidecarTree(path); ok {
		os.RemoveAll(tree)
	}
}

func (self *viewFS) Chmod(path string, mode uint32) (errc int) {
	defer trace(path, mode)(&errc)

	v := self.view.Load()
	path, errc = self.realWrite(v, path)
	if errc != 0 {
		return
	}
	return errno(syscall.Chmod(path, mode))
}

func (self *viewFS) Chown(path string, uid uint32, gid uint32) (errc int) {
	defer trace(path, uid, gid)(&errc)

	v := self.view.Load()
	path, errc = self.realWrite(v, path)
	if errc != 0 {
		return
	}

	return errno(syscall.Lchown(path, int(uid), int(gid)))
}

// tmsp1 is {atime, mtime}. follows symlinks
func (self *viewFS) Utimens(path string, tmsp1 []fuse.Timespec) (errc int) {
	defer trace(path, tmsp1)(&errc)

	v := self.view.Load()
	path, errc = self.realWrite(v, path)
	if errc != 0 {
		return
	}

	tmsp := [2]syscall.Timespec{}
	tmsp[0].Sec, tmsp[0].Nsec = tmsp1[0].Sec, tmsp1[0].Nsec
	tmsp[1].Sec, tmsp[1].Nsec = tmsp1[1].Sec, tmsp1[1].Nsec

	return errno(syscall.UtimesNano(path, tmsp[:]))
}

func (self *viewFS) Create(path string, flags int, mode uint32) (errc int, fh uint64) {
	defer trace(path, flags, mode)(&errc, &fh)
	defer setuidgid()()

	v := self.view.Load()
	path, errc = self.realWrite(v, path)

	return self.open(path, errc, flags, mode)
}

func (self *viewFS) Open(path string, flags int) (errc int, fh uint64) {
	defer trace(path, flags)(&errc, &fh)

	v := self.view.Load()
	if flags&syscall.O_ACCMODE != syscall.O_RDONLY || flags&syscall.O_TRUNC != 0 {
		path, errc = self.realWrite(v, path)
	} else {
		path, errc = self.real(v, path)
	}

	return self.open(path, errc, flags, 0)
}

func (self *viewFS) open(path string, errc int, flags int, mode uint32) (int, uint64) {
	if errc != 0 {
		return errc, ^uint64(0)
	}
	f, e := syscall.Open(path, flags, mode)
	if e != nil {
		return errno(e), ^uint64(0)
	}
	return 0, uint64(f)
}

func (self *viewFS) Getattr(path string, stat *fuse.Stat_t, fh uint64) (errc int) {
	defer trace(path, fh)(&errc, stat)

	v := self.view.Load()
	stgo := syscall.Stat_t{}
	if fh == ^uint64(0) {
		if v.Resolve(path).Kind == core.Root {
			self.rootStat(v, stat)
			return 0
		}

		path, errc = self.real(v, path)
		if errc != 0 {
			return
		}

		errc = errno(syscall.Lstat(path, &stgo))
	} else {
		errc = errno(syscall.Fstat(int(fh), &stgo))
	}

	copyFusestatFromGostat(stat, &stgo)

	return
}

func (self *viewFS) Truncate(path string, size int64, fh uint64) (errc int) {
	defer trace(path, size, fh)(&errc)

	v := self.view.Load()
	if fh == ^uint64(0) {
		path, errc = self.realWrite(v, path)
		if errc != 0 {
			return
		}

		errc = errno(syscall.Truncate(path, size))
	} else {
		errc = errno(syscall.Ftruncate(int(fh), size))
	}

	return
}

func (self *viewFS) Read(path string, buff []byte, ofst int64, fh uint64) (n int) {
	defer trace(path, buff, ofst, fh)(&n)
	n, e := syscall.Pread(int(fh), buff, ofst)
	if e != nil {
		return errno(e)
	}
	return n
}

func (self *viewFS) Write(path string, buff []byte, ofst int64, fh uint64) (n int) {
	defer trace(path, buff, ofst, fh)(&n)
	n, e := syscall.Pwrite(int(fh), buff, ofst)
	if e != nil {
		return errno(e)
	}
	return n
}

func (self *viewFS) Release(path string, fh uint64) (errc int) {
	defer trace(path, fh)(&errc)
	return errno(syscall.Close(int(fh)))
}

func (self *viewFS) Fsync(path string, datasync bool, fh uint64) (errc int) {
	defer trace(path, datasync, fh)(&errc)
	return errno(syscall.Fsync(int(fh)))
}

// hands out no file descriptor for the view root. Releasedir must not close one.
func (self *viewFS) Opendir(path string) (errc int, fh uint64) {
	defer trace(path)(&errc, &fh)

	v := self.view.Load()
	if v.Resolve(path).Kind == core.Root {
		return 0, ^uint64(0)
	}

	path, errc = self.real(v, path)
	if errc != 0 {
		return errc, ^uint64(0)
	}

	var st syscall.Stat_t
	if e := syscall.Stat(path, &st); e != nil {
		return errno(e), ^uint64(0)
	}

	if st.Mode&syscall.S_IFMT != syscall.S_IFDIR {
		return -fuse.ENOTDIR, ^uint64(0)
	}

	return 0, ^uint64(0)
}

func (self *viewFS) Readdir(
	path string,
	fill func(name string, stat *fuse.Stat_t, ofst int64) bool,
	ofst int64,
	fh uint64,
) (errc int) {
	defer trace(path, fill, ofst, fh)(&errc)
	v := self.view.Load()
	var nams []string

	switch r := v.Resolve(path); r.Kind {
	case core.Root:
		entries, e := listDir(self.scratch)
		if e != nil {
			return errno(e)
		}
		scratchNames := make([]string, len(entries))
		for i, entry := range entries {
			scratchNames[i] = entry.Name()
		}
		for _, name := range v.RootEntries(scratchNames) {
			if v.Visible("/"+name, true) {
				nams = append(nams, name)
			}
		}
	case core.InMember:
		listed := v.Visible(path, true)
		entries, e := listDir(r.Real)
		if e != nil {
			return errno(e)
		}

		for _, entry := range entries {
			child := filepath.Join(path, entry.Name())
			// Resolve sends ._ names to the sidecar directory, so a real one can't be opened.
			if v.IsSidecar(child) {
				continue
			}

			if !listed || v.Visible(child, entry.IsDir()) {
				nams = append(nams, entry.Name())
			}
		}
	default:
		return -fuse.ENOENT
	}

	nams = append([]string{".", ".."}, nams...)
	for _, name := range nams {
		if !fill(name, nil, 0) {
			break
		}
	}

	return 0
}

func listDir(path string) ([]os.DirEntry, error) {
	file, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer file.Close()
	return file.ReadDir(0)
}

func (self *viewFS) Releasedir(path string, fh uint64) (errc int) {
	defer trace(path, fh)(&errc)
	return 0
}

func fatal(err error) {
	printError("%v", err)
	os.Exit(exitCode(err))
}

func commandTable() map[string]func([]string) {
	return map[string]func([]string){"mount": mountCmd, "list": listCmd, "path": pathCmd, "edit": editCmd, "create": createCmd, "add": addCmd, "rm": rmCmd, "set": setCmd, "run": runCmd, "shell": shellCmd, "unmount": unmountCmd, "delete": deleteCmd, "rename": renameCmd, "prune": pruneCmd, "version": versionCmd, "status": statusCmd, "help": helpCmd}
}

func main() {
	syscall.Umask(0)
	commands := commandTable()

	name := "help"
	var args []string
	if len(os.Args) > 1 {
		name, args = os.Args[1], os.Args[2:]
	}

	if name == "-h" || name == "--help" {
		name, args = "help", nil
	}

	if commands[name] == nil {
		unknownCommand(name)
	}

	if wantsHelp(name, args) {
		fmt.Print(commandHelp(stdoutStyle(), findDoc(name)))
		return
	}

	commands[name](args)
}
