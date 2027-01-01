//go:build windows

package sensor

import "os/exec"

// ownGroup leaves the command as it is on Windows: a stage that is cut has
// its process killed, and its pipes closed after waitDelay.
func ownGroup(*exec.Cmd) {}
