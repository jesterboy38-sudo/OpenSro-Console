/*
===========================================================================

bootsettings.go - the shard rules GameWorld only reads once, at boot

The live "Seasonal & mall" tab (internal/opensroapi/settings.go) only
lists what GameWorld's own settings API exposes - and that API only
covers its `internal/game/tunables.Registry` ("Live" class): settings a
running GameWorld re-reads per action, with no restart needed. Seasonal
events (SRO_CHRISTMAS_EVENT, SRO_HALLOWEEN_EVENT, ...) are a different,
larger table - `internal/config/shardsettings.Registry` in OpenSRO's own
repo - read straight from the process environment exactly once, at boot
(see each service's own wiring_*.go, e.g. sro-gameworld/wiring_christmas.go:
"Reads the switch, the UTC window and the mode once at boot"). There is
no live API for these at all; changing one always means a restart.

This package is a hand-maintained mirror of the subset of that table
worth exposing here - the settings an operator actually wants to flip
occasionally (seasonal events first), not the full several-hundred-row
table. It WILL drift if OpenSRO adds, renames or removes one of these
keys; the fix on drift is the same one-line edit as adding a new entry
below, checked against the real source of truth: OpenSRO's own
apps/server/internal/config/shardsettings/shardsettings.go.

Values live in apps/server/config/local.env (the file `pnpm local`
reads before starting anything - see scripts/local/run.mjs's own
doc comment) as plain KEY=VALUE lines; Read/Write only touch that file,
in place, preserving every line this package doesn't know about. This
is config-file editing, not a change to OpenSRO's own code.

===========================================================================
*/
package bootsettings

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Setting is one boot-time-only shard rule worth surfacing here.
type Setting struct {
	Env     string `json:"env"`
	Group   string `json:"group"`
	Label   string `json:"label"`
	Help    string `json:"help"`
	Default string `json:"default"`
}

// Registry is this project's hand-maintained mirror of the
// restart-required settings worth exposing - see the file doc comment
// for why this can't be fetched live, and the drift risk of hardcoding
// it. Checked against OpenSRO's shardsettings.go as of 2026-12-14.
var Registry = []Setting{
	{
		Env: "SRO_CHRISTMAS_EVENT", Group: "Seasonal events", Default: "off",
		Label: "Christmas event",
		Help:  "On/off switch. Needs SRO_CHRISTMAS_EVENT_WINDOW set to a valid window or the event stays off even when this is on.",
	},
	{
		Env: "SRO_CHRISTMAS_EVENT_WINDOW", Group: "Seasonal events", Default: "",
		Label: "Christmas event window",
		Help:  `UTC window as "START/END" in RFC3339, e.g. 2026-12-14T00:00:00Z/2027-01-07T00:00:00Z.`,
	},
	{
		Env: "SRO_CHRISTMAS_EVENT_MODE", Group: "Seasonal events", Default: "winter",
		Label: "Christmas event mode",
		Help:  `"winter" (the usual decorated event) or "so_ok_2006" (So-Ok's Christmas Gift variant).`,
	},
	{
		Env: "SRO_CHRISTMAS_WEEKLY_GIFTS", Group: "Seasonal events", Default: "off",
		Label: "Christmas weekly gifts", Help: "Adds a rotating weekly gift on top of the base Christmas event.",
	},
	{
		Env: "SRO_CHRISTMAS_SOOK_BOX_CHANCE", Group: "Seasonal events", Default: "1.5",
		Label: "So-Ok box chance", Help: "So-Ok Christmas Gift's box drop chance, percent.",
	},
	{
		Env: "SRO_CHRISTMAS_SOOK_GIFTS", Group: "Seasonal events", Default: "",
		Label: "So-Ok gift table", Help: "So-Ok Christmas Gift's gift list, e.g. ITEM_ETC_HP_POTION_01=1.",
	},
	{
		Env: "SRO_CHRISTMAS_REWARD_STACKS", Group: "Seasonal events", Default: "off",
		Label: "Christmas reward stack size", Help: "Raises the winter rewards' stack caps when on.",
	},
	{
		Env: "SRO_HALLOWEEN_EVENT", Group: "Seasonal events", Default: "off",
		Label: "Halloween event",
		Help:  "On/off switch. Needs SRO_HALLOWEEN_EVENT_WINDOW set to a valid window or the event stays off even when this is on.",
	},
	{
		Env: "SRO_HALLOWEEN_EVENT_WINDOW", Group: "Seasonal events", Default: "",
		Label: "Halloween event window",
		Help:  `UTC window as "START/END" in RFC3339, e.g. 2026-10-31T00:00:00Z/2026-11-02T00:00:00Z.`,
	},
}

var lineRE = regexp.MustCompile(`(?m)^[ \t]*([A-Za-z_][A-Za-z0-9_]*)[ \t]*=(.*)$`)

// localEnvPath is apps/server/config/local.env under the given OpenSRO
// server directory - the exact file scripts/local/run.mjs reads.
func localEnvPath(openSROServerDir string) string {
	return filepath.Join(openSROServerDir, "config", "local.env")
}

// Current reads local.env and returns each Registry setting's current
// value (its Default if the key is absent or commented out).
func Current(openSROServerDir string) (map[string]string, error) {
	values := map[string]string{}
	for _, s := range Registry {
		values[s.Env] = s.Default
	}
	raw, err := os.ReadFile(localEnvPath(openSROServerDir))
	if err != nil {
		if os.IsNotExist(err) {
			return values, nil
		}
		return nil, fmt.Errorf("bootsettings: read local.env: %w", err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		m := lineRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		key := m[1]
		if _, known := values[key]; known {
			values[key] = strings.TrimSpace(m[2])
		}
	}
	return values, nil
}

// Set writes one key=value pair into local.env: replacing an existing
// uncommented line for that key in place, or appending a new one under
// a "console-managed settings" marker section if the key isn't present
// yet. Every other line in the file is left untouched, byte for byte -
// this never goes through a shell redirection or external command (the
// exact bug that corrupted this file once already: a `cmd`/`ssh` pipe
// re-encoded a plain-ASCII append as UTF-16, which OpenSRO's own
// env-reading code then rejected as "a string without null bytes").
func Set(openSROServerDir, key, value string) error {
	known := false
	for _, s := range Registry {
		if s.Env == key {
			known = true
			break
		}
	}
	if !known {
		return fmt.Errorf("bootsettings: %q is not in the registry this console exposes", key)
	}

	path := localEnvPath(openSROServerDir)
	raw, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("bootsettings: read local.env: %w", err)
	}
	lines := strings.Split(string(raw), "\n")

	replaced := false
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		m := lineRE.FindStringSubmatch(line)
		if m != nil && m[1] == key {
			lines[i] = key + "=" + value
			replaced = true
			break
		}
	}
	if !replaced {
		marker := "# --- console-managed settings (internal/bootsettings) ---"
		if !strings.Contains(string(raw), marker) {
			lines = append(lines, "", marker)
		}
		lines = append(lines, key+"="+value)
	}

	// os.WriteFile writes exactly these bytes, UTF-8/ASCII as given - no
	// shell, no redirection, no console codepage in the way.
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		return fmt.Errorf("bootsettings: write local.env: %w", err)
	}
	return nil
}
