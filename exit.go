package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"runtime/debug"
)

// 1 - any other failure, 2 - usage error
const (
	exitNoView      = 3
	exitInUse       = 4
	exitMountFailed = 5
)

type exitError struct {
	code int
	err  error
}

func (self *exitError) Error() string {
	return self.err.Error()
}

func (self *exitError) Unwrap() error {
	return self.err
}

func withExit(code int, err error) error {
	if err == nil {
		return nil
	}

	return &exitError{
		code: code,
		err:  err,
	}
}

// marks a view file that doesn't exist
func noView(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return withExit(exitNoView, err)
	}

	return err
}

func exitCode(err error) int {
	if exit, ok := errors.AsType[*exitError](err); ok {
		return exit.code
	}

	return 1
}

// --json / -j
func jsonFlag(name string, args []string) ([]string, bool) {
	var asJSON bool
	set := flag.NewFlagSet(name, flag.ExitOnError)
	set.Usage = func() { fmt.Fprintln(os.Stderr, usage) }
	set.BoolVar(&asJSON, "j", false, "short for --json")
	set.BoolVar(&asJSON, "json", false, "print JSON")

	var positional []string
	for {
		set.Parse(args)
		if set.NArg() == 0 {
			break
		}

		positional = append(positional, set.Arg(0))
		args = set.Args()[1:]
	}

	return positional, asJSON
}

func (self backend) String() string {
	switch self {
	case macFUSE:
		return "macfuse"
	case fuseT:
		return "fuse-t"
	}

	return "none"
}

func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return "dev"
	}

	return info.Main.Version
}

func printVersion(w io.Writer, version string, b backend, asJSON bool) error {
	if asJSON {
		return writeJSON(w, struct {
			Version string `json:"version"`
			Backend string `json:"backend"`
		}{version, b.String()})
	}

	_, err := fmt.Fprintf(w, "vw %s\nbackend %s\n", version, b)
	return err
}

func versionCmd(args []string) {
	positional, asJSON := jsonFlag("version", args)
	if len(positional) != 0 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}

	if err := printVersion(os.Stdout, buildVersion(), detectBackend(fileExists), asJSON); err != nil {
		fatal(err)
	}
}
