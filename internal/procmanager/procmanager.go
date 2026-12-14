/*
===========================================================================

procmanager.go - starting, stopping and checking the OpenSRO dev stack

v1 scope, honestly stated: OpenSRO's own `pnpm local` (scripts/local/run.mjs)
already orchestrates the Agent, GameWorld and Vite edge as one unit - it
builds the Go binaries fresh and wires their env vars itself. Rather than
reimplement that orchestration here (and risk drifting out of sync with
it), this manager supervises `pnpm local` as a single process tree for
start/stop, and reports status for each of the three components
separately by checking whether each one's port is actually accepting
connections - which is what a player or the console operator actually
cares about, and stays correct even if OpenSRO's own run.mjs changes
internally.

A future version could start the three Go/Vite processes independently
for true per-process restart; that is real added scope, not a quick
follow-up, so it is left as an open TODO rather than half-built here.

===========================================================================
*/
package procmanager

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// Component is one part of the stack this reports status for.
type Component struct {
	Name string `json:"name"`
	Addr string `json:"addr"`
	Up   bool   `json:"up"`
}

// Manager supervises the OpenSRO dev stack on this machine.
type Manager struct {
	// OpenSROServerDir is the apps/server directory `pnpm local` is run
	// from (the OpenSRO repo's module root for the Go side); the pnpm
	// workspace itself is one level up, matching how the repo's own
	// scripts expect to be invoked from the server module.
	OpenSROServerDir string
	// RepoRoot is the OpenSRO checkout's top-level directory (the pnpm
	// workspace root), used for `pnpm local` and for the updater's git
	// operations.
	RepoRoot string

	// Ports to probe for status, in display order.
	AgentAddr     string // default 127.0.0.1:8787
	GameWorldAddr string // default 127.0.0.1:8788
	ViteAddr      string // default 127.0.0.1:5180

	mu      sync.Mutex
	cmd     *exec.Cmd
	pidFile string
}

// New builds a Manager with OpenSRO's own defaults, and remembers where to
// keep a pidfile across the control-agent's own restarts (so "is it
// running" survives the console agent itself being restarted).
func New(repoRoot, serverDir, stateDir string) *Manager {
	return &Manager{
		RepoRoot:         repoRoot,
		OpenSROServerDir: serverDir,
		AgentAddr:        "127.0.0.1:8787",
		GameWorldAddr:    "127.0.0.1:8788",
		ViteAddr:         "127.0.0.1:5180",
		pidFile:          filepath.Join(stateDir, "pnpm-local.pid"),
	}
}

// Status checks each component's port directly; it does not depend on
// knowing the process's PID, so it is accurate even if the stack was
// started outside this console (e.g. by hand, or by the scheduled
// task/systemd unit pattern described in the project's own notes).
func (m *Manager) Status(ctx context.Context) []Component {
	check := func(name, addr string) Component {
		dialer := net.Dialer{Timeout: 2 * time.Second}
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
		}
		return Component{Name: name, Addr: addr, Up: err == nil}
	}
	return []Component{
		check("Agent", m.AgentAddr),
		check("GameWorld", m.GameWorldAddr),
		check("Vite edge", m.ViteAddr),
	}
}

// Start launches `pnpm local` if it is not already running (checked by
// pidfile + whether that PID is still alive), detached from this
// process's own lifetime so restarting the console agent does not take
// the game server down with it.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if pid, alive := m.readPid(); alive {
		return fmt.Errorf("already running (pid %d)", pid)
	}

	cmd := exec.CommandContext(context.Background(), "pnpm", "local") // intentionally detached context, not ctx
	cmd.Dir = m.RepoRoot
	cmd.Env = os.Environ()
	cmd.Stdout = nil
	cmd.Stderr = nil
	detachProcessGroup(cmd)

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start pnpm local: %w", err)
	}
	m.cmd = cmd
	if err := os.MkdirAll(filepath.Dir(m.pidFile), 0o700); err == nil {
		_ = os.WriteFile(m.pidFile, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600)
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}

// Stop ends the supervised process tree. On Windows this uses taskkill
// /T to take the whole tree (pnpm -> node -> the Go binaries) with it,
// since Go's own Process.Kill only signals the single PID it holds.
func (m *Manager) Stop(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	pid, alive := m.readPid()
	if !alive {
		return fmt.Errorf("not running")
	}
	if err := killTree(pid); err != nil {
		return fmt.Errorf("stop pid %d: %w", pid, err)
	}
	_ = os.Remove(m.pidFile)
	m.cmd = nil
	return nil
}

func (m *Manager) readPid() (int, bool) {
	data, err := os.ReadFile(m.pidFile)
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		return 0, false
	}
	return pid, processAlive(pid)
}

// processAlive, killTree and detachProcessGroup are platform-specific
// (procmanager_unix.go / procmanager_windows.go): Windows has no POSIX
// signals, and only `taskkill /T` reliably takes a whole process tree
// (pnpm -> node -> the Go binaries) down together.
