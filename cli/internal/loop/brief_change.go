package loop

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/joaoprofile/gofi/cli/internal/layout"
	"github.com/joaoprofile/gofi/cli/internal/role"
)

// maxChangeText is how much of the change a brief carries inline: its
// proposal, deltas and design are what every turn works from, and a turn that
// reads them in the brief spends no calls finding them.
const maxChangeText = 40000

// MaxContract is how much of the proposal and the deltas a brief carries.
// They are what must fit, and had no bound: past what a session is started
// with (the engine's shared prompt, MaxShared) the change leaves the prefix
// every turn of the run reads from the cache, and each session writes it
// again. What does not fit is named by requirement, and read by the turn
// that needs it (0004, O2).
const MaxContract = 80000

// leanStages are the stages that do not work from the requirements: the
// delivery writes the commit message from the diff, the learner
// its lesson from the run's findings. They get the proposal and the names of
// the rest — the whole change, up to 40KB, was written to a cache no other
// turn of theirs reads.
var leanStages = []string{"deliver", "learn"}

// changeText is the change a turn works on, its documents inline in the
// order they are read — proposal, deltas, design, tasks — without their
// frontmatter. Past maxChangeText the design and the tasks are named, not
// carried: the requirements are what must fit — up to MaxContract, past which
// a delta is carried to the last requirement that fits and the rest of them
// are named. lean carries the proposal alone and names the rest.
func changeText(work, dir string, lean bool) string {
	if dir == "" {
		return ""
	}
	abs := filepath.Join(work, filepath.FromSlash(dir))
	type doc struct{ rel, body string }
	read := func(rel string) (doc, bool) {
		b, err := os.ReadFile(filepath.Join(abs, filepath.FromSlash(rel)))
		if err != nil {
			return doc{}, false
		}
		return doc{rel, strings.TrimSpace(withoutFrontmatter(string(b)))}, true
	}
	var must, may []doc
	if d, ok := read("proposal.md"); ok {
		must = append(must, d)
	}
	deltas, _ := filepath.Glob(filepath.Join(abs, "deltas", "*.md"))
	sort.Strings(deltas)
	for _, p := range deltas {
		if filepath.Base(p) == "INDEX.md" {
			continue
		}
		if d, ok := read("deltas/" + filepath.Base(p)); ok {
			must = append(must, d)
		}
	}
	for _, rel := range []string{"design.md", "tasks.md"} {
		if d, ok := read(rel); ok {
			may = append(may, d)
		}
	}
	if len(must) == 0 {
		return ""
	}
	var named []string
	if lean {
		for _, d := range append(must[1:], may...) {
			named = append(named, dir+"/"+d.rel)
		}
		if must[0].rel != "proposal.md" {
			named = append([]string{dir + "/" + must[0].rel}, named...)
			must = nil
		} else {
			must = must[:1]
		}
		may = nil
	}
	if len(must) == 0 {
		return fmt.Sprintf("**A mudança** está em `%s/`: %s — leia a §seção que a sua tarefa pede (`gofi show <arquivo>` lista as seções).\n\n", dir, strings.Join(named, ", "))
	}
	var b strings.Builder
	if lean {
		fmt.Fprintf(&b, "**A proposta da mudança** — não precisa abrir este arquivo de `%s/`:\n\n", dir)
	} else {
		fmt.Fprintf(&b, "**A mudança, na íntegra** — é o contrato deste turno; não precisa abrir estes arquivos de `%s/`:\n\n", dir)
	}
	size := 0
	write := func(d doc) {
		fmt.Fprintf(&b, "<documento caminho=\"%s/%s\">\n%s\n</documento>\n\n", dir, d.rel, d.body)
		size += len(d.body)
	}
	for _, d := range must {
		if size+len(d.body) <= MaxContract {
			write(d)
			continue
		}
		fits, out := fitting(d.body, MaxContract-size)
		if fits != "" {
			write(doc{d.rel, fits})
		}
		fmt.Fprintf(&b, "De `%s/%s` não couberam aqui: %s — leia a § que a sua tarefa pede (`gofi show %s/%s` lista as seções).\n\n", dir, d.rel, strings.Join(out, "; "), dir, d.rel)
	}
	var left []string
	for _, d := range may {
		if size+len(d.body) > maxChangeText {
			left = append(left, dir+"/"+d.rel)
			continue
		}
		write(d)
	}
	if len(left) > 0 {
		fmt.Fprintf(&b, "Grande demais para vir aqui: %s — leia a §seção que a sua tarefa pede (`gofi show <arquivo>` lista as seções).\n\n", strings.Join(left, ", "))
	}
	if len(named) > 0 {
		fmt.Fprintf(&b, "O resto da mudança, se a sua tarefa pedir: %s — leia a §seção que ela pede (`gofi show <arquivo>` lista as seções).\n\n", strings.Join(named, ", "))
	}
	return b.String()
}

// ChangeDigest names a change by what a turn works from — the documents
// changeText carries, as they are on disk —, empty when it has none. Two
// runs with the same digest ran the same contract.
func ChangeDigest(work, dir string) string {
	if dir == "" {
		return ""
	}
	abs := filepath.Join(work, filepath.FromSlash(dir))
	files := []string{"proposal.md"}
	deltas, _ := filepath.Glob(filepath.Join(abs, "deltas", "*.md"))
	sort.Strings(deltas)
	for _, p := range deltas {
		files = append(files, "deltas/"+filepath.Base(p))
	}
	files = append(files, "design.md", "tasks.md")
	h := sha256.New()
	found := false
	for _, rel := range files {
		b, err := os.ReadFile(filepath.Join(abs, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		found = true
		fmt.Fprintf(h, "%s\x00%d\x00", rel, len(b))
		h.Write(b)
	}
	if !found {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// withoutFrontmatter is a document's body.
func withoutFrontmatter(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if !strings.HasPrefix(s, "---\n") {
		return s
	}
	if end := strings.Index(s[4:], "\n---"); end >= 0 {
		rest := s[4+end+4:]
		return strings.TrimPrefix(rest, "\n")
	}
	return s
}

// loopReading is what a turn of the loop reads besides the change: it
// replaces the reading list of the role's skill, written for a person's
// session, where nothing comes with the request.
const loopReading = "**O que ler neste turno:** a mudança está acima, inteira. Além dela, só o que a sua tarefa pede: a seção `## Estado atual` da memória do contexto (não o arquivo todo), o código que você vai tocar e o conhecimento que trata dele, por `find` (knowledge, sdk). Não releia o `AGENTS.md`, o índice do conhecimento inteiro nem os protocolos — as leis que valem aqui já estão no seu prompt de sistema.\n\n"

// loopReadingLean is loopReading for a turn that gets the proposal alone.
const loopReadingLean = "**O que ler neste turno:** só o que a sua tarefa pede — o diff, o código que ela cita, a §seção da mudança que faltar. Não releia o `AGENTS.md`, o índice do conhecimento inteiro nem os protocolos — as leis que valem aqui já estão no seu prompt de sistema.\n\n"

// withChange puts the change after the brief's first paragraph — where it
// is the same words for every role of the run, the prefix their turns share
// — and the role's skill after the change, the same words on every turn of
// that role, with the summaries of the SDK it starts from (guides). What
// changes from turn to turn comes after both.
func withChange(brief, work string, s *State, rl role.Role, guides []string) string {
	lean := slices.Contains(leanStages, rl.Contract.Stage)
	reading := loopReading
	if lean {
		reading = loopReadingLean
	}
	return carry(brief, changeText(work, s.ChangeDir, lean), reading, roleText(work, rl, true)+guideText(guides))
}

// sharedText is what withChange puts in a turn that every turn of the run
// carries in the same words: the change and what else to read. Empty for a
// stage that gets the proposal alone, whose words are its own.
func sharedText(work string, s *State, rl role.Role) string {
	if slices.Contains(leanStages, rl.Contract.Stage) {
		return ""
	}
	text := changeText(work, s.ChangeDir, false)
	if text == "" {
		return ""
	}
	return text + loopReading
}

// Unshared is the turn's prompt without what an engine was given apart.
func (t Turn) Unshared() string {
	if t.Shared == "" {
		return t.Prompt
	}
	return strings.Replace(t.Prompt, t.Shared, "", 1)
}

// reviewReading is loopReading for the review of a change not approved yet:
// nothing is written but the review, and what the change is read against is
// the PRD and the living spec.
const reviewReading = "**O que ler neste turno:** a mudança está acima, inteira — não abra esses arquivos. Além dela, só aquilo contra o que o seu papel a confere: o PRD do contexto e a spec viva que o delta altera, pela §seção.\n\n"

// ReviewBrief is a review's turn with the change in it, as a turn of the loop
// carries it: named by path, the documents were the turn's first reads, each
// refused whole by the guard and read again in parts.
func ReviewBrief(brief, work, dir string, rl role.Role) string {
	return carry(brief, changeText(work, dir, false), reviewReading, roleText(work, rl, true))
}

// carry puts the change, what else to read and the role's part after the
// brief's first paragraph.
func carry(brief, text, reading, part string) string {
	if text != "" {
		text += reading
	}
	text += part
	if text == "" {
		return brief
	}
	head, rest, ok := strings.Cut(brief, "\n\n")
	if !ok {
		return brief + "\n\n" + text
	}
	return head + "\n\n" + text + rest
}

// roleText is an internal role's skill, inline. Named by its path, the
// first call of every turn was the Read that loads it — a fresh session
// each turn — and the guard refused a whole-file Read that early. A skill
// that is not installed is named, as before. core leaves out what the skill
// says for a session a person conducts (roleCore).
func roleText(work string, rl role.Role, core bool) string {
	if !rl.Contract.Internal() {
		return ""
	}
	rel := layout.RoleSkill(rl.Name, true)
	b, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(rel)))
	if err != nil {
		return fmt.Sprintf("Siga o papel descrito em %s.\n\n", rel)
	}
	text := strings.TrimSpace(withoutFrontmatter(string(b)))
	if core {
		text = roleCore(text)
	}
	return fmt.Sprintf("**O seu papel, na íntegra** — não precisa abrir `%s`:\n\n<documento caminho=\"%s\">\n%s\n</documento>\n\n", rel, rel, text)
}

// SessionHeading opens the section of a role's skill written for a session a
// person conducts, where nothing comes with the request: what to read before
// anything, the references to open, the report to end with. A turn of the
// loop has the change in its prompt and is told what to read by its brief,
// which said one thing while the skill said another (0004, O2).
const SessionHeading = "## Fora do loop"

// roleCore is a role's skill as a turn of the loop gets it: every section
// but the session's. A skill with no such section is whole.
func roleCore(skill string) string {
	var keep []string
	for _, sec := range sections(skill, "## ") {
		if head, _, _ := strings.Cut(sec, "\n"); strings.TrimSpace(head) == SessionHeading {
			continue
		}
		keep = append(keep, sec)
	}
	return strings.TrimSpace(strings.Join(keep, ""))
}

// sections cuts a document at the headings of one level — "## ", "### " —,
// each part with its heading; what comes before the first is a part too. A
// line inside a code fence is never a heading: a skill's template of a
// document has headings of its own.
func sections(text, level string) []string {
	var out []string
	var cur strings.Builder
	fenced := false
	for _, line := range strings.SplitAfter(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
		}
		if !fenced && strings.HasPrefix(line, level) && cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
		cur.WriteString(line)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// fitting is what of a delta fits in max bytes, cut between requirements —
// its "### " sections —, and the headings of those left out.
func fitting(body string, max int) (fits string, out []string) {
	var b strings.Builder
	for _, sec := range sections(body, "### ") {
		if len(out) == 0 && b.Len()+len(sec) <= max {
			b.WriteString(sec)
			continue
		}
		head, _, _ := strings.Cut(sec, "\n")
		out = append(out, strings.TrimSpace(strings.TrimLeft(head, "# ")))
	}
	return strings.TrimSpace(b.String()), out
}

// guideText names the summaries of the SDK a role starts from. The skills
// named them by the plan's layer, a name no file of an SDK has, and a turn
// that found none read the boilerplates and the full documents of every
// layer before writing a line (0004, §2.5).
func guideText(guides []string) string {
	if len(guides) == 0 {
		return ""
	}
	return fmt.Sprintf("**Comece pelos resumos do SDK:** `%s` — cada um diz quando abrir o boilerplate e o documento completo; fora disso, não abra.\n\n", strings.Join(guides, "`, `"))
}
