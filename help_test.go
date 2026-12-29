package main

import (
	"strings"
	"testing"
)

func TestEveryCommandIsDocumented(t *testing.T) {
	documented := map[string]bool{}
	for _, group := range commandGroups {
		for _, doc := range group.commands {
			if documented[doc.name] {
				t.Errorf("%s is documented twice", doc.name)
			}
			documented[doc.name] = true

			if commandTable()[doc.name] == nil {
				t.Errorf("%s is documented but is not a command", doc.name)
			}
			if doc.summary == "" || len(doc.usage) == 0 {
				t.Errorf("%s needs a summary and a usage line", doc.name)
			}
		}
	}

	for name := range commandTable() {
		if !documented[name] {
			t.Errorf("%s has no help", name)
		}
	}
}

func TestHelpListsOneCommandPerLine(t *testing.T) {
	var lines []string
	for line := range strings.SplitSeq(helpText(style{}), "\n") {
		if strings.HasPrefix(line, "  unmount ") {
			lines = append(lines, line)
		}
	}

	if len(lines) != 1 || !strings.Contains(lines[0], "Unmount a view") {
		t.Errorf("unmount lines = %q", lines)
	}
}

func TestCommandHelp(t *testing.T) {
	got := commandHelp(style{}, findDoc("prune"))
	for _, want := range []string{
		"Remove the data of views whose file is gone\n",
		"Usage:\n  vw prune [-n|--dry-run] [-f|--force] [-j|--json]\n",
		"  -n, --dry-run  say what would be removed and remove nothing\n",
		"  -h, --help     help for prune\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("prune help lacks %q:\n%s", want, got)
		}
	}
}

func TestUsageText(t *testing.T) {
	want := "Usage:\n  vw rm <view> <member>\n\nRun \"vw rm --help\" for more information.\n"
	if got := usageText(style{}, "rm"); got != want {
		t.Errorf("usageText(rm) = %q, want %q", got, want)
	}
}

func TestWantsHelp(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want bool
	}{
		{"list", []string{"--help"}, true},
		{"list", []string{"work", "-h"}, true},
		{"list", []string{"work"}, false},
		{"mount", []string{"work", "--", "-h"}, false},
		{"run", []string{"-h"}, true},
		{"run", []string{"work", "ls", "--help"}, false},
	}

	for _, c := range cases {
		if got := wantsHelp(c.name, c.args); got != c.want {
			t.Errorf("wantsHelp(%s, %q) = %v, want %v", c.name, c.args, got, c.want)
		}
	}
}

func TestColorKeepsColumnsAligned(t *testing.T) {
	got := helpText(style{color: true})
	for _, want := range []string{
		"\x1b[1mMounting:\x1b[0m\n",
		"  \x1b[31mrun    \x1b[0m  Run a command inside a view, mounting it if needed\n",
		"  \x1b[31m-h, --help\x1b[0m  help for vw\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("colored help lacks %q:\n%s", want, got)
		}
	}
}
