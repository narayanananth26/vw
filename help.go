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
			name:    "new",
			summary: "Create a view",
			usage:   []string{"new <view> [path [--as name] [--ro]]... [--mount path]"},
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

const helpFooter = `A <view> is a name in the central directory, or the path of a view file:
an argument with a slash, or ending in .view or .toml.

Exit status:
  0  success
  1  any other failure
  2  usage error
  3  no such view
  4  view in use
  5  mount failed
  run and shell exit with the command's own status.

Run "vw <command> --help" for more information about a command.
`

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

func writeOptions(b *strings.Builder, options []option) {
	width := 0
	for _, o := range options {
		width = max(width, len(o.long))
	}

	b.WriteString("\nOptions:\n")
	for _, o := range options {
		short := "    "
		if o.short != "" {
			short = o.short + ", "
		}
		fmt.Fprintf(b, "  %s%-*s  %s\n", short, width, o.long, o.summary)
	}
}

func helpText() string {
	var b strings.Builder
	b.WriteString("Mount a view: a folder of files and folders picked from anywhere on disk.\n\n")
	b.WriteString("Usage:\n  vw <command> [arguments]\n")

	for _, group := range commandGroups {
		width := 0
		for _, c := range group.commands {
			width = max(width, len(c.name))
		}

		fmt.Fprintf(&b, "\n%s:\n", group.title)
		for _, c := range group.commands {
			fmt.Fprintf(&b, "  %-*s  %s\n", width, c.name, c.summary)
		}
	}

	writeOptions(&b, []option{{"-h", "--help", "help for vw"}})
	b.WriteString("\n" + helpFooter)
	return b.String()
}

func writeUsage(b *strings.Builder, doc *commandDoc) {
	b.WriteString("Usage:\n")
	for _, form := range doc.usage {
		fmt.Fprintf(b, "  vw %s\n", form)
	}
}

func commandHelp(doc *commandDoc) string {
	var b strings.Builder
	b.WriteString(doc.summary + "\n\n")
	writeUsage(&b, doc)

	if doc.detail != "" {
		b.WriteString("\n" + doc.detail + "\n")
	}

	writeOptions(&b, append(slices.Clone(doc.options), option{"-h", "--help", "help for " + doc.name}))
	return b.String()
}

func usageText(name string) string {
	var b strings.Builder
	writeUsage(&b, findDoc(name))
	fmt.Fprintf(&b, "\nRun \"vw %s --help\" for more information.\n", name)
	return b.String()
}

func usageError(name string) {
	fmt.Fprint(os.Stderr, usageText(name))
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
		fmt.Print(helpText())
	case 1:
		doc := findDoc(args[0])
		if doc == nil {
			fmt.Fprintf(os.Stderr, "vw: unknown command %q; run vw help\n", args[0])
			os.Exit(2)
		}
		fmt.Print(commandHelp(doc))
	default:
		usageError("help")
	}
}
