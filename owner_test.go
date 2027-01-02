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

func TestLiveMountIsTheHeldMountPoint(t *testing.T) {
	dir := t.TempDir()
	if got := liveMount(dir); got != "" {
		t.Errorf("before any mount: %q", got)
	}

	held, err := holdMount(dir, "/mnt/x")
	if err != nil {
		t.Fatal(err)
	}
	if got := liveMount(dir); got != "/mnt/x" {
		t.Errorf("while held: %q", got)
	}

	held.Close()
	if got := liveMount(dir); got != "" {
		t.Errorf("after release: %q, want the stale mount point ignored", got)
	}
}

func TestHoldMountRefusesASecondHolder(t *testing.T) {
	dir := t.TempDir()
	held, err := holdMount(dir, "/mnt/x")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	if _, err := holdMount(dir, "/mnt/y"); err == nil {
		t.Fatal("a second holder was allowed")
	}
	if got := liveMount(dir); got != "/mnt/x" {
		t.Errorf("the refused holder changed the mount point to %q", got)
	}
}

// mountedAt holds the mount lock for a view file whose mount key is "one", as mountCmd would.
func mountedAt(t *testing.T) (file string, spec mountSpec, held *os.File) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	file = writeViewFile(t, dir, "x.view", "mount = \"one\"\n[[member]]\npath = \"a\"\n")
	spec, err := viewMountSpec(&mountFlags{}, []string{file})
	if err != nil {
		t.Fatal(err)
	}
	held, err = holdMount(spec.dataDir, spec.mountpoint)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { held.Close() })
	return file, spec, held
}

func TestLoadViewFileKeepsTheMountPointOfAMountedView(t *testing.T) {
	file, spec, held := mountedAt(t)
	dir := filepath.Dir(file)
	writeViewFile(t, dir, "x.view", "mount = \"two\"\n[[member]]\npath = \"a\"\n")

	v, err := loadViewFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if v.Mount != spec.mountpoint {
		t.Errorf("mounted: %s, want %s", v.Mount, spec.mountpoint)
	}

	held.Close()
	if v, err = loadViewFile(file); err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "two"); v.Mount != want {
		t.Errorf("unmounted: %s, want %s", v.Mount, want)
	}
}

func TestASecondMountAndTheOwnerRecordUseTheLiveMountPoint(t *testing.T) {
	file, spec, _ := mountedAt(t)
	writeViewFile(t, filepath.Dir(file), "x.view", "mount = \"two\"\n[[member]]\npath = \"a\"\n")

	again, err := viewMountSpec(&mountFlags{}, []string{file})
	if err != nil {
		t.Fatal(err)
	}
	if again.mountpoint != spec.mountpoint {
		t.Errorf("second mount would go to %s, want %s", again.mountpoint, spec.mountpoint)
	}

	lockAndRelease(t, file)
	if owner, _ := ownerOf(t, file); owner.Mount != spec.mountpoint {
		t.Errorf("owner.toml records %s, want %s", owner.Mount, spec.mountpoint)
	}
}
