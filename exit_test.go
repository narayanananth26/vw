package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExitCodeIsOneForAnOrdinaryError(t *testing.T) {
	if got := exitCode(errors.New("boom")); got != 1 {
		t.Errorf("exitCode = %d, want 1", got)
	}
}

func TestAMissingViewExitsWithNoViewInEveryCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	gone := filepath.Join(t.TempDir(), "gone.view")
	var fake fakeOps
	var out bytes.Buffer

	calls := map[string]func() error{
		"open":    func() error { _, err := openView(gone); return err },
		"list":    func() error { return listMembers(&out, gone, true) },
		"status":  func() error { return printStatus(&out, []string{gone}, false) },
		"delete":  func() error { _, err := deleteView(gone); return err },
		"rename":  func() error { return renameView(gone, filepath.Join(filepath.Dir(gone), "other.view")) },
		"unmount": func() error { return unmountView(gone, fake.ops()) },
		"detach":  func() error { return mountDetached(gone, fake.ops()) },
		"run":     func() error { _, err := runViewWith(gone, []string{"true"}, fake.ops(), &out); return err },
		"add":     func() error { return addMember(gone, t.TempDir(), "", false, &out) },
		"set":     func() error { return setMembers(gone, pathMembers(t.TempDir()), &out) },
		"rm":      func() error { return removeMember(gone, "x", &out) },
		"edit":    func() error { return editView(gone, []string{"true"}, &out) },
	}

	for name, call := range calls {
		err := call()
		if got := exitCode(err); got != exitNoView {
			t.Errorf("%s: exit code = %d (%v), want %d", name, got, err, exitNoView)
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: %v is no longer a not-exist error", name, err)
		}
	}
}

func TestAViewThatDoesNotParseExitsWithOne(t *testing.T) {
	path := writeViewFile(t, t.TempDir(), "bad.view", "mount = \n")
	_, err := openView(path)
	if err == nil || exitCode(err) != 1 {
		t.Errorf("openView = %v with exit code %d, want an error and 1", err, exitCode(err))
	}
}

func TestAMissingMemberPathExitsWithOne(t *testing.T) {
	view, _ := unmountedView(t)
	err := addMember(view, filepath.Join(t.TempDir(), "nope"), "", false, &bytes.Buffer{})
	if err == nil || exitCode(err) != 1 {
		t.Errorf("addMember = %v with exit code %d, want an error and 1", err, exitCode(err))
	}
}

func TestDeleteAndRenameOfAMountedViewExitWithInUse(t *testing.T) {
	view := mountedViewAtDev(t)
	if _, err := deleteView(view); exitCode(err) != exitInUse {
		t.Errorf("deleteView = %v with exit code %d, want %d", err, exitCode(err), exitInUse)
	}

	err := renameView(view, filepath.Join(filepath.Dir(view), "other.view"))
	if exitCode(err) != exitInUse {
		t.Errorf("renameView = %v with exit code %d, want %d", err, exitCode(err), exitInUse)
	}
}

func TestUnmountWhileASessionIsActiveExitsWithInUse(t *testing.T) {
	view := mountedViewAtDev(t)
	v, _ := openView(view)
	dir, _ := viewDataDir(v)
	s := mustJoin(t, filepath.Join(dir, "session.lock"))
	defer s.close()

	var fake fakeOps
	if err := unmountView(view, fake.ops()); exitCode(err) != exitInUse {
		t.Errorf("unmountView = %v with exit code %d, want %d", err, exitCode(err), exitInUse)
	}
}

func TestAFailedUnmountExitsWithOne(t *testing.T) {
	view := mountedViewAtDev(t)
	fake := fakeOps{unmountErr: errors.New("busy")}
	if err := unmountView(view, fake.ops()); err == nil || exitCode(err) != 1 {
		t.Errorf("unmountView = %v with exit code %d, want an error and 1", err, exitCode(err))
	}
}

func TestAFailedMountExitsWithMountFailed(t *testing.T) {
	view, _ := unmountedView(t)
	fake := fakeOps{mountErr: errors.New("boom")}

	err := mountDetached(view, fake.ops())
	if exitCode(err) != exitMountFailed || !strings.Contains(err.Error(), "boom") {
		t.Errorf("mountDetached = %v with exit code %d, want boom and %d", err, exitCode(err), exitMountFailed)
	}

	_, err = runViewWith(view, []string{"true"}, fake.ops(), &bytes.Buffer{})
	if exitCode(err) != exitMountFailed {
		t.Errorf("runViewWith = %v with exit code %d, want %d", err, exitCode(err), exitMountFailed)
	}
}

func TestJSONFlagIsTakenFromAnyPosition(t *testing.T) {
	cases := []struct {
		args []string
		rest string
		json bool
	}{
		{[]string{"a", "b"}, "a b", false},
		{[]string{"--json", "a"}, "a", true},
		{[]string{"a", "--json"}, "a", true},
		{[]string{"a", "-j", "b"}, "a b", true},
		{[]string{"-j"}, "", true},
		{nil, "", false},
	}

	for _, c := range cases {
		rest, asJSON := jsonFlag("test", c.args)
		if strings.Join(rest, " ") != c.rest || asJSON != c.json {
			t.Errorf("jsonFlag(%v) = %v, %v, want %q, %v", c.args, rest, asJSON, c.rest, c.json)
		}
	}
}

func TestBackendNames(t *testing.T) {
	for b, want := range map[backend]string{macFUSE: "macfuse", fuseT: "fuse-t", noBackend: "none"} {
		if got := b.String(); got != want {
			t.Errorf("backend %d prints as %q, want %q", b, got, want)
		}
	}
}

func TestPrintVersion(t *testing.T) {
	var out bytes.Buffer
	if err := printVersion(&out, "v1.2.3", macFUSE, false); err != nil {
		t.Fatal(err)
	}
	if out.String() != "vw v1.2.3\nbackend macfuse\n" {
		t.Errorf("printVersion printed %q", out.String())
	}

	out.Reset()
	if err := printVersion(&out, "v1.2.3", fuseT, true); err != nil {
		t.Fatal(err)
	}
	var got struct{ Version, Backend string }
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Version != "v1.2.3" || got.Backend != "fuse-t" {
		t.Errorf("printVersion json = %+v", got)
	}
}

func TestBuildVersionIsNeverEmpty(t *testing.T) {
	if got := buildVersion(); got == "" || got == "(devel)" {
		t.Errorf("buildVersion = %q", got)
	}
}

func TestListMembersJSONGivesTheFiltersOfTheViewAndOfEachMember(t *testing.T) {
	dir := t.TempDir()
	makeDirs(t, dir, "a", "b")
	path := writeViewFile(t, dir, "x.view", "mount = \"/mnt/x\"\n"+
		"include = [\"*.go\"]\n"+
		"[[member]]\npath = \"a\"\nexclude = [\"vendor\"]\n"+
		"[[member]]\npath = \"b\"\n")

	var out bytes.Buffer
	if err := listMembers(&out, path, true); err != nil {
		t.Fatal(err)
	}

	var got struct {
		Include, Exclude []string
		Members          []struct{ Include, Exclude []string }
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}

	if strings.Join(got.Include, ",") != "*.go" || len(got.Exclude) != 0 {
		t.Errorf("view filters = %v, %v", got.Include, got.Exclude)
	}
	if len(got.Members) != 2 {
		t.Fatalf("members = %+v", got.Members)
	}
	if m := got.Members[0]; len(m.Include) != 0 || strings.Join(m.Exclude, ",") != "vendor" {
		t.Errorf("first member filters = %v, %v", m.Include, m.Exclude)
	}
	if m := got.Members[1]; len(m.Include) != 0 || len(m.Exclude) != 0 {
		t.Errorf("second member filters = %v, %v", m.Include, m.Exclude)
	}
	if strings.Contains(out.String(), "null") {
		t.Errorf("an unset filter printed as null:\n%s", out.String())
	}
}

func TestPrintDeletedJSONGivesTheScratchPath(t *testing.T) {
	var out, notice bytes.Buffer
	if err := printDeleted(&out, &notice, "/views/x.scratch", true); err != nil {
		t.Fatal(err)
	}
	var got struct{ Scratch string }
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Scratch != "/views/x.scratch" || notice.Len() != 0 {
		t.Errorf("printDeleted json = %+v, notice = %q", got, notice.String())
	}
}

func TestPrintDeletedTextSaysWhereTheFilesWentOnlyWhenThereWereAny(t *testing.T) {
	var out, notice bytes.Buffer
	if err := printDeleted(&out, &notice, "", false); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 || notice.Len() != 0 {
		t.Errorf("printDeleted printed %q and %q for nothing kept", out.String(), notice.String())
	}

	if err := printDeleted(&out, &notice, "/views/x.scratch", false); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 || !strings.Contains(notice.String(), "/views/x.scratch") {
		t.Errorf("printDeleted printed %q and %q", out.String(), notice.String())
	}
}

func TestPrintPrunedText(t *testing.T) {
	var out bytes.Buffer
	results := []pruneResult{{"/d/a", "removed", ""}, {"/d/b", "would remove", ""}, {"/d/c", "kept", "busy"}}
	if err := printPruned(&out, results, false); err != nil {
		t.Fatal(err)
	}
	if want := "removed /d/a\nwould remove /d/b\nkept /d/c: busy\n"; out.String() != want {
		t.Errorf("printPruned printed %q, want %q", out.String(), want)
	}
}

func TestPrintPrunedJSON(t *testing.T) {
	var out bytes.Buffer
	if err := printPruned(&out, []pruneResult{{"/d/c", "kept", "busy"}}, true); err != nil {
		t.Fatal(err)
	}
	var got []struct{ Dir, Action, Reason string }
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Dir != "/d/c" || got[0].Action != "kept" || got[0].Reason != "busy" {
		t.Errorf("printPruned json = %+v", got)
	}
}

func TestPruneWithNothingToDoPrintsAnEmptyJSONList(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	results, err := pruneData(false, false)
	if err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := printPruned(&out, results, true); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out.String()) != "[]" {
		t.Errorf("printPruned printed %q, want []", out.String())
	}
}
