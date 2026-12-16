//go:build !windows

package adb

import (
	"os/exec"
	"syscall"
)

// apart keeps ctrl+c from adb: a terminal sends it to every process in front of it, and adb would end by itself in the
// middle of the part of a restore that nothing stops. Where the work does stop, the context ends adb.
func apart(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }
