package delivery

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/joaoprofile/gofi/cli/internal/engine/claude"
	"github.com/joaoprofile/gofi/cli/internal/layout"
	"github.com/joaoprofile/gofi/cli/internal/loop"
	"github.com/joaoprofile/gofi/cli/internal/pack"
)

// A role starts from the summaries of its layer that the project has: the
// language's pack says which layers of its own make a layer of the plan.
func TestARoleStartsFromTheSummariesOfItsLayer(t *testing.T) {
	work := t.TempDir()
	p, err := pack.Load("go")
	if err != nil || p == nil {
		t.Fatalf("pack: %v", err)
	}
	dir := layout.SDK().Abs(work, "go", "knowledge")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"layer-model.md", "layer-repository.md", "layer-handler.md", "layers.md"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("# x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := layerGuides(work, p, "go")
	data := []string{layout.SDK().Path("go", "knowledge", "layer-repository.md"), layout.SDK().Path("go", "knowledge", "layer-model.md")}
	if !slices.Equal(got["data"], data) {
		t.Errorf("data = %v", got["data"])
	}
	if !slices.Equal(got["api"], []string{layout.SDK().Path("go", "knowledge", "layer-handler.md")}) {
		t.Errorf("api = %v", got["api"])
	}
	// A summary the project does not have is not named.
	if len(got["domain"]) != 0 || len(got["integration"]) != 0 {
		t.Errorf("named a summary that is not there: %v", got)
	}
	if layerGuides(work, nil, "go") != nil || layerGuides(work, p, "") != nil {
		t.Error("no pack or no language names summaries")
	}
}

// The shipped SDK has a summary for every layer a Go role implements: the
// pack and the files are kept together.
func TestTheGoSDKHasASummaryOfEveryPlannedLayer(t *testing.T) {
	p, err := pack.Load("go")
	if err != nil || p == nil {
		t.Fatalf("pack: %v", err)
	}
	work := t.TempDir()
	src := filepath.Join("..", "..", "..", "ai", "sdk", "go", "knowledge")
	dst := layout.SDK().Abs(work, "go", "knowledge")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(src, "layer-*.md"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, filepath.Base(f)), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := layerGuides(work, p, "go")
	for _, layer := range []string{"data", "domain", "integration", "api"} {
		if len(got[layer]) == 0 {
			t.Errorf("layer %s has no summary in ai/sdk/go/knowledge", layer)
		}
	}
}

// What a brief carries of the contract fits the prompt a session is started
// with, beside the loop's system prompt and the project's AGENTS.md: past
// it, the change would leave the prefix the turns of a run share.
func TestTheContractABriefCarriesFitsTheSharedPrompt(t *testing.T) {
	if loop.MaxContract+20_000 > claude.MaxShared {
		t.Errorf("MaxContract %d leaves under 20 KB of the %d a session shares", loop.MaxContract, claude.MaxShared)
	}
}
