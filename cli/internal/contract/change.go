package contract

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/joaoprofile/gofi/cli/internal/layout"
)

// The templates a change is created from (0003, S3). They are the project's,
// under .claude/templates/; the design comes from the pack of the backend
// language when it has one, so the how is written in that stack's terms.
const (
	ProposalTemplate = "proposal-template.md"
	DeltaTemplate    = "delta-template.md"
	DesignTemplate   = "design-template.md"
	// InterfaceTemplate is the section a design gets when the change touches
	// a screen: the same for every pack, whose template is the backend's.
	InterfaceTemplate = "design-interface.md"
)

// interfaceBefore is the section of a design the Interface comes before.
const interfaceBefore = "\n## Mapa de requisitos\n"

var (
	reChangeID  = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	reContextID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
)

// NewChange describes a change to create.
type NewChange struct {
	ID string
	// Contexts are those the change touches, as given: the first owns it —
	// the change lives in its folder, and a genesis is born for it.
	Contexts []string
	// Language picks the design template of the pack; empty takes the neutral one.
	Language string
	// NoDesign creates the change without a design, declaring design: n/a —
	// for a change that touches no code.
	NoDesign bool
	// NoGenesis keeps the first change of a context in changes/<id>/, as any
	// other, instead of the context's own folder.
	NoGenesis bool
	// Surfaces are what the change touches — backend, web, mobile, infra —,
	// written to the proposal; with a screen among them, the design gets its
	// Interface section (0004, O5). Empty leaves the proposal's as it is.
	Surfaces []string
	Date     string // YYYY-MM-DD, for the templates' atualizado
}

// Placed is the id and the folder, relative to root, the change is created
// with: the id asked for in its changes/ folder, or — the first change of a
// context with no spec, the first one given — the context's name and folder
// (its genesis), whatever other contexts it also changes.
func (c NewChange) Placed(root string) (id, dir string) {
	if len(c.Contexts) == 0 {
		return c.ID, ""
	}
	if !c.NoGenesis && Genesis(root, c.Contexts) {
		return c.Contexts[0], GenesisDir(c.Contexts[0])
	}
	return c.ID, NewChangeDir(c.ID, c.Contexts)
}

// ordered are the contexts of a change as its documents list them: its owner
// first, the others sorted.
func (c NewChange) ordered() []string {
	contexts := append([]string{}, c.Contexts...)
	if len(contexts) > 1 {
		sort.Strings(contexts[1:])
	}
	return contexts
}

// isContextDir reports whether a name is a context's folder under specs/: a
// change named so would be taken for that context's genesis.
func isContextDir(root, name string) bool {
	if name == ChangesDir {
		return false
	}
	st, err := os.Stat(layout.Specs().Abs(root, name))
	return err == nil && st.IsDir()
}

// Create writes the folder of a new change from the project's templates: the
// proposal, a delta per context and the design — in the folder of the first
// context given, specs/<context>/changes/<id>/, however many it changes. When
// that context has no spec the change is its genesis: written
// in specs/<context>/ itself, under the context's name, the id asked for kept
// as its title, with a delta for each other context it changes too. It returns the paths written,
// relative to root. It refuses an id that is not kebab-case or that an open
// or archived change already has, wherever it lives.
func Create(root string, c NewChange) ([]string, error) {
	if !reChangeID.MatchString(c.ID) {
		return nil, fmt.Errorf("%q não é um id de mudança: kebab-case começando por verbo (adicionar-rate-limit)", c.ID)
	}
	if len(c.Contexts) == 0 {
		return nil, errors.New("informe ao menos um contexto que a mudança toca")
	}
	sorted := append([]string{}, c.Contexts...)
	sort.Strings(sorted)
	for i, ctx := range sorted {
		if !reContextID.MatchString(ctx) {
			return nil, fmt.Errorf("%q não é um nome de contexto (minúsculas, dígitos, - e _)", ctx)
		}
		if ctx == ChangesDir {
			return nil, fmt.Errorf("%q é reservado: não pode ser o nome de um contexto", ctx)
		}
		if i > 0 && sorted[i-1] == ctx {
			return nil, fmt.Errorf("contexto %s repetido", ctx)
		}
	}
	// A context with no spec yet is born from its genesis, in its own
	// folder, under its own name; the id asked for is the change's title.
	id, home := c.Placed(root)
	contexts := c.ordered()
	title := c.ID
	if !IsGenesis(home) && isContextDir(root, c.ID) {
		return nil, fmt.Errorf("%s é o nome de um contexto: escolha outro id para a mudança", c.ID)
	}
	if at, ok := FindChange(root, id); ok {
		return nil, fmt.Errorf("a mudança %s já existe em %s", id, at)
	}
	dir := filepath.Join(root, filepath.FromSlash(home))
	if archived(root, id) {
		return nil, fmt.Errorf("a mudança %s já foi arquivada: escolha outro id", id)
	}

	fill := strings.NewReplacer(
		"{mudanca}", title,
		"{contextos}", strings.Join(contexts, ", "),
		"{YYYY-MM-DD}", c.Date,
	)
	files := map[string]string{}
	proposal, err := readTemplate(root, layout.Templates().Abs(root, ProposalTemplate))
	if err != nil {
		return nil, err
	}
	if c.NoDesign {
		proposal = setDesignNA(proposal)
	}
	screen := false
	for _, s := range c.Surfaces {
		if !slices.Contains(Surfaces, s) {
			return nil, fmt.Errorf("%q não é uma superfície (%s)", s, strings.Join(Surfaces, ", "))
		}
		screen = screen || s == "web" || s == "mobile"
	}
	if len(c.Surfaces) > 0 {
		if set, err := setFields(proposal, [][2]string{{FieldSurfaces, "[" + strings.Join(c.Surfaces, ", ") + "]"}}); err == nil {
			proposal = set
		}
	}
	files["proposal.md"] = fill.Replace(proposal)
	delta, err := readTemplate(root, layout.Templates().Abs(root, DeltaTemplate))
	if err != nil {
		return nil, err
	}
	for _, ctx := range contexts {
		files[filepath.Join("deltas", ctx+".md")] = strings.ReplaceAll(fill.Replace(delta), "{contexto}", ctx)
	}
	if !c.NoDesign {
		design, err := readTemplate(root, designTemplate(root, c.Language))
		if err != nil {
			return nil, err
		}
		if screen {
			design = withInterface(root, design)
		}
		files["design.md"] = strings.ReplaceAll(fill.Replace(design), "{contexto}", contexts[0])
	}

	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	var written []string
	for _, n := range names {
		p := filepath.Join(dir, n)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return written, err
		}
		if err := os.WriteFile(p, []byte(files[n]), 0o644); err != nil {
			return written, err
		}
		rel, _ := filepath.Rel(root, p)
		written = append(written, filepath.ToSlash(rel))
	}
	return written, nil
}

// designTemplate is the pack's design template for a language, or the
// neutral one when the pack has none.
func designTemplate(root, lang string) string {
	if lang != "" {
		p := layout.SDK().Abs(root, lang, "templates", DesignTemplate)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return layout.Templates().Abs(root, DesignTemplate)
}

// withInterface puts the Interface section in a design, before its map of
// requirements — at the end, in a template with none. A project whose
// templates are older than the section keeps its design as it is: the check
// asks for the section, and says what it holds.
func withInterface(root, design string) string {
	b, err := os.ReadFile(layout.Templates().Abs(root, InterfaceTemplate))
	if err != nil {
		return design
	}
	section := strings.TrimSpace(string(b)) + "\n"
	if i := strings.Index(design, interfaceBefore); i >= 0 {
		return design[:i+1] + section + design[i:]
	}
	return strings.TrimRight(design, "\n") + "\n\n" + section
}

func readTemplate(root, path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		rel, _ := filepath.Rel(root, path)
		return "", fmt.Errorf("template %s ausente — rode `gofi update templates`", filepath.ToSlash(rel))
	}
	return string(b), nil
}

// setDesignNA declares, in a proposal's frontmatter, that the change has no
// design.
func setDesignNA(doc string) string {
	out, err := setFields(doc, [][2]string{{"design", "n/a"}})
	if err != nil {
		return doc
	}
	return out
}

// Change is an open change as listed: its documents and where they stand.
type Change struct {
	ID       string   `json:"id"`
	Status   string   `json:"status"`
	Contexts []string `json:"contextos"`
	// Sealed is true when every document of the change is approved as it is.
	Sealed bool `json:"selada"`
	// Stale lists the documents whose approval no longer holds.
	Stale []string `json:"vencidos,omitempty"`
	Docs  []string `json:"documentos"`
	// DependsOn are the changes that must be accepted before this one.
	DependsOn []string `json:"depende_de,omitempty"`
	// Surfaces are what the change touches, as the proposal declares them;
	// the loop dispatches the role that implements each (0002, D18).
	Surfaces []string `json:"superficies,omitempty"`
}

// FieldSurfaces lists, in a proposal, the surfaces the change touches.
const FieldSurfaces = "superficies"

// Surfaces a change can touch: what a role implements.
var Surfaces = []string{"backend", "web", "mobile", "infra"}

// Changes lists the open changes, sorted by id.
func Changes(all []Doc) []Change {
	byID := map[string]*Change{}
	for _, d := range all {
		if d.Change == "" {
			continue
		}
		c := byID[d.Change]
		if c == nil {
			c = &Change{ID: d.Change, Sealed: true}
			byID[d.Change] = c
		}
		c.Docs = append(c.Docs, d.Path)
		if d.Kind == KindChange {
			c.Status = value(d.Front, "status")
			c.Contexts = d.Contexts
			c.DependsOn = d.Front.List(FieldDepends)
			c.Surfaces = d.Front.List(FieldSurfaces)
		}
		switch state, _ := SealOf(d); state {
		case Unsealed:
			c.Sealed = false
		case Stale:
			c.Sealed = false
			c.Stale = append(c.Stale, d.Path)
		}
	}
	out := make([]Change, 0, len(byID))
	for _, id := range sortedKeys(byID) {
		out = append(out, *byID[id])
	}
	return out
}

// SealedFor lists the open changes of a context approved as they are, in the
// order their dependencies allow: what the loop delivers for the context.
func SealedFor(all []Doc, ctx string) ([]string, error) {
	sealed := map[string]bool{}
	for _, c := range Changes(all) {
		if c.Sealed && contains(c.Contexts, ctx) {
			sealed[c.ID] = true
		}
	}
	levels, err := ChangeOrder(all)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, level := range levels {
		for _, id := range level {
			if sealed[id] {
				out = append(out, id)
			}
		}
	}
	return out, nil
}
