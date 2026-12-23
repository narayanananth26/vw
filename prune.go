package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/pelletier/go-toml/v2"
)

func findOwner(dir string) (dataOwner, bool, error) {
	data, err := os.ReadFile(filepath.Join(dir, "owner.toml"))
	if err == nil {
		var owner dataOwner
		if err := toml.Unmarshal(data, &owner); err != nil {
			return dataOwner{}, false, err
		}

		name := strings.TrimSuffix(filepath.Base(owner.View), filepath.Ext(owner.View))
		want, err := viewDataDir(&view{
			Name: name,
			Path: owner.View,
		})

		return owner, want == dir, err
	}

	if !errors.Is(err, os.ErrNotExist) {
		return dataOwner{}, false, err
	}

	views, err := viewsDir()
	if err != nil {
		return dataOwner{}, false, err
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return dataOwner{}, false, err
	}

	base := filepath.Base(dir)
	if len(base) > 9 && base[len(base)-9] == '-' {
		name := base[:len(base)-9]
		file := filepath.Join(views, name+".toml")
		want, err := viewDataDir(&view{
			Name: name,
			Path: file,
		})
		if err != nil {
			return dataOwner{}, false, err
		}
		if want == dir {
			return dataOwner{
				View:  file,
				Mount: filepath.Join(home, "views", name),
			}, true, nil
		}
	}

	return dataOwner{}, false, nil
}

// removes dir when its view file is gone
func pruneDir(dir string, dry, force bool) (string, error) {
	owner, known, err := findOwner(dir)
	if err != nil {
		return "", err
	}
	if !known {
		return "no record of its view; remove it by hand", nil
	}

	if _, err := os.Lstat(owner.View); err == nil {
		return "in use", nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	mounted, err := isMounted(owner.Mount)
	if err != nil {
		return "", err
	}
	if mounted {
		return "still mounted at " + owner.Mount, nil
	}

	lock, err := os.Open(filepath.Join(dir, "start.lock"))
	if err == nil {
		defer lock.Close()
		if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			return "busy", nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}

	scratch := filepath.Join(dir, "root")
	created, err := os.ReadDir(scratch)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if len(created) > 0 && !force {
		return "holds files created at the view root in " + scratch + "; move them, or pass --force", nil
	}

	if dry {
		return "", nil
	}

	return "", os.RemoveAll(dir)
}

// removes view data when view file is gone
func pruneData(dry, force bool, out io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}

	root := filepath.Join(home, ".local", "share", "vw", "views")
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		dir := filepath.Join(root, entry.Name())
		reason, err := pruneDir(dir, dry, force)
		switch {
		case err != nil:
			return err
		case reason == "in use":
		case reason != "":
			fmt.Fprintf(out, "kept %s: %s\n", dir, reason)
		case dry:
			fmt.Fprintf(out, "would remove %s\n", dir)
		default:
			fmt.Fprintf(out, "removed %s\n", dir)
		}
	}

	return nil
}

func pruneCmd(args []string) {
	var dry, force bool
	flags := flag.NewFlagSet("prune", flag.ExitOnError)
	flags.Usage = func() { fmt.Fprintln(os.Stderr, usage) }

	flags.BoolVar(&dry, "n", false, "short for --dry-run")
	flags.BoolVar(&dry, "dry-run", false, "say what would be removed and remove nothing")
	flags.BoolVar(&force, "f", false, "short for --force")
	flags.BoolVar(&force, "force", false, "also remove data that holds files created at the view root")

	flags.Parse(args)

	if flags.NArg() != 0 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}

	if err := pruneData(dry, force, os.Stdout); err != nil {
		fatal(err)
	}
}
