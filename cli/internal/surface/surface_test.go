package surface

import (
	"testing"

	"github.com/joaoprofile/gofi/cli/internal/pack"
)

func tree(t *testing.T) Tree {
	t.Helper()
	goPack, err := pack.Load("go")
	if err != nil || goPack == nil {
		t.Fatalf("pack: %v", err)
	}
	return Tree{
		{Name: "backend", Kind: Backend, Dir: "backend", Pack: goPack},
		{Name: "frontend", Kind: Web, Dir: "web", Pack: UI},
		{Name: "mobile", Kind: Mobile, Dir: "apps/mobile", Pack: UI},
	}
}

// A file is read by the pack of the surface it is in: a screen's test is a
// test, and a .ts file in the Go backend is nothing to the loop.
func TestAFileIsReadByItsSurface(t *testing.T) {
	tr := tree(t)
	for file, want := range map[string][2]bool{
		"backend/domain/pedidos/service/service.go":      {true, false},
		"backend/domain/pedidos/service/service_test.go": {true, true},
		"web/src/features/pedidos/List.tsx":              {true, false},
		"web/src/features/pedidos/List.test.tsx":         {true, true},
		"apps/mobile/src/pages/pedidos/Home.spec.ts":     {true, true},
		"web/src/features/pedidos/List.vue":              {true, false},
		"backend/scripts/seed.ts":                        {false, false},
		"web/main.go":                                    {false, false},
		"docs/notes.md":                                  {false, false},
		"README.md":                                      {false, false},
	} {
		if got := [2]bool{tr.IsSource(file), tr.IsTest(file)}; got != want {
			t.Errorf("%s: source, test = %v, want %v", file, got, want)
		}
	}
}

// The tests a role of one surface owns are that surface's alone.
func TestTheTestsOfAKind(t *testing.T) {
	tr := tree(t)
	backend := tr.IsTestOf(Backend)
	if !backend("backend/domain/pedidos/service/service_test.go") || backend("web/src/features/pedidos/List.test.tsx") {
		t.Error("the backend's tests are not the backend's alone")
	}
	if web := tr.IsTestOf(Web); !web("web/src/features/pedidos/List.test.tsx") || web("apps/mobile/src/pages/pedidos/Home.spec.ts") {
		t.Error("the web's tests are not the web's alone")
	}
}

// A surface at the project's root holds what no deeper surface does, and a
// context's screens are in a folder of its name.
func TestTheDeepestSurfaceHoldsAFile(t *testing.T) {
	goPack, _ := pack.Load("go")
	tr := Tree{{Name: "frontend", Kind: Web, Dir: "", Pack: UI}, {Name: "backend", Kind: Backend, Dir: "./backend/", Pack: goPack}}
	if p, rel := tr.Of("backend/main.go"); p == nil || p.Name != "backend" || rel != "main.go" {
		t.Errorf("backend/main.go is in %+v (%s)", p, rel)
	}
	p, rel := tr.Of("src/features/pedidos/List.tsx")
	if p == nil || p.Name != "frontend" || rel != "src/features/pedidos/List.tsx" {
		t.Fatalf("a screen at the root is in %+v (%s)", p, rel)
	}
	if got := p.Pack.ContextOf(rel); got != "pedidos" {
		t.Errorf("context = %q", got)
	}
	if p, _ := (Tree{}).Of("a.go"); p != nil || (Tree{}).IsSource("a.go") || (Tree{}).PackOf("a.go") != nil {
		t.Error("a project with no surface reads a file")
	}
}
