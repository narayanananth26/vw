package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

type option struct {
	short, long string
	summary     string
}

type commandDoc struct {
	name    string
	summary string
	usage   []string
	detail  string
	options []option
}

type commandGroup struct {
	title    string
	commands []commandDoc
}

var (
	jsonOption = option{"-j", "--json", "print JSON"}
	asOption   = option{"", "--as name", "name the closest path before it, instead of its folder's name"}
	roOption   = option{"", "--ro", "refuse writes to the closest path before it"}
)

var commandGroups = []commandGroup{
	{"Views", []commandDoc{
		{
			name:    "create",
			summary: "Create a view",
			usage:   []string{"create <view> [path [--as name] [--ro]]... [--mount path]"},
			detail:  "A name goes in the central directory, a file path stays where it is.\nPrints the path of the view file.",
			options: []option{asOption, roOption, {"", "--mount path", "mount the view at path"}},
		},
		{
			name:    "edit",
			summary: "Open a view file in $EDITOR",
			usage:   []string{"edit <view>"},
			detail:  "Uses vi when $EDITOR is not set.",
		},
		{
			name:    "rename",
			summary: "Rename a view within its folder, moving its data",
			usage:   []string{"rename <old> <new>"},
			detail:  "Refuses a mounted view and a name that is taken.",
		},
		{
			name:    "delete",
			summary: "Delete a view and its data",
			usage:   []string{"delete <view> [-j|--json]"},
			detail:  "Files created at the view root move beside the view file.\nRefuses a mounted view.",
			options: []option{jsonOption},
		},
		{
			name:    "list",
			summary: "List views, or one view's members",
			usage:   []string{"list [<view>] [-j|--json]"},
			options: []option{jsonOption},
		},
		{
			name:    "path",
			summary: "Print a view's mount point",
			usage:   []string{"path <view>"},
		},
	}},
	{"Members", []commandDoc{
		{
			name:    "add",
			summary: "Add a member to a view",
			usage:   []string{"add <view> <path> [--as name] [--ro]"},
			detail:  "Refuses a path that doesn't exist and a name another member already has.",
			options: []option{
				{"", "--as name", "name the member differently from its folder"},
				{"", "--ro", "refuse writes to the member"},
			},
		},
		{
			name:    "set",
			summary: "Replace a view's members, keeping its other settings",
			usage:   []string{"set <view> <path> [--as name] [--ro]..."},
			options: []option{asOption, roOption},
		},
		{
			name:    "rm",
			summary: "Remove a member from a view",
			usage:   []string{"rm <view> <member>"},
			detail:  "<member> is the member's name, as vw list <view> shows it.",
		},
	}},
	{"Mounting", []commandDoc{
		{
			name:    "mount",
			summary: "Mount a view, or members given as flags",
			usage: []string{
				"mount [-d|--detach] <view|file> [--scratch dir] [fuse opts...]",
				"mount [--include pattern]... [--exclude pattern]... [--scratch dir]\n" +
					"      --member path [--as name] [--ro] [--member-include pattern]... [--member-exclude pattern]... ...\n" +
					"      <mountpoint> [fuse opts...]",
			},
			detail: "The first form mounts a view and stays in the foreground unless --detach is given.\nThe second form mounts the members given as flags, without a view file.",
			options: []option{
				{"-d", "--detach", "mount a view in the background and return once it is up"},
				{"", "--scratch dir", "folder holding files created at the view root"},
				{"", "--member path", "folder to show; repeat for more"},
				{"", "--as name", "name the closest --member before it, instead of its folder's name"},
				{"", "--ro", "refuse writes to the closest --member before it"},
				{"", "--include pattern", "show only paths matching this gitignore pattern in the whole view; repeat for more"},
				{"", "--exclude pattern", "hide paths matching this gitignore pattern in the whole view; repeat for more"},
				{"", "--member-include pattern", "like --include, for the closest --member before it"},
				{"", "--member-exclude pattern", "like --exclude, for the closest --member before it"},
			},
		},
		{
			name:    "unmount",
			summary: "Unmount a view unless a run or shell is using it",
			usage:   []string{"unmount <view>"},
		},
		{
			name:    "run",
			summary: "Run a command inside a view, mounting it if needed",
			usage:   []string{"run <view> [--] <command> [args...]"},
			detail:  "The command runs in the view's mount point with VW_VIEW and VW_ROOT set.\nExits with the command's own status.",
		},
		{
			name:    "shell",
			summary: "Open $SHELL inside a view, mounting it if needed",
			usage:   []string{"shell <view>"},
			detail:  "The shell runs in the view's mount point with VW_VIEW and VW_ROOT set.\nExits with the shell's own status.",
		},
		{
			name:    "status",
			summary: "Show whether views are mounted and what is using them",
			usage:   []string{"status [<view|file>...] [-j|--json]"},
			detail:  "Lists the runs and shells in each view, and every process holding its mount.",
			options: []option{jsonOption},
		},
	}},
	{"Other", []commandDoc{
		{
			name:    "prune",
			summary: "Remove the data of views whose file is gone",
			usage:   []string{"prune [-n|--dry-run] [-f|--force] [-j|--json]"},
			options: []option{
				{"-n", "--dry-run", "say what would be removed and remove nothing"},
				{"-f", "--force", "also remove data that holds files created at the view root"},
				jsonOption,
			},
		},
		{
			name:    "help",
			summary: "Help about any command",
			usage:   []string{"help [command]"},
		},
		{
			name:    "version",
			summary: "Print the version and the FUSE backend in use",
			usage:   []string{"version [-j|--json]"},
			options: []option{jsonOption},
		},
	}},
}

const viewNote = `A <view> is a name in the central directory, or the path of a view file:
an argument with a slash, or ending in .view or .toml.
`

const exitStatuses = `  0  success
  1  any other failure
  2  usage error
  3  no such view
  4  view in use
  5  mount failed
  run and shell exit with the command's own status.
`

type style struct {
	color bool
}

func (self style) wrap(code, text string) string {
	if !self.color {
		return text
	}

	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (self style) heading(text string) string {
	return self.wrap("1", text)
}

func (self style) keyword(text string) string {
	return self.wrap("31", text)
}

func (self style) failure(text string) string {
	return self.wrap("1;31", text)
}

func styleFor(file *os.File) style {
	info, err := file.Stat()
	terminal := err == nil && info.Mode()&os.ModeCharDevice != 0
	return style{color: terminal && os.Getenv("NO_COLOR") == ""}
}

func stdoutStyle() style {
	return styleFor(os.Stdout)
}

func printError(format string, args ...any) {
	prefix := styleFor(os.Stderr).failure("vw:")
	fmt.Fprintf(os.Stderr, "%s %s\n", prefix, fmt.Sprintf(format, args...))
}

func unknownCommand(name string) {
	printError("unknown command %q; run %s", name, styleFor(os.Stderr).keyword("vw help"))
	os.Exit(2)
}

func findDoc(name string) *commandDoc {
	for _, group := range commandGroups {
		for i := range group.commands {
			if group.commands[i].name == name {
				return &group.commands[i]
			}
		}
	}

	return nil
}

func writeOptions(b *strings.Builder, st style, options []option) {
	width := 0
	for _, o := range options {
		width = max(width, len(o.long))
	}

	b.WriteString("\n" + st.heading("Options:") + "\n")
	for _, o := range options {
		short := "    "
		if o.short != "" {
			short = o.short + ", "
		}
		flags := fmt.Sprintf("%s%-*s", short, width, o.long)
		fmt.Fprintf(b, "  %s  %s\n", st.keyword(flags), o.summary)
	}
}

func helpText(st style) string {
	var b strings.Builder
	b.WriteString("Mount a view: a folder of files and folders picked from anywhere on disk.\n\n")
	b.WriteString(st.heading("Usage:") + "\n  vw <command> [arguments]\n")

	for _, group := range commandGroups {
		width := 0
		for _, c := range group.commands {
			width = max(width, len(c.name))
		}

		b.WriteString("\n" + st.heading(group.title+":") + "\n")
		for _, c := range group.commands {
			name := fmt.Sprintf("%-*s", width, c.name)
			fmt.Fprintf(&b, "  %s  %s\n", st.keyword(name), c.summary)
		}
	}

	writeOptions(&b, st, []option{{"-h", "--help", "help for vw"}})
	b.WriteString("\n" + viewNote)
	b.WriteString("\n" + st.heading("Exit status:") + "\n" + exitStatuses)
	fmt.Fprintf(&b, "\nRun %s for more information about a command.\n", st.keyword(`"vw <command> --help"`))
	return b.String()
}

func writeUsage(b *strings.Builder, st style, doc *commandDoc) {
	b.WriteString(st.heading("Usage:") + "\n")
	for _, form := range doc.usage {
		fmt.Fprintf(b, "  vw %s\n", form)
	}
}

func commandHelp(st style, doc *commandDoc) string {
	var b strings.Builder
	b.WriteString(doc.summary + "\n\n")
	writeUsage(&b, st, doc)

	if doc.detail != "" {
		b.WriteString("\n" + doc.detail + "\n")
	}

	writeOptions(&b, st, append(slices.Clone(doc.options), option{"-h", "--help", "help for " + doc.name}))
	return b.String()
}

func usageText(st style, name string) string {
	var b strings.Builder
	writeUsage(&b, st, findDoc(name))
	fmt.Fprintf(&b, "\nRun %s for more information.\n", st.keyword(`"vw `+name+` --help"`))
	return b.String()
}

func printUsage(name string) {
	fmt.Fprint(os.Stderr, usageText(styleFor(os.Stderr), name))
}

func usageError(name string) {
	printUsage(name)
	os.Exit(2)
}

// run passes everything after the view to its command
func wantsHelp(name string, args []string) bool {
	if name == "run" && len(args) > 1 {
		args = args[:1]
	}

	for _, arg := range args {
		switch arg {
		case "--":
			return false
		case "-h", "--help":
			return true
		}
	}

	return false
}

func helpCmd(args []string) {
	switch len(args) {
	case 0:
		fmt.Print(helpText(stdoutStyle()))
	case 1:
		doc := findDoc(args[0])
		if doc == nil {
			unknownCommand(args[0])
		}
		fmt.Print(commandHelp(stdoutStyle(), doc))
	default:
		usageError("help")
	}
}
