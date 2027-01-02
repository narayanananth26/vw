package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"vw/core"
)

func TestListViewsShowsCentralViewNames(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	dir := filepath.Join(config, "vw", "views")
	if err := os.MkdirAll(filepath.Join(dir, "sub.toml"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"surfaces.toml", "api.toml", "notes.txt"} {
		writeViewFile(t, dir, name, "")
	}
	var out bytes.Buffer
	if err := listViews(&out, false); err != nil {
		t.Fatal(err)
	}
	if want := "api\nsurfaces\n"; out.String() != want {
		t.Errorf("listViews = %q, want %q", out.String(), want)
	}
}

func TestListViewsWithoutAConfigDirectory(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var out bytes.Buffer
	if err := listViews(&out, false); err != nil || out.Len() != 0 {
		t.Errorf("listViews = %q, %v, want no output and no error", out.String(), err)
	}
}

func TestListMembersMarksReadOnlyAndMissing(t *testing.T) {
	dir := t.TempDir()
	path := writeViewFile(t, dir, "x.view", "mount = \"/mnt/x\"\n"+
		"[[member]]\npath = \""+dir+"\"\nas = \"here\"\nro = true\n"+
		"[[member]]\npath = \""+filepath.Join(dir, "gone")+"\"\n")
	var out bytes.Buffer
	if err := listMembers(&out, path, false); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != 3 || lines[0] != "mount /mnt/x" {
		t.Fatalf("output = %q", out.String())
	}
	if f := strings.Fields(lines[1]); len(f) != 3 || f[0] != "here" || f[2] != "ro" {
		t.Errorf("first member line = %q", lines[1])
	}
	if f := strings.Fields(lines[2]); len(f) != 3 || f[0] != "gone" || f[2] != "missing" {
		t.Errorf("second member line = %q", lines[2])
	}
}

func TestListViewsJSONGivesNamesAndFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	var out bytes.Buffer
	if err := listViews(&out, true); err != nil || strings.TrimSpace(out.String()) != "[]" {
		t.Fatalf("empty listViews = %q, %v, want []", out.String(), err)
	}
	views := filepath.Join(home, "vw", "views")
	if err := os.MkdirAll(views, 0o755); err != nil {
		t.Fatal(err)
	}
	writeViewFile(t, views, "b.toml", "")
	out.Reset()
	if err := listViews(&out, true); err != nil {
		t.Fatal(err)
	}
	var got []struct{ Name, File string }
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(views, "b.toml")
	if len(got) != 1 || got[0].Name != "b" || got[0].File != want {
		t.Errorf("listViews json = %+v, want b at %s", got, want)
	}
}

func TestListMembersJSONMarksReadOnlyAndMissing(t *testing.T) {
	dir := t.TempDir()
	path := writeViewFile(t, dir, "x.view", "mount = \"/mnt/x\"\n"+
		"[[member]]\npath = \""+dir+"\"\nas = \"here\"\nro = true\n"+
		"[[member]]\npath = \""+filepath.Join(dir, "gone")+"\"\n")
	var out bytes.Buffer
	if err := listMembers(&out, path, true); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Mount   string
		Members []struct {
			Name, Path  string
			Ro, Missing bool
		}
	}
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Mount != "/mnt/x" || len(got.Members) != 2 {
		t.Fatalf("listMembers json = %+v", got)
	}
	if m := got.Members[0]; m.Name != "here" || m.Path != dir || !m.Ro || m.Missing {
		t.Errorf("first member = %+v", m)
	}
	if m := got.Members[1]; m.Name != "gone" || m.Ro || !m.Missing {
		t.Errorf("second member = %+v", m)
	}
}

func TestEditViewWarnsWhenAMountedViewKeepsItsOldMembers(t *testing.T) {
	dir := t.TempDir()
	mounted := writeViewFile(t, dir, "mounted.view", "mount = \"/dev\"\n")
	idle := writeViewFile(t, dir, "idle.view", "mount = \""+filepath.Join(dir, "idle")+"\"\n")
	tests := []struct {
		path string
		want string
	}{
		{mounted, "vw: warning: " + mounted + " keeps its old members: no usable members\n"},
		{idle, ""},
	}
	for _, tt := range tests {
		var notice bytes.Buffer
		if err := editView(tt.path, []string{"true"}, &notice); err != nil {
			t.Fatal(err)
		}
		if notice.String() != tt.want {
			t.Errorf("editView(%q) notice = %q, want %q", tt.path, notice.String(), tt.want)
		}
	}
}

func TestEditViewRefusesAMissingViewAndAFailingEditor(t *testing.T) {
	dir := t.TempDir()
	if err := editView(filepath.Join(dir, "gone.view"), []string{"true"}, io.Discard); err == nil {
		t.Error("a missing view file was opened")
	}
	path := writeViewFile(t, dir, "x.view", "")
	if err := editView(path, []string{"false"}, io.Discard); err == nil {
		t.Error("a failing editor was reported as success")
	}
}

func pathMembers(paths ...string) []core.Member {
	var members []core.Member
	for _, p := range paths {
		members = append(members, core.Member{Name: filepath.Base(p), Path: p})
	}
	return members
}

func TestNewViewWritesACentralViewWithAbsolutePaths(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	repo := t.TempDir()
	t.Chdir(t.TempDir())
	makeDirs(t, ".", "relative/dir")
	path, err := newView("surfaces", pathMembers(repo, "relative/dir"), "")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(config, "vw", "views", "surfaces.toml"); path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	v, err := loadViewFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cwd, _ := os.Getwd()
	if len(v.Members) != 2 || v.Members[0].Path != repo || v.Members[1].Path != filepath.Join(cwd, "relative/dir") {
		t.Errorf("members = %+v", v.Members)
	}
}

func TestNewViewWritesALocalViewWithRelativePaths(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repos", "api")
	makeDirs(t, dir, "repos/api")
	path, err := newView(filepath.Join(dir, "team.view"), pathMembers(repo), "")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "path = 'repos/api'") {
		t.Errorf("file = %q, want a path relative to the view file", data)
	}
	v, err := loadViewFile(path)
	if err != nil || v.Members[0].Path != repo {
		t.Errorf("members = %+v, %v, want %q", v.Members, err, repo)
	}
}

func TestNewViewRecordsNamesModesAndMount(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	repo, mount := t.TempDir(), t.TempDir()
	path, err := newView("surfaces", []core.Member{{Name: "backend", Path: repo, ReadOnly: true}}, mount)
	if err != nil {
		t.Fatal(err)
	}
	v, err := loadViewFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if v.Mount != mount || len(v.Members) != 1 || v.Members[0].Name != "backend" || !v.Members[0].ReadOnly {
		t.Errorf("view = %+v", v)
	}
}

func TestNewViewRecordsALocalMountRelativeToTheFile(t *testing.T) {
	dir := t.TempDir()
	path, err := newView(filepath.Join(dir, "team.view"), nil, filepath.Join(dir, "out", "x"))
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "mount = 'out/x'") {
		t.Errorf("file = %q, want a mount relative to the view file", data)
	}
}

func TestNewViewRefusesAPathThatDoesNotExistAndWritesNoFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.view")
	_, err := newView(path, pathMembers(filepath.Join(dir, "typo")), "")
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("newView = %v, want a not-exist error", err)
	}
	if exists(path) {
		t.Error("a refused new left a view file")
	}
}

func TestNewViewOmitsTheDefaultNameAndMode(t *testing.T) {
	repo := t.TempDir()
	path, err := newView(filepath.Join(t.TempDir(), "x.view"), pathMembers(repo), "")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if strings.Contains(string(data), "as =") || strings.Contains(string(data), "ro =") || strings.Contains(string(data), "mount =") {
		t.Errorf("file = %q, want only the path", data)
	}
}

func TestNewViewWithoutPathsWritesAnEmptyView(t *testing.T) {
	path, err := newView(filepath.Join(t.TempDir(), "empty.view"), nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if v, err := loadViewFile(path); err != nil || len(v.Members) != 0 {
		t.Errorf("view = %+v, %v", v, err)
	}
}

func TestNewViewRefusesToOverwrite(t *testing.T) {
	path := writeViewFile(t, t.TempDir(), "x.view", "# mine\n")
	if _, err := newView(path, nil, ""); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("error = %v, want one saying the file already exists", err)
	}
	if data, _ := os.ReadFile(path); string(data) != "# mine\n" {
		t.Errorf("existing file was changed to %q", data)
	}
}

func TestAddMemberRecordsAnAbsolutePathForACentralView(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	repo := t.TempDir()
	if _, err := newView("surfaces", nil, ""); err != nil {
		t.Fatal(err)
	}
	if err := addMember("surfaces", repo, "", false, io.Discard); err != nil {
		t.Fatal(err)
	}
	v, err := loadViewFile(filepath.Join(config, "vw", "views", "surfaces.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Members) != 1 || v.Members[0].Path != repo || v.Members[0].Name != filepath.Base(repo) {
		t.Errorf("members = %+v", v.Members)
	}
}

func TestAddMemberRecordsARelativePathForALocalView(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repos", "api")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	path := writeViewFile(t, dir, "team.view", "")
	if err := addMember(path, repo, "", false, io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "path = 'repos/api'") {
		t.Errorf("view file = %q, want the path relative to the file", data)
	}
}

func TestAddMemberHonoursAsAndRo(t *testing.T) {
	dir := t.TempDir()
	path := writeViewFile(t, dir, "x.view", "")
	if err := addMember(path, dir, "backend", true, io.Discard); err != nil {
		t.Fatal(err)
	}
	v, err := loadViewFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Members) != 1 || v.Members[0].Name != "backend" || !v.Members[0].ReadOnly {
		t.Errorf("members = %+v", v.Members)
	}
}

func TestAddMemberKeepsExistingMembers(t *testing.T) {
	dir := t.TempDir()
	path := writeViewFile(t, dir, "x.view", "mount = \"~/views/x\"\n[[member]]\npath = \"~/code/api\"\nas = \"backend\"\nexclude = [\"*.snap\"]\n")
	if err := addMember(path, dir, "here", false, io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := decodeViewFile(path, data)
	if err != nil {
		t.Fatal(err)
	}
	if f.Mount != "~/views/x" || len(f.Member) != 2 {
		t.Fatalf("view file = %+v", f)
	}
	if first := f.Member[0]; first.Path != "~/code/api" || first.As != "backend" || len(first.Exclude) != 1 {
		t.Errorf("first member = %+v", first)
	}
}

func TestAddMemberRefusesADuplicateNameAndAMissingPath(t *testing.T) {
	dir := t.TempDir()
	path := writeViewFile(t, dir, "x.view", "")
	if err := addMember(path, dir, "a", false, io.Discard); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := addMember(path, dir, "a", false, io.Discard); err == nil {
		t.Error("a duplicate member name was added")
	}
	if err := addMember(path, filepath.Join(dir, "gone"), "", false, io.Discard); err == nil {
		t.Error("a missing path was added")
	}
	if err := addMember(filepath.Join(dir, "gone.view"), dir, "", false, io.Discard); err == nil {
		t.Error("a member was added to a missing view")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("a refused add changed the view file:\n%s", after)
	}
}

func TestAddMemberIsQuietWhenAMountedViewCanReload(t *testing.T) {
	dir := t.TempDir()
	path := writeViewFile(t, dir, "mounted.view", "mount = \"/dev\"\n")
	var notice bytes.Buffer
	if err := addMember(path, dir, "", false, &notice); err != nil {
		t.Fatal(err)
	}
	if notice.Len() != 0 {
		t.Errorf("notice = %q, want none", notice.String())
	}
}

func TestRemoveMemberDropsTheNamedMember(t *testing.T) {
	dir := t.TempDir()
	path := writeViewFile(t, dir, "x.view", "mount = \"~/views/x\"\n"+
		"[[member]]\npath = \""+dir+"\"\nas = \"alias\"\n"+
		"[[member]]\npath = \"~/code/api\"\nexclude = [\"*.snap\"]\n"+
		"[[member]]\npath = \""+dir+"\"\nas = \"other\"\n")
	if err := removeMember(path, "alias", io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := removeMember(path, "api", io.Discard); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := decodeViewFile(path, data)
	if err != nil {
		t.Fatal(err)
	}
	if f.Mount != "~/views/x" || len(f.Member) != 1 || f.Member[0].As != "other" {
		t.Errorf("view file = %+v", f)
	}
}

func TestRemoveMemberRefusesAnUnknownMember(t *testing.T) {
	dir := t.TempDir()
	path := writeViewFile(t, dir, "x.view", "[[member]]\npath = \""+dir+"\"\nas = \"a\"\n")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := removeMember(path, "b", io.Discard); err == nil {
		t.Error("an unknown member was removed")
	}
	if err := removeMember(filepath.Join(dir, "gone.view"), "a", io.Discard); err == nil {
		t.Error("a member was removed from a missing view")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("a refused remove changed the view file:\n%s", after)
	}
}

func TestRemovingTheLastMemberWarnsThatAMountedViewKeepsIt(t *testing.T) {
	dir := t.TempDir()
	path := writeViewFile(t, dir, "mounted.view", "mount = \"/dev\"\n[[member]]\npath = \""+dir+"\"\nas = \"a\"\n")
	var notice bytes.Buffer
	if err := removeMember(path, "a", &notice); err != nil {
		t.Fatal(err)
	}
	if want := "vw: warning: " + path + " keeps its old members: no usable members\n"; notice.String() != want {
		t.Errorf("notice = %q, want %q", notice.String(), want)
	}
}

func TestParseNewArgsBindsModifiersToTheClosestPath(t *testing.T) {
	view, members, mount, err := parseNewArgs([]string{"x", "/a", "--ro", "/b", "--as", "api", "--mount", "/m"})
	if err != nil {
		t.Fatal(err)
	}
	want := []core.Member{
		{Name: "a", Path: "/a", ReadOnly: true},
		{Name: "api", Path: "/b"},
	}
	if view != "x" || mount != "/m" || !reflect.DeepEqual(want, members) {
		t.Errorf("view = %q, members = %+v, mount = %q", view, members, mount)
	}
}

func TestParseNewArgsAcceptsFlagsBeforeTheView(t *testing.T) {
	view, members, mount, err := parseNewArgs([]string{"--mount", "/m", "x", "/a"})
	if err != nil {
		t.Fatal(err)
	}
	if view != "x" || mount != "/m" || !reflect.DeepEqual(pathMembers("/a"), members) {
		t.Errorf("view = %q, members = %+v, mount = %q", view, members, mount)
	}
}

func TestParseNewArgsRejectsBadInput(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"x", "--ro", "/a"},
		{"x", "--as", "n"},
		{"x", "/a", "--unknown"},
		{"x", ""},
	} {
		if _, _, _, err := parseNewArgs(args); err == nil {
			t.Errorf("parseNewArgs(%q) succeeded, want an error", args)
		}
	}
}

func TestNewFromParsedArgsWritesNamesAndModes(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	repo := t.TempDir()
	view, members, mount, err := parseNewArgs([]string{"surfaces", repo, "--as", "backend", "--ro"})
	if err != nil {
		t.Fatal(err)
	}
	path, err := newView(view, members, mount)
	if err != nil {
		t.Fatal(err)
	}
	v, err := loadViewFile(path)
	if err != nil || len(v.Members) != 1 || v.Members[0].Name != "backend" || !v.Members[0].ReadOnly {
		t.Errorf("view = %+v, %v", v, err)
	}
}

func TestPrintStatusJSONReportsMountAndSessions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	mounted := writeViewFile(t, dir, "up.view", "mount = \"/dev\"\n")
	idle := writeViewFile(t, dir, "idle.view", "mount = \""+filepath.Join(dir, "idle")+"\"\n")
	v, _ := openView(mounted)
	data, _ := viewDataDir(v)
	s := mustJoin(t, filepath.Join(data, "session.lock"))
	defer s.close()
	if err := s.record(data, []string{"nvim", "."}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := printStatus(&out, []string{mounted, idle}, true); err != nil {
		t.Fatal(err)
	}
	var got []viewStatus
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := []viewStatus{
		{"up", mounted, "/dev", true, true, []sessionInfo{{os.Getpid(), []string{"nvim", "."}}}, []sessionInfo{}, reloadResult{Skipped: []string{}}},
		{"idle", idle, filepath.Join(dir, "idle"), false, false, []sessionInfo{}, []sessionInfo{}, reloadResult{Skipped: []string{}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("status = %+v, want %+v", got, want)
	}
}

func TestPrintStatusTextListsEachProcessUnderItsView(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	view := writeViewFile(t, dir, "up.view", "mount = \"/dev\"\n")
	v, _ := openView(view)
	data, _ := viewDataDir(v)
	s := mustJoin(t, filepath.Join(data, "session.lock"))
	defer s.close()
	if err := s.record(data, []string{"nvim", "."}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := printStatus(&out, []string{view}, false); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	want := fmt.Sprintf("    %d  nvim .", os.Getpid())
	if len(lines) != 3 || !strings.Contains(lines[0], "mounted in-use") || lines[1] != "  sessions" || lines[2] != want {
		t.Errorf("status text = %q, want a row and %q", out.String(), want)
	}
}

func TestPrintStatusWithoutArgsCoversCentralViews(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("HOME", t.TempDir())
	var out bytes.Buffer
	if err := printStatus(&out, nil, true); err != nil || strings.TrimSpace(out.String()) != "[]" {
		t.Fatalf("no views: status = %q, %v, want []", out.String(), err)
	}
	views := filepath.Join(config, "vw", "views")
	if err := os.MkdirAll(views, 0o755); err != nil {
		t.Fatal(err)
	}
	writeViewFile(t, views, "a.toml", "mount = \""+filepath.Join(config, "a")+"\"\n")
	out.Reset()
	if err := printStatus(&out, nil, false); err != nil {
		t.Fatal(err)
	}
	if f := strings.Fields(out.String()); len(f) != 3 || f[0] != "a" || f[1] != "unmounted" {
		t.Errorf("status text = %q", out.String())
	}
}

func TestPrintStatusFailsOnAnUnknownView(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := printStatus(&bytes.Buffer{}, []string{"nope"}, false); err == nil {
		t.Error("printStatus succeeded for a view that does not exist")
	}
}

func viewToDelete(t *testing.T) (view, mount, data string) {
	t.Helper()
	view, mount = unmountedView(t)
	v, err := openView(view)
	if err != nil {
		t.Fatal(err)
	}
	data, err = viewDataDir(v)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{mount, filepath.Join(data, "root"), filepath.Join(data, "sessions")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return view, mount, data
}

func TestDeleteViewRemovesTheFileTheMountDirectoryAndTheData(t *testing.T) {
	view, mount, data := viewToDelete(t)
	kept, err := deleteView(view)
	if err != nil || kept != "" {
		t.Fatalf("deleteView = %q, %v, want nothing kept", kept, err)
	}
	for _, path := range []string{view, mount, data} {
		if exists(path) {
			t.Errorf("%s is still there", path)
		}
	}
}

func TestDeleteViewMovesAScratchDirectoryWithFilesBesideTheViewFile(t *testing.T) {
	view, _, data := viewToDelete(t)
	if err := os.WriteFile(filepath.Join(data, "root", "note.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(filepath.Dir(view), "idle.scratch")
	kept, err := deleteView(view)
	if err != nil || kept != want {
		t.Fatalf("deleteView = %q, %v, want %s", kept, err, want)
	}
	if !exists(filepath.Join(want, "note.md")) || exists(view) || exists(data) {
		t.Error("want the note beside the view file, and the view file and data directory gone")
	}
}

func TestDeleteViewNumbersTheScratchDirectoryWhenTheNameIsTaken(t *testing.T) {
	view, _, data := viewToDelete(t)
	if err := os.WriteFile(filepath.Join(data, "root", "note.md"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	taken := filepath.Join(filepath.Dir(view), "idle.scratch")
	if err := os.Mkdir(taken, 0o755); err != nil {
		t.Fatal(err)
	}
	kept, err := deleteView(view)
	if err != nil || kept != taken+"-2" {
		t.Fatalf("deleteView = %q, %v, want %s-2", kept, err, taken)
	}
	if !exists(filepath.Join(kept, "note.md")) {
		t.Error("the note did not move")
	}
}

func TestDeleteViewLeavesAMountDirectoryWithFilesInIt(t *testing.T) {
	view, mount, _ := viewToDelete(t)
	file := filepath.Join(mount, "mine")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := deleteView(view); err != nil {
		t.Fatal(err)
	}
	if !exists(file) || exists(view) {
		t.Errorf("file kept = %v, view kept = %v, want the file kept and the view gone", exists(file), exists(view))
	}
}

func TestDeleteViewRefusesAMountedView(t *testing.T) {
	view := mountedViewAtDev(t)
	if _, err := deleteView(view); err == nil || !strings.Contains(err.Error(), "unmount it first") {
		t.Errorf("deleteView = %v, want a refusal that says to unmount", err)
	}
	if !exists(view) {
		t.Error("a refused delete removed the view file")
	}
}

func TestDeleteViewFailsOnAMissingView(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if _, err := deleteView(filepath.Join(t.TempDir(), "gone.view")); err == nil {
		t.Error("deleteView succeeded, want an error")
	}
}

func TestDeleteViewFailsWhenTheMountPointCannotBeChecked(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	view := writeViewFile(t, dir, "x.view", "mount = \""+filepath.Join(locked, "mnt")+"\"\n")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	if _, err := deleteView(view); err == nil {
		t.Error("deleteView succeeded, want the error from checking the mount point")
	}
	if !exists(view) {
		t.Error("a failed delete removed the view file")
	}
}

func viewToRename(t *testing.T, content string) (view, data string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	view = writeViewFile(t, t.TempDir(), "old.view", content)
	v, err := openView(view)
	if err != nil {
		t.Fatal(err)
	}
	data, err = viewDataDir(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(data, "root"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "root", "note.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(v.Mount, 0o755); err != nil {
		t.Fatal(err)
	}
	return view, data
}

func TestRenameViewMovesTheFileItsDataAndItsDefaultMountDirectory(t *testing.T) {
	view, data := viewToRename(t, "")
	before, _ := openView(view)
	target := filepath.Join(filepath.Dir(view), "new.view")
	if err := renameView(view, target); err != nil {
		t.Fatal(err)
	}
	after, err := openView(target)
	if err != nil {
		t.Fatal(err)
	}
	newData, _ := viewDataDir(after)
	if exists(view) || exists(data) || !exists(filepath.Join(newData, "root", "note.md")) {
		t.Error("want the old file and data gone and the note under the new data directory")
	}
	if exists(before.Mount) || filepath.Base(after.Mount) != "new" {
		t.Errorf("old mount present = %v, new mount = %s, want the old one gone and the new one named new", exists(before.Mount), after.Mount)
	}
}

func TestRenameViewKeepsAMountDirectoryTheViewFileNames(t *testing.T) {
	mount := filepath.Join(t.TempDir(), "mnt")
	view, _ := viewToRename(t, "mount = \""+mount+"\"\n")
	if err := renameView(view, filepath.Join(filepath.Dir(view), "new.view")); err != nil {
		t.Fatal(err)
	}
	if !exists(mount) {
		t.Error("rename removed a mount directory the view still uses")
	}
}

func TestRenameViewRefusesANameThatIsTaken(t *testing.T) {
	view, data := viewToRename(t, "")
	taken := writeViewFile(t, filepath.Dir(view), "new.view", "")
	if err := renameView(view, taken); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("renameView = %v, want a refusal that the name exists", err)
	}
	if !exists(view) || !exists(data) {
		t.Error("a refused rename moved something")
	}
}

func TestRenameViewRefusesAnotherFolder(t *testing.T) {
	view, _ := viewToRename(t, "")
	if err := renameView(view, filepath.Join(t.TempDir(), "new.view")); err == nil || !strings.Contains(err.Error(), "same folder") {
		t.Errorf("renameView = %v, want a refusal to leave the folder", err)
	}
	if !exists(view) {
		t.Error("a refused rename moved the view file")
	}
}

func TestRenameViewRefusesWhenTheNewNameAlreadyHasData(t *testing.T) {
	file, data := viewToRename(t, "")
	target := filepath.Join(filepath.Dir(file), "new.view")
	stale, err := viewDataDir(&view{Name: "new", Path: target})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stale, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := renameView(file, target); err == nil || !strings.Contains(err.Error(), "already has data") {
		t.Errorf("renameView = %v, want a refusal over the existing data", err)
	}
	if !exists(file) || !exists(data) || exists(target) {
		t.Error("a refused rename moved something")
	}
}

func TestRenameViewRefusesAMountedView(t *testing.T) {
	view := mountedViewAtDev(t)
	if err := renameView(view, filepath.Join(filepath.Dir(view), "y.view")); err == nil || !strings.Contains(err.Error(), "unmount it first") {
		t.Errorf("renameView = %v, want a refusal that says to unmount", err)
	}
	if !exists(view) {
		t.Error("a refused rename moved the view file")
	}
}

func TestRenameViewFailsOnAMissingView(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	if err := renameView(filepath.Join(dir, "gone.view"), filepath.Join(dir, "new.view")); err == nil {
		t.Error("renameView succeeded, want an error")
	}
}

func TestRenameViewFailsWhenTheMountPointCannotBeChecked(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	file := writeViewFile(t, dir, "old.view", "mount = \""+filepath.Join(locked, "mnt")+"\"\n")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	target := filepath.Join(dir, "new.view")
	if err := renameView(file, target); err == nil {
		t.Error("renameView succeeded, want the error from checking the mount point")
	}
	if !exists(file) || exists(target) {
		t.Error("a failed rename moved the view file")
	}
}

// makeDirs creates the named folders under dir.
func makeDirs(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSetMembersReplacesTheMembersAndKeepsTheOtherSettings(t *testing.T) {
	dir := t.TempDir()
	makeDirs(t, dir, "api", "web")
	path := writeViewFile(t, dir, "x.view", "mount = \"~/views/x\"\nexclude = [\"*.log\"]\n[[member]]\npath = \"old\"\n")
	members := []core.Member{{Name: "api", Path: filepath.Join(dir, "api")}, {Name: "web", Path: filepath.Join(dir, "web")}}
	if err := setMembers(path, members, io.Discard); err != nil {
		t.Fatal(err)
	}
	f, err := readViewFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if f.Mount != "~/views/x" || !reflect.DeepEqual(f.Exclude, []string{"*.log"}) {
		t.Errorf("mount = %q, exclude = %v, want both kept", f.Mount, f.Exclude)
	}
	want := []viewMemberFile{{Path: "api"}, {Path: "web"}}
	if !reflect.DeepEqual(f.Member, want) {
		t.Errorf("members = %+v, want %+v", f.Member, want)
	}
}

func TestSetMembersKeepsTheFiltersOfAMemberWhosePathStays(t *testing.T) {
	dir := t.TempDir()
	makeDirs(t, dir, "api", "docs")
	path := writeViewFile(t, dir, "x.view", "[[member]]\npath = \"api\"\nas = \"backend\"\ninclude = [\"src\"]\nexclude = [\"*.snap\"]\n[[member]]\npath = \"web\"\nexclude = [\"dist\"]\n")
	members := []core.Member{{Name: "api", Path: filepath.Join(dir, "api"), ReadOnly: true}, {Name: "docs", Path: filepath.Join(dir, "docs")}}
	if err := setMembers(path, members, io.Discard); err != nil {
		t.Fatal(err)
	}
	f, err := readViewFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []viewMemberFile{{Path: "api", Ro: true, Include: []string{"src"}, Exclude: []string{"*.snap"}}, {Path: "docs"}}
	if !reflect.DeepEqual(f.Member, want) {
		t.Errorf("members = %+v, want %+v", f.Member, want)
	}
}

func TestSetMembersRecordsAsOnlyWhenTheNameDiffersFromTheFolder(t *testing.T) {
	dir := t.TempDir()
	makeDirs(t, dir, "api", "web")
	path := writeViewFile(t, dir, "x.view", "")
	members := []core.Member{{Name: "backend", Path: filepath.Join(dir, "api")}, {Name: "web", Path: filepath.Join(dir, "web")}}
	if err := setMembers(path, members, io.Discard); err != nil {
		t.Fatal(err)
	}
	f, err := readViewFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []viewMemberFile{{Path: "api", As: "backend"}, {Path: "web"}}
	if !reflect.DeepEqual(f.Member, want) {
		t.Errorf("members = %+v, want %+v", f.Member, want)
	}
}

func TestSetMembersRecordsAbsolutePathsForACentralView(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	repo := t.TempDir()
	if _, err := newView("surfaces", nil, ""); err != nil {
		t.Fatal(err)
	}
	if err := setMembers("surfaces", []core.Member{{Name: filepath.Base(repo), Path: repo}}, io.Discard); err != nil {
		t.Fatal(err)
	}
	v, err := openView("surfaces")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Members) != 1 || v.Members[0].Path != repo || v.Members[0].Name != filepath.Base(repo) {
		t.Errorf("members = %+v", v.Members)
	}
}

func TestSetMembersRefusesTwoMembersWithOneNameAndLeavesTheFile(t *testing.T) {
	dir := t.TempDir()
	makeDirs(t, dir, "a/api", "b/api")
	content := "[[member]]\npath = \"old\"\n"
	path := writeViewFile(t, dir, "x.view", content)
	members := []core.Member{{Name: "api", Path: filepath.Join(dir, "a", "api")}, {Name: "api", Path: filepath.Join(dir, "b", "api")}}
	if err := setMembers(path, members, io.Discard); err == nil || !strings.Contains(err.Error(), `"api"`) {
		t.Errorf("setMembers = %v, want a refusal naming api", err)
	}
	if data, _ := os.ReadFile(path); string(data) != content {
		t.Errorf("view file = %q, want it unchanged", data)
	}
}

func TestSetMembersIsQuietWhenAMountedViewCanReload(t *testing.T) {
	path := mountedViewAtDev(t)
	var notice bytes.Buffer
	repo := t.TempDir()
	if err := setMembers(path, []core.Member{{Name: filepath.Base(repo), Path: repo}}, &notice); err != nil {
		t.Fatal(err)
	}
	if notice.Len() != 0 {
		t.Errorf("notice = %q, want none", notice.String())
	}
}

func TestSetMembersRefusesANewPathThatDoesNotExistAndLeavesTheFile(t *testing.T) {
	dir := t.TempDir()
	content := "[[member]]\npath = \"old\"\n"
	path := writeViewFile(t, dir, "x.view", content)
	err := setMembers(path, []core.Member{{Name: "typo", Path: filepath.Join(dir, "typo")}}, io.Discard)
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("setMembers = %v, want a not-exist error", err)
	}
	if data, _ := os.ReadFile(path); string(data) != content {
		t.Errorf("view file = %q, want it unchanged", data)
	}
}

func TestSetMembersKeepsAMemberThatIsAlreadyMissing(t *testing.T) {
	dir := t.TempDir()
	makeDirs(t, dir, "web")
	path := writeViewFile(t, dir, "x.view", "[[member]]\npath = \"gone\"\nexclude = [\"dist\"]\n")
	members := []core.Member{{Name: "gone", Path: filepath.Join(dir, "gone"), ReadOnly: true}, {Name: "web", Path: filepath.Join(dir, "web")}}
	if err := setMembers(path, members, io.Discard); err != nil {
		t.Fatal(err)
	}
	f, err := readViewFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []viewMemberFile{{Path: "gone", Ro: true, Exclude: []string{"dist"}}, {Path: "web"}}
	if !reflect.DeepEqual(f.Member, want) {
		t.Errorf("members = %+v, want %+v", f.Member, want)
	}
}

func TestSetMembersFailsOnAMissingView(t *testing.T) {
	if err := setMembers(filepath.Join(t.TempDir(), "gone.view"), []core.Member{{Name: "a", Path: "/a"}}, io.Discard); err == nil {
		t.Error("setMembers succeeded, want an error")
	}
}

// brokenWhileMounted returns a view file that no longer parses, whose mount process holds /dev.
func brokenWhileMounted(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	file := writeViewFile(t, dir, "x.view", "[[member]]\npath = \""+dir+"\"\n")
	v, err := openView(file)
	if err != nil {
		t.Fatal(err)
	}
	data, err := viewDataDir(v)
	if err != nil {
		t.Fatal(err)
	}
	held, err := holdMount(data, "/dev")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { held.Close() })
	writeViewFile(t, dir, "x.view", "not toml")
	return file
}

func TestOpenLiveOpensABrokenViewOnlyWhileItIsMounted(t *testing.T) {
	file := brokenWhileMounted(t)
	v, err := openLive(file)
	if err != nil {
		t.Fatal(err)
	}
	if v.Name != "x" || v.Mount != "/dev" || len(v.Members) != 0 {
		t.Errorf("openLive = %+v, want x at /dev with no members", v)
	}

	idle := writeViewFile(t, t.TempDir(), "idle.view", "not toml")
	if _, err := openLive(idle); err == nil || !strings.Contains(err.Error(), "idle.view") {
		t.Errorf("unmounted broken view: %v, want the parse error", err)
	}
	if _, err := openLive(filepath.Join(t.TempDir(), "gone.view")); exitCode(err) != exitNoView {
		t.Errorf("missing view: %v, want exit %d", err, exitNoView)
	}
}

func TestUnmountViewUnmountsAViewWhoseFileIsBroken(t *testing.T) {
	file := brokenWhileMounted(t)
	var fake fakeOps
	if err := unmountView(file, fake.ops()); err != nil {
		t.Fatal(err)
	}
	if len(fake.unmounts) != 1 || fake.unmounts[0] != "/dev" {
		t.Errorf("unmounts = %v, want one unmount of /dev", fake.unmounts)
	}
}

func TestStatusReportsTheLastReloadOfAMountedView(t *testing.T) {
	file := brokenWhileMounted(t)
	v, _ := openLive(file)
	data, _ := viewDataDir(v)
	if err := recordReload(data, []error{errors.New("member \"a\": gone")}, errors.New("bad toml")); err != nil {
		t.Fatal(err)
	}

	s, err := statusOf(file)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Mounted || s.Reload.Error != "bad toml" || !slices.Equal(s.Reload.Skipped, []string{"member \"a\": gone"}) {
		t.Errorf("status = %+v, want it mounted with the failed reload", s)
	}

	var out bytes.Buffer
	if err := printStatus(&out, []string{file}, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"  not reloaded: bad toml\n", "  skipped member \"a\": gone\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("status text = %q, want %q in it", out.String(), want)
		}
	}
}

func TestStatusIgnoresTheReloadRecordOfAnUnmountedView(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	file := writeViewFile(t, dir, "idle.view", "mount = \""+filepath.Join(dir, "idle")+"\"\n")
	v, _ := openView(file)
	data, _ := viewDataDir(v)
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := recordReload(data, nil, errors.New("left over")); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := printStatus(&out, []string{file}, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"reload": {`) || !strings.Contains(out.String(), `"skipped": []`) || strings.Contains(out.String(), "left over") {
		t.Errorf("status json = %s, want an empty reload with skipped as []", out.String())
	}
}

func TestNoticeIfMountedNamesSkippedMembersAndAMovedMountPoint(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	file := writeViewFile(t, dir, "x.view", "mount = \"/dev\"\n[[member]]\npath = \""+dir+"\"\nas = \"a\"\n")
	v, err := openView(file)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := viewDataDir(v)
	held, err := holdMount(data, "/dev")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()

	writeViewFile(t, dir, "x.view", "mount = \"moved\"\n[[member]]\npath = \""+dir+"\"\nas = \"a\"\n[[member]]\npath = \"gone\"\n")
	var notice bytes.Buffer
	noticeIfMounted(v, "x", &notice)

	lines := strings.Split(strings.TrimSpace(notice.String()), "\n")
	moved := "vw: warning: x stays mounted at /dev; remount to move it to " + filepath.Join(dir, "moved")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "vw: warning: skipping member \"gone\"") || lines[1] != moved {
		t.Errorf("notice = %q, want the skipped member and %q", notice.String(), moved)
	}
}
