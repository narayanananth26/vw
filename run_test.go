package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func mountedViewAtDev(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	return writeViewFile(t, t.TempDir(), "x.view", "mount = \"/dev\"\n")
}

func TestRunViewReturnsTheCommandExitStatus(t *testing.T) {
	view := mountedViewAtDev(t)
	for _, want := range []int{0, 3} {
		got, err := runView(view, []string{"sh", "-c", "exit " + string(rune('0'+want))})
		if err != nil || got != want {
			t.Errorf("runView exit %d = %d, %v", want, got, err)
		}
	}
}

func TestRunViewStartsInTheMount(t *testing.T) {
	view := mountedViewAtDev(t)
	got, err := runView(view, []string{"sh", "-c", `test "$(pwd -P)" = /dev`})
	if err != nil || got != 0 {
		t.Errorf("runView = %d, %v, want the command to start in /dev", got, err)
	}
}

func TestRunViewExportsTheViewNameAndRoot(t *testing.T) {
	view := mountedViewAtDev(t)
	t.Setenv("VW_VIEW", "outer")
	t.Setenv("VW_ROOT", "/outer")
	got, err := runView(view, []string{"sh", "-c", `test "$VW_VIEW" = x && test "$VW_ROOT" = /dev`})
	if err != nil || got != 0 {
		t.Errorf("runView = %d, %v, want VW_VIEW=x and VW_ROOT=/dev in the command's environment", got, err)
	}
}

func TestRunViewKeepsTheCallersEnvironment(t *testing.T) {
	view := mountedViewAtDev(t)
	t.Setenv("VW_TEST_KEPT", "yes")
	got, err := runView(view, []string{"sh", "-c", `test "$VW_TEST_KEPT" = yes`})
	if err != nil || got != 0 {
		t.Errorf("runView = %d, %v, want the caller's variables passed on", got, err)
	}
}

func TestViewEnvCleansTheMountPath(t *testing.T) {
	got := viewEnv(&view{Name: "web", Mount: "/views//web/"})
	want := []string{"VW_VIEW=web", "VW_ROOT=/views/web"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("viewEnv = %v, want %v", got, want)
	}
}

func TestRunViewReportsASignalledCommandAs128PlusTheSignal(t *testing.T) {
	view := mountedViewAtDev(t)
	got, err := runView(view, []string{"sh", "-c", "kill -TERM $$"})
	if err != nil || got != 128+15 {
		t.Errorf("runView = %d, %v, want 143", got, err)
	}
}

func TestRunViewFailsOnACommandThatCannotStart(t *testing.T) {
	view := mountedViewAtDev(t)
	if _, err := runView(view, []string{"vw-no-such-command"}); err == nil {
		t.Error("runView succeeded, want an error")
	}
}

func TestRunViewLeavesTheSessionWhenTheCommandEnds(t *testing.T) {
	view := mountedViewAtDev(t)
	if _, err := runView(view, []string{"true"}); err != nil {
		t.Fatal(err)
	}
	v, err := openView(view)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := viewDataDir(v)
	if err != nil {
		t.Fatal(err)
	}
	s := mustJoin(t, filepath.Join(dir, "session.lock"))
	defer s.close()
	if !mustLeave(t, s) {
		t.Error("a finished run still holds its session")
	}
}

type fakeOps struct {
	mounts, unmounts []string
	mountErr         error
	unmountErr       error
}

func (self *fakeOps) ops() mountOps {
	return mountOps{
		mount: func(v *view) error {
			self.mounts = append(self.mounts, v.Mount)
			if self.mountErr != nil {
				return self.mountErr
			}
			return os.MkdirAll(v.Mount, 0o755)
		},
		unmount: func(path string) error {
			self.unmounts = append(self.unmounts, path)
			return self.unmountErr
		},
	}
}

func unmountedView(t *testing.T) (string, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	mount := filepath.Join(dir, "mnt")
	return writeViewFile(t, dir, "idle.view", "mount = \""+mount+"\"\n"), mount
}

func startedMarker(t *testing.T, view string) string {
	t.Helper()
	v, err := openView(view)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := viewDataDir(v)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "started")
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestRunViewMountsAnUnmountedViewAndUnmountsItAfterwards(t *testing.T) {
	view, mount := unmountedView(t)
	var fake fakeOps
	var warn bytes.Buffer
	got, err := runViewWith(view, []string{"sh", "-c", "exit 4"}, fake.ops(), &warn)
	if err != nil || got != 4 {
		t.Fatalf("runViewWith = %d, %v, want 4", got, err)
	}
	if len(fake.mounts) != 1 || fake.mounts[0] != mount || len(fake.unmounts) != 1 || fake.unmounts[0] != mount {
		t.Errorf("mounts = %v, unmounts = %v, want one of each at %s", fake.mounts, fake.unmounts, mount)
	}
	if exists(startedMarker(t, view)) || warn.Len() != 0 {
		t.Errorf("marker left behind or warning %q", warn.String())
	}
}

func TestRunViewLeavesAViewItDidNotMount(t *testing.T) {
	view := mountedViewAtDev(t)
	var fake fakeOps
	if _, err := runViewWith(view, []string{"true"}, fake.ops(), &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	if len(fake.mounts) != 0 || len(fake.unmounts) != 0 {
		t.Errorf("mounts = %v, unmounts = %v, want none", fake.mounts, fake.unmounts)
	}
}

func TestRunViewDoesNotRunWhenTheMountFails(t *testing.T) {
	view, _ := unmountedView(t)
	fake := fakeOps{mountErr: errors.New("boom")}
	got, err := runViewWith(view, []string{"sh", "-c", "exit 9"}, fake.ops(), &bytes.Buffer{})
	if err == nil || got != 0 {
		t.Errorf("runViewWith = %d, %v, want an error and no command", got, err)
	}
	if exists(startedMarker(t, view)) {
		t.Error("a failed mount left a started marker")
	}
	v, _ := openView(view)
	dir, _ := viewDataDir(v)
	s := mustJoin(t, filepath.Join(dir, "session.lock"))
	defer s.close()
	if !mustLeave(t, s) {
		t.Error("a failed mount left a session behind")
	}
}

func TestOnlyTheLastSessionUnmountsAViewRunStarted(t *testing.T) {
	view := mountedViewAtDev(t)
	marker := startedMarker(t, view)
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	v, _ := openView(view)
	dir, _ := viewDataDir(v)
	var fake fakeOps
	ops := fake.ops()
	a, err := startSession(v, dir, ops, []string{"sh"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := startSession(v, dir, ops, []string{"sh"})
	if err != nil {
		t.Fatal(err)
	}
	endSession(v, dir, a, ops, &bytes.Buffer{})
	if len(fake.unmounts) != 0 {
		t.Fatal("unmounted while a session was still running")
	}
	endSession(v, dir, b, ops, &bytes.Buffer{})
	if len(fake.unmounts) != 1 || exists(marker) {
		t.Errorf("unmounts = %v, marker present = %v, want one unmount and no marker", fake.unmounts, exists(marker))
	}
}

func TestASessionRecordsItsCommandUntilItEnds(t *testing.T) {
	view := mountedViewAtDev(t)
	v, _ := openView(view)
	dir, _ := viewDataDir(v)
	var fake fakeOps
	ops := fake.ops()
	argv := []string{"nvim", "."}
	sess, err := startSession(v, dir, ops, argv)
	if err != nil {
		t.Fatal(err)
	}
	want := []sessionInfo{{os.Getpid(), argv}}
	if got, err := activeSessions(dir); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("running: activeSessions = %v, %v, want %v", got, err, want)
	}
	endSession(v, dir, sess, ops, &bytes.Buffer{})
	if got, err := activeSessions(dir); err != nil || len(got) != 0 {
		t.Errorf("ended: activeSessions = %v, %v, want none", got, err)
	}
}

func TestRunViewKeepsTheExitStatusWhenUnmountFails(t *testing.T) {
	view, mount := unmountedView(t)
	fake := fakeOps{unmountErr: errors.New("Resource busy")}
	var warn bytes.Buffer
	got, err := runViewWith(view, []string{"sh", "-c", "exit 4"}, fake.ops(), &warn)
	if err != nil || got != 4 {
		t.Fatalf("runViewWith = %d, %v, want 4", got, err)
	}
	if !strings.Contains(warn.String(), mount) || !strings.Contains(warn.String(), "Resource busy") {
		t.Errorf("warning = %q, want the mount point and the reason", warn.String())
	}
	if !exists(startedMarker(t, view)) {
		t.Error("marker removed although the view is still mounted")
	}
}

func TestUnmountViewUnmountsAMountedViewAndClearsTheMarker(t *testing.T) {
	view := mountedViewAtDev(t)
	marker := startedMarker(t, view)
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var fake fakeOps
	if err := unmountView(view, fake.ops()); err != nil {
		t.Fatal(err)
	}
	if len(fake.unmounts) != 1 || fake.unmounts[0] != "/dev" || exists(marker) {
		t.Errorf("unmounts = %v, marker present = %v, want one unmount of /dev and no marker", fake.unmounts, exists(marker))
	}
}

func TestUnmountViewSucceedsQuietlyWhenNotMounted(t *testing.T) {
	view, _ := unmountedView(t)
	var fake fakeOps
	if err := unmountView(view, fake.ops()); err != nil || len(fake.unmounts) != 0 {
		t.Errorf("unmountView = %v, unmounts = %v, want no error and no unmount", err, fake.unmounts)
	}
}

func TestUnmountViewRefusesWhileASessionIsActive(t *testing.T) {
	view := mountedViewAtDev(t)
	v, _ := openView(view)
	dir, _ := viewDataDir(v)
	s := mustJoin(t, filepath.Join(dir, "session.lock"))
	defer s.close()
	var fake fakeOps
	if err := unmountView(view, fake.ops()); err == nil || len(fake.unmounts) != 0 {
		t.Errorf("unmountView = %v, unmounts = %v, want an error and no unmount", err, fake.unmounts)
	}
}

func TestUnmountViewReportsAFailedUnmountAndKeepsTheMarker(t *testing.T) {
	view := mountedViewAtDev(t)
	marker := startedMarker(t, view)
	os.MkdirAll(filepath.Dir(marker), 0o755)
	os.WriteFile(marker, nil, 0o644)
	fake := fakeOps{unmountErr: errors.New("Resource busy")}
	if err := unmountView(view, fake.ops()); err == nil || !exists(marker) {
		t.Errorf("unmountView = %v, marker present = %v, want an error and the marker kept", err, exists(marker))
	}
}

func TestMountDetachedMountsAnUnmountedViewWithoutAMarker(t *testing.T) {
	view, mount := unmountedView(t)
	var fake fakeOps
	if err := mountDetached(view, fake.ops()); err != nil {
		t.Fatal(err)
	}
	if len(fake.mounts) != 1 || fake.mounts[0] != mount || len(fake.unmounts) != 0 {
		t.Errorf("mounts = %v, unmounts = %v, want one mount at %s", fake.mounts, fake.unmounts, mount)
	}
	if exists(startedMarker(t, view)) {
		t.Error("a detached mount left a started marker, so the next run would unmount it")
	}
}

func TestMountDetachedKeepsAViewARunStarted(t *testing.T) {
	view := mountedViewAtDev(t)
	marker := startedMarker(t, view)
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var fake fakeOps
	if err := mountDetached(view, fake.ops()); err != nil {
		t.Fatal(err)
	}
	if len(fake.mounts) != 0 || exists(marker) {
		t.Errorf("mounts = %v, marker present = %v, want no mount and no marker", fake.mounts, exists(marker))
	}
}

func TestMountDetachedClearsAStaleMarkerWhenItMounts(t *testing.T) {
	view, _ := unmountedView(t)
	marker := startedMarker(t, view)
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var fake fakeOps
	if err := mountDetached(view, fake.ops()); err != nil {
		t.Fatal(err)
	}
	if len(fake.mounts) != 1 || exists(marker) {
		t.Errorf("mounts = %v, marker present = %v, want one mount and no marker", fake.mounts, exists(marker))
	}
}

func TestARunLeavesADetachedMountUp(t *testing.T) {
	view := mountedViewAtDev(t)
	var fake fakeOps
	if err := mountDetached(view, fake.ops()); err != nil {
		t.Fatal(err)
	}
	var warn bytes.Buffer
	if _, err := runViewWith(view, []string{"true"}, fake.ops(), &warn); err != nil {
		t.Fatal(err)
	}
	if len(fake.unmounts) != 0 || warn.Len() != 0 {
		t.Errorf("unmounts = %v, warning %q, want the view left mounted", fake.unmounts, warn.String())
	}
}

func TestMountDetachedReportsAFailedMount(t *testing.T) {
	view, _ := unmountedView(t)
	fake := fakeOps{mountErr: errors.New("boom")}
	if err := mountDetached(view, fake.ops()); err == nil {
		t.Error("mountDetached succeeded, want the mount error")
	}
}

func TestMountDetachedFailsOnAMissingView(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var fake fakeOps
	if err := mountDetached(filepath.Join(t.TempDir(), "gone.view"), fake.ops()); err == nil || len(fake.mounts) != 0 {
		t.Errorf("mountDetached = %v, mounts = %v, want an error and no mount", err, fake.mounts)
	}
}
