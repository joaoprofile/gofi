package delivery

import (
	"path/filepath"
	"testing"

	"github.com/joaoprofile/gofi/cli/internal/config"
)

// What holds of a change before its run starts is the surfaces its proposal
// declares; declaring none, the project's first.
func TestTheFactsOfAChangeAreItsSurfaces(t *testing.T) {
	root := t.TempDir()
	for id, extra := range map[string]string{"telas": "superficies: [web]\n", "calado": ""} {
		writeFile(t, filepath.Join(root, "specs", "loja", "changes", id, "proposal.md"),
			"---\ntipo: mudanca\nformato: 3\ncontextos: [loja]\nversao: \"1.0\"\nstatus: proposto\n"+extra+"keywords: [x]\n---\n# M\n")
	}
	cfg := &config.GofiConfig{Backend: &config.Backend{Language: "go", Path: "backend"},
		Frontend: &config.UISurface{Framework: "react", Path: "web"}}
	if facts, err := changeFacts(cfg, root, "telas"); err != nil || !facts["change.surface(web)"] || facts["change.surface(backend)"] {
		t.Errorf("declared: %v, %v", facts, err)
	}
	if facts, _ := changeFacts(cfg, root, "calado"); !facts["change.surface(backend)"] || len(facts) != 1 {
		t.Errorf("undeclared: %v", facts)
	}
}
