package core

import (
	"slices"
	"testing"
)

func TestVisibleExclude(t *testing.T) {
	view, err := New([]Member{
		{Name: "api", Path: "/home/api", Exclude: []string{"*.snap", "/build/", "!keep.snap"}},
		{Name: "web", Path: "/home/web"},
	}, WithExclude("node_modules/", "/web/dist"))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		path  string
		isDir bool
		want  bool
	}{
		{"/", true, true},
		{"/api", true, true},
		{"/api/main.go", false, true},
		{"/api/node_modules", true, false},
		{"/api/node_modules", false, true},
		{"/api/node_modules/x/y.js", false, false},
		{"/api/pkg/node_modules/x", false, false},
		{"/web/dist", true, false},
		{"/web/dist/app.js", false, false},
		{"/api/dist", true, true},
		{"/api/a.snap", false, false},
		{"/api/keep.snap", false, true},
		{"/api/build", true, false},
		{"/api/build/out", false, false},
		{"/api/src/build", true, true},
		{"/web/a.snap", false, true},
		{"/api/../web/node_modules", true, false},
		{"/nope/x", false, true},
	}
	for _, tt := range tests {
		if got := view.Visible(tt.path, tt.isDir); tt.want != got {
			t.Errorf("Visible(%q, %v) = %v, want %v", tt.path, tt.isDir, got, tt.want)
		}
	}
}

func TestVisibleKeepsGitWhateverTheFilters(t *testing.T) {
	view, err := New([]Member{
		{Name: "api", Path: "/home/api", Exclude: []string{".*"}},
	}, WithExclude(".git", "api/vendor/"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/api/.git", "/api/.git/objects/ab", "/api/vendor/lib/.git"} {
		if !view.Visible(p, false) {
			t.Errorf("Visible(%q) = false, want true", p)
		}
	}
	if view.Visible("/api/.env", false) {
		t.Error("Visible(/api/.env) = true, want false")
	}
}

func TestVisibleWithoutFilters(t *testing.T) {
	view := newTestView(t)
	for _, p := range []string{"/", "/api", "/api/node_modules/x", "/docs/a.txt"} {
		if !view.Visible(p, false) {
			t.Errorf("Visible(%q) = false with no filters, want true", p)
		}
	}
}

func TestVisibleInclude(t *testing.T) {
	view, err := New([]Member{
		{Name: "api", Path: "/home/api", Include: []string{"/src/", "go.*"}},
		{Name: "web", Path: "/home/web", Include: []string{"/src/"}, Exclude: []string{"*.snap"}},
		{Name: "lib", Path: "/home/lib", Include: []string{"/pkg/x.go", "/gen/**/*.go"}},
		{Name: "cli", Path: "/home/cli"},
	})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		path  string
		isDir bool
		want  bool
	}{
		{"/api", true, true},
		{"/api/src", true, true},
		{"/api/src/a/b.go", false, true},
		{"/api/go.mod", false, true},
		{"/api/sub/go.sum", false, true},
		{"/api/sub", true, true},
		{"/api/README.md", false, false},
		{"/web", true, true},
		{"/web/src/a/b.go", false, true},
		{"/web/src/a.snap", false, false},
		{"/web/docs", true, false},
		{"/web/README.md", false, false},
		{"/web/sub/src", true, false},
		{"/lib/pkg", true, true},
		{"/lib/pkg/x.go", false, true},
		{"/lib/pkg/y.go", false, false},
		{"/lib/other", true, false},
		{"/lib/gen", true, true},
		{"/lib/gen/a/b", true, true},
		{"/lib/gen/a/b.go", false, true},
		{"/lib/gen/a/b.txt", false, false},
		{"/web/.git/config", false, true},
		{"/cli/anything", false, true},
	}
	for _, tt := range tests {
		if got := view.Visible(tt.path, tt.isDir); tt.want != got {
			t.Errorf("Visible(%q, %v) = %v, want %v", tt.path, tt.isDir, got, tt.want)
		}
	}
}

func TestVisibleViewInclude(t *testing.T) {
	view, err := New([]Member{
		{Name: "api", Path: "/home/api"},
		{Name: "web", Path: "/home/web"},
	}, WithInclude("/api/", "/web/src/"), WithExclude("*.snap"))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		path  string
		isDir bool
		want  bool
	}{
		{"/", true, true},
		{"/api", true, true},
		{"/api/x/y.go", false, true},
		{"/api/x/y.snap", false, false},
		{"/web", true, true},
		{"/web/src/a.go", false, true},
		{"/web/docs", true, false},
		{"/web/a.go", false, false},
	}
	for _, tt := range tests {
		if got := view.Visible(tt.path, tt.isDir); tt.want != got {
			t.Errorf("Visible(%q, %v) = %v, want %v", tt.path, tt.isDir, got, tt.want)
		}
	}
}

func TestVisibleScratchIgnoresFilters(t *testing.T) {
	view, err := New([]Member{{Name: "api", Path: "/home/api"}},
		WithInclude("/api/"), WithExclude("*.md"), WithScratch("/scratch"))
	if err != nil {
		t.Fatal(err)
	}
	if !view.Visible("/AGENTS.md", false) {
		t.Error("Visible(/AGENTS.md) = false, want true for a scratch file")
	}
	if view.Visible("/api/README.md", false) {
		t.Error("Visible(/api/README.md) = true, want false for an excluded member file")
	}
}

func TestVisibleHidesSidecarsOnlyWhenOn(t *testing.T) {
	members := []Member{{Name: "docs", Path: "/home/notes"}}
	on, err := New(members, WithSidecars("/sidecars"))
	if err != nil {
		t.Fatal(err)
	}
	off, err := New(members)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		path    string
		on, off bool
	}{
		{"/docs/._a.txt", false, true},
		{"/docs/sub/._a.txt", false, true},
		{"/docs/.git/._index", false, true},
		{"/docs/a.txt", true, true},
		{"/docs/.git/index", true, true},
		{"/docs/._d/a.txt", true, true},
		{"/other/._a", true, true},
	}
	for _, tt := range tests {
		if got := on.Visible(tt.path, false); tt.on != got {
			t.Errorf("Visible(%q) with sidecars = %v, want %v", tt.path, got, tt.on)
		}
		if got := off.Visible(tt.path, false); tt.off != got {
			t.Errorf("Visible(%q) without sidecars = %v, want %v", tt.path, got, tt.off)
		}
	}
}

func TestViewPaths(t *testing.T) {
	view, err := New([]Member{
		{Name: "api", Path: "/home/api", Exclude: []string{"*.snap"}},
		{Name: "pkg", Path: "/home/api/pkg"},
		{Name: "again", Path: "/home/api"},
		{Name: "notes.md", Path: "/home/notes.md", File: true},
	}, WithExclude("node_modules/"), WithScratch("/scratch"))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		real  string
		isDir bool
		want  []string
	}{
		{"/home/api", true, []string{"/again", "/api"}},
		{"/home/api/main.go", false, []string{"/again/main.go", "/api/main.go"}},
		{"/home/api/./src/../main.go", false, []string{"/again/main.go", "/api/main.go"}},
		// a real path shows once per member that holds it
		{"/home/api/pkg/x.go", false, []string{"/again/pkg/x.go", "/api/pkg/x.go", "/pkg/x.go"}},
		{"/home/api/a.snap", false, []string{"/again/a.snap"}},
		{"/home/api/node_modules", true, nil},
		{"/home/api/node_modules/x/y.js", false, nil},
		{"/home/api/.git/index", false, []string{"/again/.git/index", "/api/.git/index"}},
		{"/home/notes.md", false, []string{"/notes.md"}},
		{"/home/notes.md/x", false, nil},
		{"/home", true, nil},
		{"/home/apiary/x", false, nil},
		{"/home/web/x", false, nil},
		{"/scratch/AGENTS.md", false, nil},
	}
	for _, tt := range tests {
		if got := view.ViewPaths(tt.real, tt.isDir); !slices.Equal(got, tt.want) {
			t.Errorf("ViewPaths(%q, %v) = %v, want %v", tt.real, tt.isDir, got, tt.want)
		}
	}
}
