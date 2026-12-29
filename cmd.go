package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/pelletier/go-toml/v2"

	"vw/core"
)

const usage = "usage: vw <command>\n" +
	"  mount [-d|--detach] <view|file> [--scratch dir] [fuse opts...]   --detach mounts in the background and returns\n" +
	"  mount --member path [--as name] [--ro]... <mountpoint> [fuse opts...]   see vw mount for all flags\n" +
	"  list [<view>] [-j|--json]   list views, or one view's members\n" +
	"  path <view>     print a view's mount point\n" +
	"  edit <view>     open a view file in $EDITOR\n" +
	"  run <view> [--] <command> [args...]   run a command inside a view, mounting it if needed\n" +
	"  shell <view>    open $SHELL inside a view, mounting it if needed\n" +
	"  new <view> [path [--as name] [--ro]]... [--mount path]   create a view; a name goes in the central directory, a file path stays where it is\n" +
	"  add <view> <path> [--as name] [--ro]   add a member to a view\n" +
	"  rm <view> <member>   remove a member from a view\n" +
	"  status [<view|file>...] [-j|--json]   show whether views are mounted, the runs and shells in them, and every process holding them\n" +
	"  unmount <view>   unmount a view unless a run or shell is using it\n" +
	"  delete <view> [-j|--json]   delete a view and its data; files created at the view root move beside the view file\n" +
	"  rename <old> <new>   rename a view within its folder, moving its data\n" +
	"  set <view> <path> [--as name] [--ro]...   replace a view's members, keeping its other settings\n" +
	"  prune [-n|--dry-run] [-f|--force] [-j|--json]   remove the data of views whose file is gone; --force also removes files created at the view root\n" +
	"  version [-j|--json]   print the version and the FUSE backend in use\n" +
	"exit status: 2 usage, 3 no such view, 4 view in use, 5 mount failed, 1 anything else; run and shell exit with the command's own status"

// centralViews returns the central views directory and the sorted names of the views in it.
func centralViews() (string, []string, error) {
	dir, err := viewsDir()
	if err != nil {
		return "", nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", nil, err
	}
	var names []string
	for _, entry := range entries {
		if name, ok := strings.CutSuffix(entry.Name(), ".toml"); ok && !entry.IsDir() {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return dir, names, nil
}

// scratch files are saved at <name>.scratch
func keepScratch(scratch string, v *view) (string, error) {
	base := filepath.Join(filepath.Dir(v.Path), v.Name+".scratch")
	dest := base

	for n := 2; ; n++ {
		_, err := os.Lstat(dest)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return "", err
		}

		dest = fmt.Sprintf("%s-%d", base, n)
	}

	return dest, os.Rename(scratch, dest)
}

// scratch files are moved to <name>.scratch before deletion
func removeViewData(dir string, v *view) (string, error) {
	scratch := filepath.Join(dir, "root")
	created, err := os.ReadDir(scratch)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	kept := ""
	if len(created) > 0 {
		if kept, err = keepScratch(scratch, v); err != nil {
			return "", err
		}
	}

	return kept, os.RemoveAll(dir)
}

func deleteView(arg string) (string, error) {
	v, err := openView(arg)
	if err != nil {
		return "", err
	}

	dir, lock, err := lockView(v)
	if err != nil {
		return "", err
	}
	defer lock.Close()

	mounted, err := isMounted(v.Mount)
	if err != nil {
		return "", err
	}
	if mounted {
		return "", withExit(exitInUse, fmt.Errorf("%s is mounted; unmount it first", arg))
	}

	os.Remove(v.Mount)
	kept, err := removeViewData(dir, v)
	if err != nil {
		return "", err
	}

	return kept, os.Remove(v.Path)
}

// moves the view's data. refuses a mounted view and a name that is taken
func renameView(oldArg, newArg string) error {
	v, err := openView(oldArg)
	if err != nil {
		return err
	}

	target, err := resolveView(newArg)
	if err != nil {
		return err
	}

	if target, err = filepath.Abs(target); err != nil {
		return err
	}

	if filepath.Dir(target) != filepath.Dir(v.Path) {
		return fmt.Errorf("%s is not in the same folder as %s", newArg, oldArg)
	}

	if _, err := os.Lstat(target); err == nil {
		return fmt.Errorf("%s already exists", target)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	name := strings.TrimSuffix(filepath.Base(target), filepath.Ext(target))
	newDir, err := viewDataDir(&view{Name: name, Path: target})
	if err != nil {
		return err
	}

	if _, err := os.Lstat(newDir); err == nil {
		return fmt.Errorf("%s already has data at %s; remove it first", newArg, newDir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	dir, lock, err := lockView(v)
	if err != nil {
		return err
	}
	defer lock.Close()

	mounted, err := isMounted(v.Mount)
	if err != nil {
		return err
	}
	if mounted {
		return withExit(exitInUse, fmt.Errorf("%s is mounted; unmount it first", oldArg))
	}

	if err := os.Rename(dir, newDir); err != nil {
		return err
	}
	if err := os.Rename(v.Path, target); err != nil {
		os.Rename(newDir, dir)
		return err
	}

	renamed, err := loadViewFile(target)
	if err != nil {
		return nil
	}
	if renamed.Mount != v.Mount {
		os.Remove(v.Mount)
	}

	return recordOwner(newDir, renamed)
}

func printDeleted(out, notice io.Writer, kept string, asJSON bool) error {
	if asJSON {
		return writeJSON(out, struct {
			Scratch string `json:"scratch"`
		}{kept})
	}

	if kept != "" {
		fmt.Fprintf(notice, "vw: moved the files created at the view root to %s\n", kept)
	}

	return nil
}

func deleteCmd(args []string) {
	positional, asJSON := jsonFlag("delete", args)
	if len(positional) != 1 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}

	kept, err := deleteView(positional[0])
	if err != nil {
		fatal(err)
	}

	if err := printDeleted(os.Stdout, os.Stderr, kept, asJSON); err != nil {
		fatal(err)
	}
}

func renameCmd(args []string) {
	if len(args) != 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}

	if err := renameView(args[0], args[1]); err != nil {
		fatal(err)
	}
}

// listViews prints the name of every central view, or a JSON array of their names and files.
func listViews(w io.Writer, asJSON bool) error {
	dir, names, err := centralViews()
	if err != nil {
		return err
	}
	if asJSON {
		type entry struct {
			Name string `json:"name"`
			File string `json:"file"`
		}
		list := []entry{}
		for _, name := range names {
			list = append(list, entry{name, filepath.Join(dir, name+".toml")})
		}
		return writeJSON(w, list)
	}
	for _, name := range names {
		fmt.Fprintln(w, name)
	}
	return nil
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func patterns(list []string) []string {
	if list == nil {
		return []string{}
	}

	return list
}

func listMembers(w io.Writer, arg string, asJSON bool) error {
	v, err := openView(arg)
	if err != nil {
		return err
	}
	if asJSON {
		type member struct {
			Name    string   `json:"name"`
			Path    string   `json:"path"`
			Ro      bool     `json:"ro"`
			Missing bool     `json:"missing"`
			Include []string `json:"include"`
			Exclude []string `json:"exclude"`
		}
		out := struct {
			Mount   string   `json:"mount"`
			Include []string `json:"include"`
			Exclude []string `json:"exclude"`
			Members []member `json:"members"`
		}{
			Mount:   v.Mount,
			Include: patterns(v.Include),
			Exclude: patterns(v.Exclude),
			Members: []member{},
		}
		for _, m := range v.Members {
			_, err := os.Stat(m.Path)
			out.Members = append(out.Members, member{
				m.Name,
				m.Path,
				m.ReadOnly,
				err != nil,
				patterns(m.Include),
				patterns(m.Exclude),
			})
		}
		return writeJSON(w, out)
	}
	fmt.Fprintf(w, "mount %s\n", v.Mount)
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, m := range v.Members {
		var notes []string
		if m.ReadOnly {
			notes = append(notes, "ro")
		}
		if _, err := os.Stat(m.Path); err != nil {
			notes = append(notes, "missing")
		}
		fmt.Fprintf(table, "%s\t%s\t%s\n", m.Name, m.Path, strings.Join(notes, " "))
	}
	return table.Flush()
}

func openView(arg string) (*view, error) {
	path, err := resolveView(arg)
	if err != nil {
		return nil, err
	}
	return loadViewFile(path)
}

func listCmd(args []string) {
	positional, asJSON := jsonFlag("list", args)

	var err error
	switch len(positional) {
	case 0:
		err = listViews(os.Stdout, asJSON)
	case 1:
		err = listMembers(os.Stdout, positional[0], asJSON)
	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fatal(err)
	}
}

func pathCmd(args []string) {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	v, err := openView(args[0])
	if err != nil {
		fatal(err)
	}
	fmt.Println(filepath.Clean(v.Mount))
}

// noticeIfMounted tells the user to remount when v is mounted, because a mounted view keeps the
// settings it mounted with.
func noticeIfMounted(v *view, arg string, w io.Writer) {
	if mounted, _ := isMounted(v.Mount); mounted {
		fmt.Fprintf(w, "%s is mounted; remount to apply your changes\n", arg)
	}
}

// opens a view file in the editor, then says to remount if the view is mounted
func editView(arg string, editor []string, notice io.Writer) error {
	path, err := resolveView(arg)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err != nil {
		return noView(err)
	}
	before, _ := loadViewFile(path)
	cmd := exec.Command(editor[0], append(editor[1:], path)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	if before != nil {
		noticeIfMounted(before, arg, notice)
	}
	return nil
}

func editCmd(args []string) {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	editor := strings.Fields(os.Getenv("EDITOR"))
	if len(editor) == 0 {
		editor = []string{"vi"}
	}
	if err := editView(args[0], editor, os.Stderr); err != nil {
		fatal(err)
	}
}

// memberPath is how a view file records the member path p. A central view records it absolute, and
// a view file elsewhere records it relative to itself.
func memberPath(arg, file, p string) (string, error) {
	member, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if isViewFilePath(arg) {
		return filepath.Rel(filepath.Dir(file), member)
	}
	return member, nil
}

// newView writes a view file with the given members and mount point, and returns where it went. An
// empty mount leaves the default.
func newView(arg string, members []core.Member, mount string) (string, error) {
	path, err := resolveView(arg)
	if err != nil {
		return "", err
	}
	file, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	var f viewFile
	if mount != "" {
		if f.Mount, err = memberPath(arg, file, mount); err != nil {
			return "", err
		}
	}
	for _, m := range members {
		if _, err := os.Stat(m.Path); err != nil {
			return "", err
		}
		p, err := memberPath(arg, file, m.Path)
		if err != nil {
			return "", err
		}
		entry := viewMemberFile{Path: p, Ro: m.ReadOnly}
		if m.Name != filepath.Base(m.Path) {
			entry.As = m.Name
		}
		f.Member = append(f.Member, entry)
	}
	data, err := toml.Marshal(f)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return "", err
	}
	out, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return "", fmt.Errorf("%s already exists", file)
	}
	if err != nil {
		return "", err
	}
	if _, err := out.Write(data); err != nil {
		out.Close()
		return "", err
	}
	return file, out.Close()
}

// parseNewArgs reads <view> [path [--as name] [--ro]]... [--mount path], with flags anywhere. --as
// and --ro apply to the closest path before them.
func parseNewArgs(args []string) (view string, members []core.Member, mount string, err error) {
	var list memberFlag
	set := flag.NewFlagSet("new", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	set.Var(&memberAsFlag{members: &list}, "as", "")
	set.Var(&memberRoFlag{members: &list}, "ro", "")
	set.StringVar(&mount, "mount", "", "")
	for {
		if err = set.Parse(args); err != nil {
			return
		}
		if set.NArg() == 0 {
			break
		}
		if view == "" {
			view = set.Arg(0)
		} else if err = list.Set(set.Arg(0)); err != nil {
			return
		}
		args = set.Args()[1:]
	}
	if view == "" {
		err = errors.New("missing view")
	}
	return view, list, mount, err
}

func newCmd(args []string) {
	view, members, mount, err := parseNewArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vw: %v\n%s\n", err, usage)
		os.Exit(2)
	}
	path, err := newView(view, members, mount)
	if err != nil {
		fatal(err)
	}
	fmt.Println(path)
}

// addMember appends path to a view file as a member. It refuses a path that doesn't exist and a name
// another member already has, and says to remount if the view is mounted.
func addMember(arg, path, as string, ro bool, notice io.Writer) error {
	file, err := resolveView(arg)
	if err != nil {
		return err
	}
	f, err := readViewFile(file)
	if err != nil {
		return err
	}
	v, err := loadViewFile(file)
	if err != nil {
		return err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if _, err := os.Stat(abs); err != nil {
		return err
	}
	name := as
	if name == "" {
		name = filepath.Base(abs)
	}
	for _, m := range v.Members {
		if m.Name == name {
			return fmt.Errorf("%s already has a member named %q", arg, name)
		}
	}
	absFile, err := filepath.Abs(file)
	if err != nil {
		return err
	}
	stored, err := memberPath(arg, absFile, abs)
	if err != nil {
		return err
	}
	f.Member = append(f.Member, viewMemberFile{Path: stored, As: as, Ro: ro})
	if err := saveViewFile(file, f); err != nil {
		return err
	}
	noticeIfMounted(v, arg, notice)
	return nil
}

// addCmd takes its flags before or after the positional arguments.
func addCmd(args []string) {
	set := flag.NewFlagSet("add", flag.ExitOnError)
	as := set.String("as", "", "name the member differently from its directory")
	ro := set.Bool("ro", false, "refuse writes to the member")
	var positional []string
	for {
		set.Parse(args)
		if set.NArg() == 0 {
			break
		}
		positional = append(positional, set.Arg(0))
		args = set.Args()[1:]
	}
	if len(positional) != 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err := addMember(positional[0], positional[1], *as, *ro, os.Stderr); err != nil {
		fatal(err)
	}
}

// view needs to be remounted for updates to apply
func setMembers(arg string, members []core.Member, notice io.Writer) error {
	file, err := resolveView(arg)
	if err != nil {
		return err
	}

	f, err := readViewFile(file)
	if err != nil {
		return err
	}

	v, err := loadViewFile(file)
	if err != nil {
		return err
	}

	absFile, err := filepath.Abs(file)
	if err != nil {
		return err
	}

	old := make(map[string]viewMemberFile, len(f.Member))
	for i, m := range v.Members {
		if _, seen := old[m.Path]; !seen {
			old[m.Path] = f.Member[i]
		}
	}

	names := make(map[string]bool, len(members))
	entries := make([]viewMemberFile, 0, len(members))
	for _, m := range members {
		abs, err := filepath.Abs(m.Path)
		if err != nil {
			return err
		}

		if _, kept := old[abs]; !kept {
			if _, err := os.Stat(abs); err != nil {
				return err
			}
		}

		entry := viewMemberFile{Ro: m.ReadOnly, Include: old[abs].Include, Exclude: old[abs].Exclude}
		name := filepath.Base(abs)
		if m.Name != filepath.Base(m.Path) {
			name, entry.As = m.Name, m.Name
		}
		if names[name] {
			return fmt.Errorf("two members are named %q; name one with --as", name)
		}
		names[name] = true
		if entry.Path, err = memberPath(arg, absFile, abs); err != nil {
			return err
		}
		entries = append(entries, entry)
	}

	f.Member = entries
	if err := saveViewFile(file, f); err != nil {
		return err
	}
	noticeIfMounted(v, arg, notice)
	return nil
}

func setCmd(args []string) {
	view, members, mount, err := parseNewArgs(args)
	if err == nil && mount != "" {
		err = errors.New("set does not take --mount")
	}
	if err == nil && len(members) == 0 {
		err = errors.New("set needs at least one path")
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "vw: %v\n%s\n", err, usage)
		os.Exit(2)
	}

	if err := setMembers(view, members, os.Stderr); err != nil {
		fatal(err)
	}
}

// removeMember drops the member called name from a view file, and says to remount if the view is
// mounted.
func removeMember(arg, name string, notice io.Writer) error {
	file, err := resolveView(arg)
	if err != nil {
		return err
	}
	f, err := readViewFile(file)
	if err != nil {
		return err
	}
	v, err := loadViewFile(file)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(v.Members, func(m core.Member) bool { return m.Name == name })
	if i < 0 {
		return fmt.Errorf("%s has no member named %q", arg, name)
	}
	f.Member = slices.Delete(f.Member, i, i+1)
	if err := saveViewFile(file, f); err != nil {
		return err
	}
	noticeIfMounted(v, arg, notice)
	return nil
}

func rmCmd(args []string) {
	if len(args) != 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err := removeMember(args[0], args[1], os.Stderr); err != nil {
		fatal(err)
	}
}

type viewStatus struct {
	Name     string `json:"name"`
	File     string `json:"file"`
	Mount    string `json:"mount"`
	Mounted  bool   `json:"mounted"`
	Sessions bool   `json:"sessions"`

	Processes []sessionInfo `json:"processes"`
	Holders   []sessionInfo `json:"holders"`
}

// statusOf reports where a view lives, whether it is mounted, and the runs and shells using it.
func statusOf(arg string) (viewStatus, error) {
	v, err := openView(arg)
	if err != nil {
		return viewStatus{}, err
	}
	file, err := filepath.Abs(v.Path)
	if err != nil {
		return viewStatus{}, err
	}
	dir, err := viewDataDir(v)
	if err != nil {
		return viewStatus{}, err
	}
	mounted, err := isMounted(v.Mount)
	if err != nil {
		return viewStatus{}, err
	}
	processes, err := activeSessions(dir)
	if err != nil {
		return viewStatus{}, err
	}
	if processes == nil {
		processes = []sessionInfo{}
	}

	holders, err := holdersOf(v.Mount)
	if err != nil {
		return viewStatus{}, err
	}

	return viewStatus{
		v.Name,
		file,
		filepath.Clean(v.Mount),
		mounted,
		len(processes) > 0,
		processes,
		holders,
	}, nil
}

// prints a labelled group of processes under a view, or nothing when the group is empty
func printProcesses(w io.Writer, label string, list []sessionInfo) {
	if len(list) == 0 {
		return
	}

	fmt.Fprintf(w, "  %s\n", label)
	for _, p := range list {
		fmt.Fprintf(w, "    %d  %s\n", p.PID, strings.Join(p.Command, " "))
	}
}

// printStatus prints the status of the given views, or of every central view when none is given.
func printStatus(w io.Writer, args []string, asJSON bool) error {
	if len(args) == 0 {
		_, names, err := centralViews()
		if err != nil {
			return err
		}
		args = names
	}
	list := []viewStatus{}
	for _, arg := range args {
		s, err := statusOf(arg)
		if err != nil {
			return err
		}
		list = append(list, s)
	}
	if asJSON {
		return writeJSON(w, list)
	}
	table := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, s := range list {
		state := "unmounted"
		if s.Mounted {
			state = "mounted"
		}
		if s.Sessions {
			state += " in-use"
		}
		fmt.Fprintf(table, "%s\t%s\t%s\n", s.Name, state, s.Mount)
		printProcesses(table, "sessions", s.Processes)
		printProcesses(table, "holders", s.Holders)
	}
	return table.Flush()
}

func statusCmd(args []string) {
	positional, asJSON := jsonFlag("status", args)
	if err := printStatus(os.Stdout, positional, asJSON); err != nil {
		fatal(err)
	}
}
