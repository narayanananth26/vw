package main

import (
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/winfsp/cgofuse/fuse"

	"vw/core"
)

type listFlag []string

func (self *listFlag) String() string {
	return strings.Join(*self, " ")
}

func (self *listFlag) Set(value string) error {
	*self = append(*self, value)
	return nil
}

type memberFlag []core.Member

func (self *memberFlag) String() string {
	paths := make([]string, len(*self))
	for i, m := range *self {
		paths[i] = m.Path
	}
	return strings.Join(paths, " ")
}

func (self *memberFlag) Set(path string) error {
	if path == "" {
		return errors.New("member has an empty path")
	}
	*self = append(*self, core.Member{Name: filepath.Base(path), Path: path})
	return nil
}

// last is the member given by the closest --member so far.
func (self *memberFlag) last() (*core.Member, error) {
	if len(*self) == 0 {
		return nil, errors.New("must come after a member")
	}
	return &(*self)[len(*self)-1], nil
}

// memberFilterFlag adds a pattern to the member given by the closest --member before it.
type memberFilterFlag struct {
	members *memberFlag
	exclude bool
}

func (self *memberFilterFlag) String() string {
	return ""
}

func (self *memberFilterFlag) Set(pattern string) error {
	m, e := self.members.last()
	if e != nil {
		return e
	}
	if self.exclude {
		m.Exclude = append(m.Exclude, pattern)
	} else {
		m.Include = append(m.Include, pattern)
	}
	return nil
}

// memberAsFlag names the member given by the closest --member before it.
type memberAsFlag struct {
	members *memberFlag
}

func (self *memberAsFlag) String() string {
	return ""
}

func (self *memberAsFlag) Set(name string) error {
	m, e := self.members.last()
	if e != nil {
		return e
	}
	m.Name = name
	return nil
}

// memberRoFlag makes the member given by the closest --member before it read-only.
type memberRoFlag struct {
	members *memberFlag
}

func (self *memberRoFlag) String() string {
	return ""
}

func (self *memberRoFlag) IsBoolFlag() bool {
	return true
}

func (self *memberRoFlag) Set(value string) error {
	m, e := self.members.last()
	if e != nil {
		return e
	}
	m.ReadOnly, e = strconv.ParseBool(value)
	return e
}

type mountFlags struct {
	include, exclude listFlag
	members          memberFlag
	scratch          string
	readyFD          int
	detach           bool
}

func (self *mountFlags) register(set *flag.FlagSet) {
	set.Var(&self.include, "include", "show only paths matching this gitignore pattern in the whole view; repeat for more")
	set.Var(&self.exclude, "exclude", "hide paths matching this gitignore pattern in the whole view; repeat for more")
	set.Var(&self.members, "member", "folder to show; repeat for more")
	set.StringVar(&self.scratch, "scratch", "", "folder holding files created at the view root; default ~/.local/share/vw/views/<mountpoint name>/root")
	set.IntVar(&self.readyFD, "ready-fd", 0, "internal: file descriptor to write one byte to once the view is mounted")
	set.BoolVar(&self.detach, "d", false, "short for --detach")
	set.BoolVar(&self.detach, "detach", false, "mount a view in the background and return once it is up")
	set.Var(&memberAsFlag{members: &self.members}, "as", "name the closest --member before it, instead of its folder's name")
	set.Var(&memberRoFlag{members: &self.members}, "ro", "refuse writes to the closest --member before it")
	set.Var(&memberFilterFlag{members: &self.members}, "member-include", "like --include, for the closest --member before it")
	set.Var(&memberFilterFlag{members: &self.members, exclude: true}, "member-exclude", "like --exclude, for the closest --member before it")
}

func (self *mountFlags) onlyDetach() bool {
	return len(self.members) == 0 && len(self.include) == 0 && len(self.exclude) == 0 && self.scratch == ""
}

// returns absolute path where scratch dir will be mounted
func scratchDir(flagValue, mountpoint string) (string, error) {
	if flagValue != "" {
		return filepath.Abs(flagValue)
	}
	abs, e := filepath.Abs(mountpoint)
	if e != nil {
		return "", e
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return "", e
	}
	return filepath.Join(home, ".local", "share", "vw", "views", filepath.Base(abs), "root"), nil
}

// loadMember points m at a real, symlink-free directory or regular file.
func loadMember(m core.Member) (core.Member, error) {
	abs, e := filepath.Abs(m.Path)
	if e != nil {
		return m, e
	}
	m.Path, e = filepath.EvalSymlinks(abs)
	if e != nil {
		return m, e
	}
	fi, e := os.Stat(m.Path)
	if e != nil {
		return m, e
	}
	switch {
	case fi.IsDir():
	case fi.Mode().IsRegular():
		m.File = true
	default:
		return m, fmt.Errorf("%s is not a directory or regular file", m.Path)
	}
	return m, nil
}

// loadMembers loads every member it can and reports the ones it had to leave out.
func loadMembers(members []core.Member) (loaded []core.Member, skipped []error) {
	for _, m := range members {
		m, e := loadMember(m)
		if e != nil {
			skipped = append(skipped, fmt.Errorf("member %q: %w", m.Name, e))
			continue
		}
		loaded = append(loaded, m)
	}
	return loaded, skipped
}

func deviceOf(path string) (int32, error) {
	fi, e := os.Stat(path)
	if e != nil {
		return 0, e
	}
	return fi.Sys().(*syscall.Stat_t).Dev, nil
}

// isMounted reports whether a filesystem is mounted at path, which holds when path is on a
// different device from its parent. A path that does not exist is not mounted.
func isMounted(path string) (bool, error) {
	abs, e := filepath.Abs(path)
	if e != nil {
		return false, e
	}
	dev, e := deviceOf(abs)
	if errors.Is(e, os.ErrNotExist) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	parent, e := deviceOf(filepath.Dir(abs))
	if e != nil {
		return false, e
	}
	return dev != parent, nil
}

// checkMountPoint refuses a directory that is already a mount or would hide files if mounted over.
func checkMountPoint(path string) error {
	mounted, e := isMounted(path)
	if e != nil {
		return e
	}
	if mounted {
		return fmt.Errorf("%s is already a mount point", path)
	}
	entries, e := os.ReadDir(path)
	if e != nil {
		return e
	}
	if len(entries) > 0 {
		return fmt.Errorf("%s is not empty", path)
	}
	return nil
}

type mountSpec struct {
	members          []core.Member
	include, exclude []string
	mountpoint       string
	scratch          string
	fuseOpts         []string
	readyFD          int
	viewPath         string
	dataDir          string
}

// sidecarDir sits beside the scratch directory, so a custom --scratch gets its own.
func sidecarDir(scratch string) string {
	return scratch + ".appledouble"
}

func viewDataDir(v *view) (string, error) {
	home, e := os.UserHomeDir()
	if e != nil {
		return "", e
	}
	// key by view path
	sum := sha256.Sum256([]byte(v.Path))
	return filepath.Join(home, ".local", "share", "vw", "views", fmt.Sprintf("%s-%x", v.Name, sum[:4])), nil
}

func viewScratchDir(flagValue string, v *view) (string, error) {
	if flagValue != "" {
		return filepath.Abs(flagValue)
	}
	dir, e := viewDataDir(v)
	if e != nil {
		return "", e
	}
	return filepath.Join(dir, "root"), nil
}

func flagMountSpec(mount *mountFlags, args []string) (mountSpec, error) {
	scratch, e := scratchDir(mount.scratch, args[0])
	if e != nil {
		return mountSpec{}, e
	}
	return mountSpec{members: mount.members, include: mount.include, exclude: mount.exclude, mountpoint: args[0], scratch: scratch, fuseOpts: args[1:], readyFD: mount.readyFD}, nil
}

func viewMountSpec(mount *mountFlags, args []string) (mountSpec, error) {
	if len(mount.include) > 0 || len(mount.exclude) > 0 {
		return mountSpec{}, errors.New("--include and --exclude need --member; a view file sets its own filters")
	}
	path, e := resolveView(args[0])
	if e != nil {
		return mountSpec{}, e
	}
	v, e := loadViewFile(path)
	if e != nil {
		return mountSpec{}, e
	}
	if e := os.MkdirAll(v.Mount, 0o755); e != nil {
		return mountSpec{}, e
	}
	scratch, e := viewScratchDir(mount.scratch, v)
	if e != nil {
		return mountSpec{}, e
	}

	// foreground mount takes no lock -> record owner without locking
	dir, err := viewDataDir(v)
	if err != nil {
		return mountSpec{}, err
	}

	if err := recordOwner(dir, v); err != nil {
		return mountSpec{}, err
	}

	return mountSpec{members: v.Members,
		include:    v.Include,
		exclude:    v.Exclude,
		mountpoint: v.Mount,
		scratch:    scratch,
		fuseOpts:   args[1:],
		readyFD:    mount.readyFD,
		viewPath:   v.Path,
		dataDir:    dir,
	}, nil
}

func buildView(spec mountSpec, b backend) (*core.View, []error, error) {
	members, skipped := loadMembers(spec.members)
	if len(members) == 0 {
		return nil, skipped, errors.New("no usable members")
	}

	opts := append([]core.Option{
		core.WithInclude(spec.include...),
		core.WithExclude(spec.exclude...),
		core.WithScratch(spec.scratch),
	}, sidecarOpts(b, spec.scratch)...)
	view, err := core.New(members, opts...)

	return view, skipped, err
}

// readyFile wraps the descriptor a parent passed in, or returns nil when there is none. Descriptors
// 0 to 2 are the standard streams, so they never count.
func readyFile(fd int) *os.File {
	if fd < 3 {
		return nil
	}
	return os.NewFile(uintptr(fd), "ready")
}

func mountCmd(args []string) {
	var mount mountFlags
	flags := flag.NewFlagSet("mount", flag.ExitOnError)
	flags.Usage = func() { printUsage("mount") }
	mount.register(flags)
	flags.Parse(args)

	if flags.NArg() < 1 {
		usageError("mount")
	}

	if mount.detach {
		if !mount.onlyDetach() || flags.NArg() != 1 {
			printError("--detach takes a view and nothing else")
			os.Exit(2)
		}

		if e := mountDetached(flags.Arg(0), systemMountOps); e != nil {
			fatal(e)
		}
		return
	}

	build := viewMountSpec
	if len(mount.members) > 0 {
		build = flagMountSpec
	}

	spec, err := build(&mount, flags.Args())
	if err != nil {
		fatal(err)
	}

	b := detectBackend(fileExists)
	view, skipped, err := buildView(spec, b)
	for _, e := range skipped {
		fmt.Fprintf(os.Stderr, "vw: warning: skipping %v\n", e)
	}
	if err != nil {
		fatal(err)
	}

	if fi, err := os.Stat(spec.mountpoint); err != nil || !fi.IsDir() {
		fatal(fmt.Errorf("%s is not a directory", spec.mountpoint))
	}
	if err := checkMountPoint(spec.mountpoint); err != nil {
		fatal(err)
	}
	if err := os.MkdirAll(spec.scratch, 0o755); err != nil {
		fatal(err)
	}

	var held *os.File
	if spec.dataDir != "" {
		if held, err = holdMount(spec.dataDir, spec.mountpoint); err != nil {
			fatal(err)
		}
	}

	fs := &viewFS{
		scratch: spec.scratch,
		mounted: fuse.Now(),
		ready:   readyFile(spec.readyFD),
		held:    held,
		backend: b,
	}
	fs.view.Store(view)

	_host = fuse.NewFileSystemHost(fs)
	if spec.viewPath != "" {
		fs.reloader = &reloader{
			fs:      fs,
			spec:    spec,
			backend: b,
		}
	}
	_host.Mount(spec.mountpoint, append(defaultFuseOpts(b), spec.fuseOpts...))
}
