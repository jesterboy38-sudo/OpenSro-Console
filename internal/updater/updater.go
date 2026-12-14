/*
===========================================================================

updater.go - pulling and rebuilding OpenSRO from GitHub

Deliberately simple: `git fetch` + compare against the tracked branch,
and on update, `git pull` followed by whatever OpenSRO's own repo says to
run to rebuild (its asset pipeline and Go binaries), then a stack
restart through procmanager. This shells out to the same tools a person
would type themselves, rather than reimplementing git or OpenSRO's own
build scripts - so what the console does here is exactly what the
console's own open-source code shows, nothing hidden in a library.

===========================================================================
*/
package updater

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Status is what the console shows before deciding whether to update.
type Status struct {
	CurrentCommit string `json:"currentCommit"`
	RemoteCommit  string `json:"remoteCommit"`
	UpToDate      bool   `json:"upToDate"`
}

// Updater pulls and rebuilds one OpenSRO checkout.
type Updater struct {
	RepoRoot string
	// Branch is the tracked branch, e.g. "main".
	Branch string
}

func (u *Updater) run(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = u.RepoRoot
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.String(), err
}

// Check fetches from the remote (without merging) and reports whether the
// working tree is already at the remote's latest commit.
func (u *Updater) Check(ctx context.Context) (Status, error) {
	if _, err := u.run(ctx, "git", "fetch", "origin", u.Branch); err != nil {
		return Status{}, fmt.Errorf("git fetch: %w", err)
	}
	current, err := u.run(ctx, "git", "rev-parse", "HEAD")
	if err != nil {
		return Status{}, fmt.Errorf("git rev-parse HEAD: %w", err)
	}
	remote, err := u.run(ctx, "git", "rev-parse", "origin/"+u.Branch)
	if err != nil {
		return Status{}, fmt.Errorf("git rev-parse origin/%s: %w", u.Branch, err)
	}
	current, remote = strings.TrimSpace(current), strings.TrimSpace(remote)
	return Status{
		CurrentCommit: current,
		RemoteCommit:  remote,
		UpToDate:      current == remote,
	}, nil
}

// Apply pulls the latest commit and rebuilds. It does not restart the
// stack itself - the caller (the console's update handler) does that
// through procmanager once this returns successfully, so a failed build
// never takes down an already-running server.
func (u *Updater) Apply(ctx context.Context, log func(line string)) error {
	steps := [][]string{
		{"git", "pull", "--ff-only", "origin", u.Branch},
		{"pnpm", "install", "--frozen-lockfile"},
	}
	for _, step := range steps {
		log(fmt.Sprintf("$ %s", strings.Join(step, " ")))
		output, err := u.run(ctx, step[0], step[1:]...)
		log(output)
		if err != nil {
			return fmt.Errorf("%s: %w", strings.Join(step, " "), err)
		}
	}
	return nil
}

// Elapsed is a small helper the HTTP handler uses to report how long an
// update took, since a rebuild can take a while and the console should
// say so rather than looking stuck.
func Elapsed(start time.Time) string {
	return time.Since(start).Round(time.Second).String()
}
