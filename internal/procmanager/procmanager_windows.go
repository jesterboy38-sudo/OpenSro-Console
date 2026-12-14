//go:build windows

package procmanager

import (
	"bytes"
	"fmt"
	"os/exec"
	"strconv"
)

func processAlive(pid int) bool {
	// There is no portable "does this PID exist" check in the standard
	// library on Windows short of asking the OS itself; tasklist's exit
	// code is unreliable across locales, so this reads whether it
	// actually printed a row for the PID instead.
	cmd := exec.Command("tasklist", "/FI", "PID eq "+strconv.Itoa(pid), "/NH")
	output, err := cmd.Output()
	if err != nil {
		return false
	}
	return len(bytes.TrimSpace(output)) > 0 && !bytes.Contains(output, []byte("No tasks"))
}

func killTree(pid int) error {
	cmd := exec.Command("taskkill", "/PID", strconv.Itoa(pid), "/T", "/F")
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("taskkill: %w (%s)", err, string(output))
	}
	return nil
}

func detachProcessGroup(cmd *exec.Cmd) {
	// pnpm/node on Windows do not need the POSIX process-group dance;
	// killTree's taskkill /T already walks the whole child tree by PID.
}
