package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// mountedForReload builds a view from a file with members a and b, as mountCmd would.
func mountedForReload(t *testing.T) (*viewFS, mountSpec, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	for _, name := range []string{"a", "b", "c"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	file := writeViewFile(t, dir, "x.view", "[[member]]\npath = \"a\"\n[[member]]\npath = \"b\"\n")
	spec, err := viewMountSpec(&mountFlags{}, []string{file})
	if err != nil {
		t.Fatal(err)
	}
	view, _, err := buildView(spec, macFUSE)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(spec.scratch, 0o755); err != nil {
		t.Fatal(err)
	}
	return newTestFS(view, spec.scratch), spec, file
}

func lastReload(t *testing.T, spec mountSpec) reloadResult {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(spec.dataDir, "reload.toml"))
	if err != nil {
		t.Fatal(err)
	}
	var result reloadResult
	if err := toml.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestBuildViewReportsSkippedMembers(t *testing.T) {
	_, spec, _ := mountedForReload(t)
	spec.members = append(spec.members, spec.members[0])
	spec.members[2].Name, spec.members[2].Path = "gone", filepath.Join(t.TempDir(), "gone")
	view, skipped, err := buildView(spec, macFUSE)
	if err != nil {
		t.Fatal(err)
	}
	if got := view.Names(); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("members = %v, want a and b", got)
	}
	if len(skipped) != 1 || !strings.Contains(skipped[0].Error(), `"gone"`) {
		t.Errorf("skipped = %v, want the gone member", skipped)
	}
}

func TestBuildViewNeedsAUsableMember(t *testing.T) {
	_, spec, _ := mountedForReload(t)
	spec.members = spec.members[:1]
	spec.members[0].Path = filepath.Join(t.TempDir(), "gone")
	if _, skipped, err := buildView(spec, macFUSE); err == nil || len(skipped) != 1 {
		t.Errorf("err = %v, skipped = %v, want an error and one skipped member", err, skipped)
	}
}

func TestViewMountSpecRecordsWhatReloadNeeds(t *testing.T) {
	_, spec, file := mountedForReload(t)
	if spec.viewPath != file || filepath.Join(spec.dataDir, "root") != spec.scratch {
		t.Errorf("viewPath = %q, dataDir = %q", spec.viewPath, spec.dataDir)
	}
	flagSpec, err := flagMountSpec(&mountFlags{members: memberFlag{{Name: "a", Path: "/a"}}}, []string{"/x/mnt"})
	if err != nil {
		t.Fatal(err)
	}
	if flagSpec.viewPath != "" || flagSpec.dataDir != "" {
		t.Errorf("a flag mount got viewPath %q and dataDir %q", flagSpec.viewPath, flagSpec.dataDir)
	}
}

func TestReloadViewSwapsInTheEditedFile(t *testing.T) {
	fs, spec, file := mountedForReload(t)
	os.WriteFile(file, []byte("exclude = [\"c/hidden\"]\n[[member]]\npath = \"b\"\n[[member]]\npath = \"c\"\n"), 0o644)
	os.Mkdir(filepath.Join(filepath.Dir(file), "c", "hidden"), 0o755)
	os.Mkdir(filepath.Join(filepath.Dir(file), "c", "shown"), 0o755)
	if err := reloadView(fs, spec, macFUSE); err != nil {
		t.Fatal(err)
	}
	if got := listView(t, fs, "/"); !slices.Equal(got, []string{"b", "c"}) {
		t.Errorf("root = %v, want b and c", got)
	}
	if got := listView(t, fs, "/c"); !slices.Equal(got, []string{"shown"}) {
		t.Errorf("/c = %v, want the new exclude applied", got)
	}
	if result := lastReload(t, spec); result.Error != "" || len(result.Skipped) != 0 {
		t.Errorf("recorded %+v, want a clean reload", result)
	}
}

func TestReloadViewKeepsTheOldViewWhenTheFileFails(t *testing.T) {
	for name, content := range map[string]string{
		"bad TOML":          "[[member",
		"no usable members": "[[member]]\npath = \"gone\"\n",
		"duplicate names":   "[[member]]\npath = \"a\"\n[[member]]\npath = \"b\"\nas = \"a\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			fs, spec, file := mountedForReload(t)
			os.WriteFile(file, []byte(content), 0o644)
			err := reloadView(fs, spec, macFUSE)
			if err == nil {
				t.Fatal("reload succeeded")
			}
			if got := listView(t, fs, "/"); !slices.Equal(got, []string{"a", "b"}) {
				t.Errorf("root = %v, want the old a and b", got)
			}
			if result := lastReload(t, spec); result.Error != err.Error() {
				t.Errorf("recorded %q, want %q", result.Error, err)
			}
		})
	}
}

func TestReloadViewRecordsSkippedMembersAndClearsAnOldFailure(t *testing.T) {
	fs, spec, file := mountedForReload(t)
	os.WriteFile(file, []byte("[[member"), 0o644)
	if reloadView(fs, spec, macFUSE) == nil {
		t.Fatal("reload succeeded")
	}
	os.WriteFile(file, []byte("[[member]]\npath = \"a\"\n[[member]]\npath = \"gone\"\n"), 0o644)
	if err := reloadView(fs, spec, macFUSE); err != nil {
		t.Fatal(err)
	}
	if got := listView(t, fs, "/"); !slices.Equal(got, []string{"a"}) {
		t.Errorf("root = %v, want a", got)
	}
	result := lastReload(t, spec)
	if result.Error != "" || len(result.Skipped) != 1 || !strings.Contains(result.Skipped[0], `"gone"`) {
		t.Errorf("recorded %+v, want no error and the gone member skipped", result)
	}
}

func reloadRecorded(spec mountSpec) bool {
	_, err := os.Stat(filepath.Join(spec.dataDir, "reload.toml"))
	return err == nil
}

func TestReloaderCheckSkipsUnchangedContents(t *testing.T) {
	fs, spec, file := mountedForReload(t)
	r := &reloader{fs: fs, spec: spec, backend: macFUSE}
	r.check()
	if !reloadRecorded(spec) {
		t.Fatal("the first check did not reload")
	}

	os.Remove(filepath.Join(spec.dataDir, "reload.toml"))
	data, _ := os.ReadFile(file)
	os.WriteFile(file, data, 0o644)
	r.check()
	if reloadRecorded(spec) {
		t.Error("a rewrite with the same contents reloaded")
	}

	os.WriteFile(file, []byte("[[member]]\npath = \"c\"\n"), 0o644)
	r.check()
	if got := listView(t, fs, "/"); !slices.Equal(got, []string{"c"}) {
		t.Errorf("root = %v, want c", got)
	}
}

func TestReloaderCheckReportsADeletedViewFileOnce(t *testing.T) {
	fs, spec, file := mountedForReload(t)
	r := &reloader{fs: fs, spec: spec, backend: macFUSE}
	r.check()
	os.Remove(file)
	r.check()
	if lastReload(t, spec).Error == "" {
		t.Fatal("a deleted view file was not recorded as a failure")
	}
	os.Remove(filepath.Join(spec.dataDir, "reload.toml"))
	r.check()
	if reloadRecorded(spec) {
		t.Error("the same missing file was reported twice")
	}
	if got := listView(t, fs, "/"); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("root = %v, want the old a and b", got)
	}
}

func waitForRoot(t *testing.T, fs *viewFS, want ...string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !slices.Equal(listView(t, fs, "/"), want) {
		if time.Now().After(deadline) {
			t.Fatalf("root = %v, want %v", listView(t, fs, "/"), want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestReloaderPicksUpAWriteAndAReplacedFile(t *testing.T) {
	fs, spec, file := mountedForReload(t)
	r := &reloader{fs: fs, spec: spec, backend: macFUSE}
	if err := r.start(); err != nil {
		t.Fatal(err)
	}
	defer r.stop()

	os.WriteFile(file, []byte("[[member]]\npath = \"c\"\n"), 0o644)
	waitForRoot(t, fs, "c")

	// An editor's save: write a new file and rename it over the old one.
	tmp := file + ".tmp"
	os.WriteFile(tmp, []byte("[[member]]\npath = \"a\"\n[[member]]\npath = \"c\"\n"), 0o644)
	os.Rename(tmp, file)
	waitForRoot(t, fs, "a", "c")
}
