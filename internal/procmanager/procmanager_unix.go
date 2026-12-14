//go:build !windows

package procmanager

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

func processAlive(pid int) bool {
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	// Signal 0 does no actual signaling; it only reports whether the
	// process exists and is ours to signal.
	return process.Signal(syscall.Signal(0)) == nil
}

func killTree(pid int) error {
	// Negative pid targets the whole process group, which detachProcessGroup
	// below placed this tree's own group leader into.
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		return fmt.Errorf("SIGTERM process group: %w", err)
	}
	return nil
}

func detachProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
