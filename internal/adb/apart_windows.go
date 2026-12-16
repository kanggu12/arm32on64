package adb

import (
	"os/exec"
	"syscall"
)

// apart keeps ctrl+c from adb: a console sends it to every process in it, and adb would end by itself in the middle of the
// part of a restore that nothing stops. Where the work does stop, the context ends adb. A process in a group of its own
// gets no ctrl+c.
func apart(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}
