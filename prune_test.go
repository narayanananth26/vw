package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// mountedOnce returns a view file and its data folder as a mount leaves them: an owner record and
// an empty root.
func mountedOnce(t *testing.T, content string) (file, data string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	file = writeViewFile(t, t.TempDir(), "x.view", content)
	v, err := openView(file)
	if err != nil {
		t.Fatal(err)
	}
	if data, err = viewDataDir(v); err != nil {
		t.Fatal(err)
	}
	if err := recordOwner(data, v); err != nil {
		t.Fatal(err)
	}
	makeDirs(t, data, "root", "sessions")
	return file, data
}

func prune(t *testing.T, dry, force bool) string {
	t.Helper()
	var out bytes.Buffer
	results, err := pruneData(dry, force)
	if err != nil {
		t.Fatal(err)
	}
	if err := printPruned(&out, results, false); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestPruneRemovesDataWhoseViewFileIsGone(t *testing.T) {
	file, data := mountedOnce(t, "")
	os.Remove(file)
	if out := prune(t, false, false); out != "removed "+data+"\n" {
		t.Errorf("prune printed %q", out)
	}
	if exists(data) {
		t.Error("prune left the data of a view whose file is gone")
	}
}

func TestPruneLeavesDataWhoseViewFileExistsWithoutAWord(t *testing.T) {
	_, data := mountedOnce(t, "")
	if out := prune(t, false, true); out != "" {
		t.Errorf("prune printed %q, want nothing", out)
	}
	if !exists(filepath.Join(data, "root")) {
		t.Error("prune removed the data of a view that still has its file")
	}
}

func TestPruneKeepsFilesCreatedAtTheViewRootUnlessForced(t *testing.T) {
	file, data := mountedOnce(t, "")
	os.Remove(file)
	note := filepath.Join(data, "root", "notes.md")
	if err := os.WriteFile(note, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := prune(t, false, false); !strings.HasPrefix(out, "kept "+data+": ") || !strings.Contains(out, "--force") {
		t.Errorf("prune printed %q, want it to keep the folder and name --force", out)
	}
	if !exists(note) {
		t.Fatal("prune removed a file created at the view root")
	}
	if out := prune(t, false, true); out != "removed "+data+"\n" {
		t.Errorf("forced prune printed %q", out)
	}
	if exists(data) {
		t.Error("a forced prune left the data")
	}
}

func TestPruneDryRunRemovesNothing(t *testing.T) {
	file, data := mountedOnce(t, "")
	os.Remove(file)
	if out := prune(t, true, false); out != "would remove "+data+"\n" {
		t.Errorf("prune printed %q", out)
	}
	if !exists(data) {
		t.Error("a dry run removed the data")
	}
}

func TestPruneKeepsDataThatIsStillMounted(t *testing.T) {
	file, data := mountedOnce(t, "mount = \"/dev\"\n")
	os.Remove(file)
	if out := prune(t, false, true); out != "kept "+data+": still mounted at /dev\n" {
		t.Errorf("prune printed %q", out)
	}
	if !exists(data) {
		t.Error("prune removed the data of a mounted view")
	}
}

func TestPruneKeepsDataAnotherCommandHasLocked(t *testing.T) {
	file, data := mountedOnce(t, "")
	os.Remove(file)
	lock, err := lockExclusive(filepath.Join(data, "start.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if out := prune(t, false, true); out != "kept "+data+": busy\n" {
		t.Errorf("prune printed %q", out)
	}
	if !exists(data) {
		t.Error("prune removed data that another command holds")
	}
}

func TestPruneFindsACentralViewWithoutARecord(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	file, err := newView("surfaces", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	v, err := openView("surfaces")
	if err != nil {
		t.Fatal(err)
	}
	data, err := viewDataDir(v)
	if err != nil {
		t.Fatal(err)
	}
	makeDirs(t, data, "root")
	if out := prune(t, false, false); out != "" || !exists(data) {
		t.Errorf("prune printed %q, data kept = %v, want a live central view left alone", out, exists(data))
	}
	os.Remove(file)
	if out := prune(t, false, false); out != "removed "+data+"\n" || exists(data) {
		t.Errorf("prune printed %q, data kept = %v, want the data removed", out, exists(data))
	}
}

func TestPruneKeepsDataItCannotTieToAView(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := filepath.Join(home, ".local", "share", "vw", "views")
	makeDirs(t, root, "scratchpad/root", "old-0a1b2c3d/root", "locks-7d407ed5")
	out := prune(t, false, true)
	for _, name := range []string{"scratchpad", "old-0a1b2c3d", "locks-7d407ed5"} {
		if !strings.Contains(out, "kept "+filepath.Join(root, name)+": no record of its view") {
			t.Errorf("prune printed %q, want %s kept", out, name)
		}
		if !exists(filepath.Join(root, name)) {
			t.Errorf("prune removed %s", name)
		}
	}
}

func TestPruneDistrustsARecordThatNamesAnotherFolder(t *testing.T) {
	file, data := mountedOnce(t, "")
	os.Remove(file)
	moved := filepath.Join(filepath.Dir(data), "moved-by-hand")
	if err := os.Rename(data, moved); err != nil {
		t.Fatal(err)
	}
	if out := prune(t, false, true); !strings.Contains(out, "kept "+moved+": no record of its view") {
		t.Errorf("prune printed %q", out)
	}
	if !exists(moved) {
		t.Error("prune removed a folder whose record names another one")
	}
}

func TestPruneDoesNothingWithoutADataFolder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if out := prune(t, false, false); out != "" {
		t.Errorf("prune printed %q, want nothing", out)
	}
}
