package main

import (
	"bytes"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

// the views in these tests mount at /dev, which half the system holds open
func init() {
	holdersOf = func(string) ([]sessionInfo, error) { return []sessionInfo{}, nil }
}

func holdersAre(t *testing.T, list ...sessionInfo) {
	t.Helper()
	old := holdersOf
	holdersOf = func(string) ([]sessionInfo, error) { return list, nil }
	t.Cleanup(func() { holdersOf = old })
}

func TestMountHoldersFindsAProcessWithAFileOpenInTheMount(t *testing.T) {
	file, err := os.Open("/dev/null")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	list, err := mountHolders("/dev")
	if err != nil {
		t.Fatal(err)
	}

	for _, p := range list {
		if p.PID == os.Getpid() {
			if len(p.Command) == 0 || !strings.HasSuffix(p.Command[0], ".test") {
				t.Errorf("this test's command = %v, want the test binary", p.Command)
			}
			return
		}
	}
	t.Errorf("mountHolders left out this process, %d, among %d", os.Getpid(), len(list))
}

func TestMountHoldersListsNothingForAPathThatIsNotAMountPoint(t *testing.T) {
	list, err := mountHolders(t.TempDir())
	if err != nil || list == nil || len(list) != 0 {
		t.Errorf("mountHolders = %#v, %v, want an empty list", list, err)
	}
}

func TestParseProcArgs(t *testing.T) {
	raw := []byte("\x02\x00\x00\x00/usr/bin/vim\x00\x00\x00vim\x00notes.md\x00HOME=/x\x00")
	if got := parseProcArgs(raw); !reflect.DeepEqual(got, []string{"vim", "notes.md"}) {
		t.Errorf("parseProcArgs = %q", got)
	}

	for _, bad := range []string{"", "\x01\x00", "\x01\x00\x00\x00/bin/x"} {
		if got := parseProcArgs([]byte(bad)); len(got) != 0 {
			t.Errorf("parseProcArgs(%q) = %q, want nothing", bad, got)
		}
	}
}

func TestStatusListsTheHoldersOfAMountedView(t *testing.T) {
	view := mountedViewAtDev(t)
	holdersAre(t, sessionInfo{41, []string{"vim", "."}})

	s, err := statusOf(view)
	if err != nil {
		t.Fatal(err)
	}
	if s.Sessions || len(s.Processes) != 0 {
		t.Errorf("a holder counted as a session: %+v", s)
	}
	if !reflect.DeepEqual(s.Holders, []sessionInfo{{41, []string{"vim", "."}}}) {
		t.Errorf("holders = %+v", s.Holders)
	}

	var out bytes.Buffer
	if err := printStatus(&out, []string{view}, false); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 || lines[1] != "  holders" || lines[2] != "    41  vim ." {
		t.Errorf("status text = %q", out.String())
	}
}

func TestAFailedUnmountNamesTheHoldersAndExitsWithInUse(t *testing.T) {
	view := mountedViewAtDev(t)
	holdersAre(t, sessionInfo{41, []string{"vim", "."}}, sessionInfo{52, []string{"zsh"}})
	fake := fakeOps{unmountErr: errors.New("Resource busy")}

	err := unmountView(view, fake.ops())
	if exitCode(err) != exitInUse {
		t.Fatalf("unmountView = %v with exit code %d, want %d", err, exitCode(err), exitInUse)
	}
	for _, want := range []string{"41 (vim .)", "52 (zsh)", "Resource busy"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("unmountView = %q, want it to mention %q", err, want)
		}
	}
}
