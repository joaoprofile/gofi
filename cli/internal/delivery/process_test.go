package delivery

import (
	"os"
	"path/filepath"
	"testing"
)

// The agents of a run call the gofi that supervises it, first on their PATH.
func TestTheAgentsCallTheGofiThatSupervisesThem(t *testing.T) {
	t.Setenv("PATH", "/usr/bin")
	AgentsCallThisGofi()
	AgentsCallThisGofi()
	exe, _ := os.Executable()
	exe, _ = filepath.EvalSymlinks(exe)
	want := filepath.Dir(exe) + string(os.PathListSeparator) + "/usr/bin"
	if os.Getenv("PATH") != want {
		t.Errorf("PATH = %q, want %q", os.Getenv("PATH"), want)
	}
}
