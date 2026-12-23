package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// ownerOf reads the owner record in the data folder of the view at file.
func ownerOf(t *testing.T, file string) (dataOwner, string) {
	t.Helper()
	v, err := openView(file)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := viewDataDir(v)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "owner.toml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var owner dataOwner
	if err := toml.Unmarshal(data, &owner); err != nil {
		t.Fatal(err)
	}
	return owner, path
}

func lockAndRelease(t *testing.T, file string) {
	t.Helper()
	v, err := openView(file)
	if err != nil {
		t.Fatal(err)
	}
	_, lock, err := lockView(v)
	if err != nil {
		t.Fatal(err)
	}
	lock.Close()
}

func TestLockViewRecordsTheViewFileAndMountPoint(t *testing.T) {
	file, mount := unmountedView(t)
	lockAndRelease(t, file)
	if owner, _ := ownerOf(t, file); owner.View != file || owner.Mount != mount {
		t.Errorf("owner = %+v, want %s mounted at %s", owner, file, mount)
	}
}

func TestLockViewRefreshesARecordWhenTheMountPointChanges(t *testing.T) {
	file, _ := unmountedView(t)
	lockAndRelease(t, file)
	moved := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.WriteFile(file, []byte("mount = \""+moved+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lockAndRelease(t, file)
	if owner, _ := ownerOf(t, file); owner.Mount != moved {
		t.Errorf("owner mount = %q, want %q", owner.Mount, moved)
	}
}

func TestLockViewLeavesAnUnchangedRecordAlone(t *testing.T) {
	file, _ := unmountedView(t)
	lockAndRelease(t, file)
	_, path := ownerOf(t, file)
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	lockAndRelease(t, file)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(old) {
		t.Error("lockView rewrote a record that had not changed")
	}
}

func TestViewMountSpecRecordsTheOwner(t *testing.T) {
	file, mount := unmountedView(t)
	if _, err := viewMountSpec(&mountFlags{}, []string{file}); err != nil {
		t.Fatal(err)
	}
	if owner, _ := ownerOf(t, file); owner.View != file || owner.Mount != mount {
		t.Errorf("owner = %+v, want %s mounted at %s", owner, file, mount)
	}
}

func TestRenameViewRecordsTheNewOwner(t *testing.T) {
	file, mount := unmountedView(t)
	target := filepath.Join(filepath.Dir(file), "busy.view")
	if err := renameView(file, target); err != nil {
		t.Fatal(err)
	}
	if owner, _ := ownerOf(t, target); owner.View != target || owner.Mount != mount {
		t.Errorf("owner = %+v, want %s mounted at %s", owner, target, mount)
	}
}
