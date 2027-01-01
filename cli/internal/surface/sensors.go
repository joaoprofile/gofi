package surface

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/joaoprofile/gofi/cli/internal/config"
	"github.com/joaoprofile/gofi/cli/internal/graph/extract/tsjs"
	"github.com/joaoprofile/gofi/cli/internal/pack"
)

// projectCommands are the commands of each stage: loop.sensors first, then
// the backend language's pack (0002, D13); with no pack, test is the test
// section's default task. A command from loop.sensors is read as
// file:line output, the shape compilers and most tools print.
func projectCommands(cfg *config.GofiConfig) (map[string]pack.Command, error) {
	cmds := map[string]pack.Command{}
	if lang := BackendLanguage(cfg); lang != "" {
		p, err := pack.Load(lang)
		if err != nil {
			return nil, err
		}
		if p != nil {
			for stage, c := range p.Sensors {
				cmds[stage] = c.Expand(backendPath(cfg))
			}
		}
	}
	if _, ok := cmds["test"]; !ok {
		if t, ok := cfg.Test.Tasks[cfg.Test.Default]; ok && !strings.HasPrefix(strings.TrimSpace(t.Run), "echo ") {
			cmds["test"] = pack.Command{Run: t.Run, Format: pack.FormatLines}
		}
	}
	if cfg.Loop != nil {
		for stage, s := range cfg.Loop.Sensors {
			// <stage>:<surface> is a UI surface's own: Commands.
			if strings.Contains(stage, ":") {
				continue
			}
			format := s.Format
			if format == "" {
				format = pack.FormatLines
			}
			if err := pack.CheckFormat(format); err != nil {
				return nil, fmt.Errorf("loop.sensors.%s: %w", stage, err)
			}
			cmds[stage] = pack.Command{Run: s.Run, Format: format, Report: s.Report}.Expand(backendPath(cfg))
		}
	}
	return cmds, nil
}

// stages are the stages a surface has commands of its own for; the
// others — the graph, the trace, a security scan — are the project's.
var stages = config.LoopSurfaceStages

// Commands are the sensors of a change by what it touches (0004,
// O7). The backend's pack, with loop.sensors over it, is the backend's: its
// build, static analysis and tests run when the change touches the backend.
// Each UI surface the change touches has its own — the scripts of its
// package.json, or the project's own word in loop.sensors.<stage>:<surface>
// —, under the key <stage>:<surface>: a stage runs every command it has, so
// a change of an API and a screen has both built, analysed and tested, each
// read in its own format. A change that names no surface is sensed as the
// backend, as before.
func Commands(cfg *config.GofiConfig, work string, surfaces []string) (map[string]pack.Command, error) {
	base, err := projectCommands(cfg)
	if err != nil {
		return nil, err
	}
	var uis []config.NamedSurface
	for _, s := range cfg.UISurfaces() {
		if slices.Contains(surfaces, Kind(s.Name)) {
			uis = append(uis, s)
		}
	}
	if len(uis) == 0 {
		return base, nil
	}
	backend := slices.Contains(surfaces, "backend")
	command := func(key string, sc config.Sensor, src string) (pack.Command, error) {
		format := sc.Format
		if format == "" {
			format = pack.FormatLines
		}
		if err := pack.CheckFormat(format); err != nil {
			return pack.Command{}, fmt.Errorf("loop.sensors.%s: %w", key, err)
		}
		return pack.Command{Run: sc.Run, Format: format, Report: sc.Report}.Expand(src), nil
	}
	cmds := map[string]pack.Command{}
	for stage, c := range base {
		if backend || !slices.Contains(stages, stage) {
			cmds[stage] = c
		}
	}
	// A project with no backend says its surface's commands in loop.sensors
	// by the stage alone, as it always did: the project's word for the
	// stage, in the surface's folder, in place of its package.json's.
	own := map[string]bool{}
	if cfg.Backend == nil && cfg.Loop != nil {
		for key, sc := range cfg.Loop.Sensors {
			if !slices.Contains(stages, key) {
				continue
			}
			c, err := command(key, sc, uis[0].Surface.Path)
			if err != nil {
				return nil, err
			}
			cmds[key], own[key] = c, true
		}
	}
	for _, s := range uis {
		for stage, c := range uiSensors(work, s.Surface) {
			if !own[stage] {
				cmds[stage+":"+s.Name] = c
			}
		}
	}
	if cfg.Loop != nil {
		for key, sc := range cfg.Loop.Sensors {
			_, name := config.SurfaceStage(key)
			i := slices.IndexFunc(uis, func(s config.NamedSurface) bool { return s.Name == name })
			if name == "" || i < 0 {
				continue // the stage's own, or a surface this change does not touch
			}
			c, err := command(key, sc, uis[i].Surface.Path)
			if err != nil {
				return nil, err
			}
			cmds[key] = c
		}
	}
	return cmds, nil
}

// LeavesOut are the folders the backend's pack does not read, by stage: the
// screens'. A command the project wrote in loop.sensors may read anything,
// and a Node backend may import what a screen does: neither leaves anything
// out.
func LeavesOut(cfg *config.GofiConfig) map[string][]string {
	lang := BackendLanguage(cfg)
	if cfg.Backend == nil || lang == "" || lang == config.LanguageNodeJS {
		return nil
	}
	p, err := pack.Load(lang)
	if err != nil || p == nil {
		return nil
	}
	parts, err := TreeOf(cfg)
	if err != nil || !parts.Forkable() {
		return nil
	}
	var dirs []string
	for _, s := range cfg.UISurfaces() {
		dir := path.Clean(filepath.ToSlash(s.Surface.Path))
		if dir == "." || strings.HasPrefix(backendPath(cfg)+"/", dir+"/") {
			return nil
		}
		dirs = append(dirs, dir)
	}
	out := map[string][]string{}
	for _, stage := range stages {
		if _, ours := p.Sensors[stage]; !ours {
			continue
		}
		if cfg.Loop != nil {
			if _, theirs := cfg.Loop.Sensors[stage]; theirs {
				continue
			}
		}
		out[stage] = dirs
	}
	return out
}

// uiSensors are the checks a UI surface's own package.json offers: its type
// check, its lint and its tests, run with its package manager in its folder.
// A stage it offers no command for is left out — recorded as not checked,
// never as passed.
func uiSensors(work string, s *config.UISurface) map[string]pack.Command {
	dir := s.Path
	if dir == "" {
		dir = "."
	}
	abs := filepath.Join(work, filepath.FromSlash(dir))
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if b, err := os.ReadFile(filepath.Join(abs, "package.json")); err == nil {
		_ = json.Unmarshal(b, &pkg)
	}
	pm := "npm"
	if l := LockOf(abs); l != "" {
		pm = l
	}
	script := func(names ...string) string {
		for _, n := range names {
			if _, ok := pkg.Scripts[n]; ok {
				return n
			}
		}
		return ""
	}
	in := "cd " + dir + " && "
	cmds := map[string]pack.Command{}
	if sc := script("typecheck", "type-check", "tsc"); sc != "" {
		// tsc places each error — file(line,col): message — whoever runs it.
		cmds["build"] = pack.Command{Run: in + pm + " run " + sc, Format: pack.FormatLines}
	} else if fileExists(filepath.Join(abs, "tsconfig.json")) {
		const tsc = "npx --no-install tsc --noEmit --pretty false"
		checks := []string{tsc}
		// A tsconfig that only points at others checks nothing by itself:
		// each of them is checked.
		if refs := tsjs.References(filepath.Join(abs, "tsconfig.json")); len(refs) > 0 {
			checks = nil
			for _, ref := range refs {
				checks = append(checks, tsc+` -p "`+ref+`"`)
			}
		}
		cmds["build"] = pack.Command{Run: in + strings.Join(checks, " && "), Format: pack.FormatLines}
	}
	if sc := script("lint"); sc != "" {
		cmds["static"] = pack.Command{Run: in + pm + " run " + sc, Format: pack.FormatExit}
	}
	switch {
	case s.Testing == "vitest":
		cmds["test"] = pack.Command{Run: in + "npx --no-install vitest run", Format: pack.FormatExit}
	case script("test") != "":
		cmds["test"] = pack.Command{Run: in + "CI=true " + pm + " run test", Format: pack.FormatExit}
	}
	return cmds
}
