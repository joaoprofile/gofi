// Package stage is what gofi checks of a run by itself, without a model: the
// architecture the change holds to (graph), what it may not touch (integrity)
// and the code and tests its contract asks for (trace). Each is a stage of the
// loop's sensors, run as a gofi command that writes what it refused in SARIF.
package stage

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Refusal is one thing a gofi stage refused, where it is.
type Refusal struct {
	Rule, Message, URI, Symbol string
	Line                       int
}

// WriteSARIF writes what a gofi stage refused as SARIF 2.1, the format the
// sensor stages are read in: an error each, at its file and line, and its
// symbol when it has one.
func WriteSARIF(file, tool string, results []Refusal) error {
	type logical struct {
		FullyQualifiedName string `json:"fullyQualifiedName"`
	}
	type location struct {
		Physical struct {
			Artifact struct {
				URI string `json:"uri"`
			} `json:"artifactLocation"`
			Region struct {
				StartLine int `json:"startLine,omitempty"`
			} `json:"region"`
		} `json:"physicalLocation"`
		Logical []logical `json:"logicalLocations,omitempty"`
	}
	type result struct {
		RuleID  string `json:"ruleId"`
		Level   string `json:"level"`
		Message struct {
			Text string `json:"text"`
		} `json:"message"`
		Locations []location `json:"locations"`
	}
	out := []result{}
	for _, r := range results {
		res := result{RuleID: r.Rule, Level: "error"}
		res.Message.Text = r.Message
		var loc location
		loc.Physical.Artifact.URI, loc.Physical.Region.StartLine = r.URI, r.Line
		if r.Symbol != "" {
			loc.Logical = []logical{{FullyQualifiedName: r.Symbol}}
		}
		res.Locations = []location{loc}
		out = append(out, res)
	}
	doc := map[string]any{
		"version": "2.1.0",
		"$schema": "https://json.schemastore.org/sarif-2.1.0.json",
		"runs":    []any{map[string]any{"tool": map[string]any{"driver": map[string]any{"name": tool}}, "results": out}},
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, append(data, '\n'), 0o644)
}
