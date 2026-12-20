package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"vw/core"
)

func existsOnly(paths ...string) func(string) bool {
	return func(p string) bool { return slices.Contains(paths, p) }
}

func TestDetectBackendFollowsCgofuseOrder(t *testing.T) {
	cases := []struct {
		name   string
		exists func(string) bool
		want   backend
	}{
		{"macFUSE", existsOnly("/usr/local/lib/libfuse.2.dylib"), macFUSE},
		{"old OSXFUSE", existsOnly("/usr/local/lib/libosxfuse.2.dylib"), macFUSE},
		{"FUSE-T", existsOnly("/usr/local/lib/libfuse-t.dylib"), fuseT},
		{"macFUSE and FUSE-T", existsOnly("/usr/local/lib/libfuse.2.dylib", "/usr/local/lib/libfuse-t.dylib"), macFUSE},
		{"old OSXFUSE and FUSE-T", existsOnly("/usr/local/lib/libosxfuse.2.dylib", "/usr/local/lib/libfuse-t.dylib"), macFUSE},
		{"none", existsOnly(), noBackend},
	}
	for _, c := range cases {
		if got := detectBackend(c.exists); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDefaultFuseOptsAllowRootOnlyOnMacFUSE(t *testing.T) {
	if got := defaultFuseOpts(macFUSE); !slices.Equal(got, []string{"-o", "allow_root"}) {
		t.Errorf("macFUSE: got %v, want [-o allow_root]", got)
	}
	for _, b := range []backend{fuseT, noBackend} {
		if got := defaultFuseOpts(b); got != nil {
			t.Errorf("backend %v: got %v, want none", b, got)
		}
	}
}

func TestFileExists(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "lib.dylib")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !fileExists(file) {
		t.Errorf("%s: got missing, want present", file)
	}
	if fileExists(filepath.Join(dir, "missing.dylib")) {
		t.Error("missing file: got present, want missing")
	}
}

func TestBackendLibsMatchCgofuse(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/winfsp/cgofuse").Output()
	if err != nil {
		t.Skip("go list:", err)
	}
	src, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(out)), "fuse", "host_cgo.go"))
	if err != nil {
		t.Fatal(err)
	}
	last := -1
	for _, lib := range backendLibs {
		i := strings.Index(string(src), `dlopen("`+lib.path+`"`)
		if i < 0 {
			t.Fatalf("cgofuse no longer loads %s; update backendLibs", lib.path)
		}
		if i < last {
			t.Fatalf("cgofuse loads %s earlier than backendLibs says; update backendLibs", lib.path)
		}
		last = i
	}
}

func TestSidecarsOffOnlyOnMacFUSE(t *testing.T) {
	for _, tc := range []struct {
		b    backend
		want bool
	}{{macFUSE, false}, {fuseT, true}, {noBackend, true}} {
		view, err := core.New([]core.Member{{Name: "gw", Path: t.TempDir()}}, sidecarOpts(tc.b, t.TempDir())...)
		if err != nil {
			t.Fatal(err)
		}
		if got := view.IsSidecar("/gw/._f"); got != tc.want {
			t.Errorf("backend %v: IsSidecar = %v, want %v", tc.b, got, tc.want)
		}
	}
}
