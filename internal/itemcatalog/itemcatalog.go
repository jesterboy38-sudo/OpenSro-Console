/*
===========================================================================

itemcatalog.go - the searchable item picker's data source

The "Grant item" form used to be a bare codename text box, which meant
remembering every item's exact internal name. This package backs a
searchable picker instead, by running OpenSRO's own sro-item-catalog tool
(apps/server/cmd/tools/sro-item-catalog) against the live checkout and
caching its output in memory.

Deliberately not reimplemented here: that tool already reads OpenSRO's
textdata the same way the server and its GM command composer do. Parsing
itemdata*.txt/textdataname.txt ourselves would drift out of sync the
moment OpenSRO's own column layout changes; shelling out to the real tool
can't drift, because it IS the real tool.

Icons: each item carries OpenSRO's own `icon` value (the same string the
game client resolves to a served game-archive image), but that image is a
GPU texture container (NTX/.texture), not a format a plain <img> tag can
show. This package passes the value through as-is; nothing here decodes
it. The web UI currently shows name + codename only, no thumbnail.

===========================================================================
*/
package itemcatalog

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"
)

// Item is one entry from OpenSRO's own item reference catalog.
type Item struct {
	ID       uint32 `json:"id"`
	Codename string `json:"codename"`
	Name     string `json:"name"`
	Icon     string `json:"icon"`
	MaxStack uint32 `json:"maxStack"`
}

// Catalog loads and caches the item list for the life of the process.
// OpenSRO's own game data only changes with a server restart (new
// textdata is loaded at GameWorld startup), so a long-lived cache here is
// the right default; Refresh forces a reload for the rare case someone
// wants the console to pick up new data without restarting it too.
type Catalog struct {
	// ServerDir is the OpenSRO checkout's apps/server directory - the Go
	// module root sro-item-catalog lives under.
	ServerDir string

	mu       sync.RWMutex
	items    []Item
	loadedAt time.Time
	loadErr  error
}

// New returns a Catalog that has not loaded anything yet; the first
// Search (or an explicit Refresh) triggers the load.
func New(serverDir string) *Catalog {
	return &Catalog{ServerDir: serverDir}
}

// Status reports whether the catalog has loaded, when, how many items it
// holds, and the last load error if any - for a small status line in the
// UI rather than a silent empty list.
type Status struct {
	Loaded    bool      `json:"loaded"`
	ItemCount int       `json:"itemCount"`
	LoadedAt  time.Time `json:"loadedAt,omitempty"`
	Error     string    `json:"error,omitempty"`
}

func (c *Catalog) Status() Status {
	c.mu.RLock()
	defer c.mu.RUnlock()
	status := Status{Loaded: len(c.items) > 0, ItemCount: len(c.items), LoadedAt: c.loadedAt}
	if c.loadErr != nil {
		status.Error = c.loadErr.Error()
	}
	return status
}

func (c *Catalog) ensureLoaded(ctx context.Context) error {
	c.mu.RLock()
	attempted := len(c.items) > 0 || c.loadErr != nil
	c.mu.RUnlock()
	if attempted {
		c.mu.RLock()
		defer c.mu.RUnlock()
		return c.loadErr
	}
	return c.Refresh(ctx)
}

// Refresh re-runs sro-item-catalog and replaces the cached list. It's a
// `go run`, which compiles the tool against the full server module on
// first use - expect this to take real seconds the first time (longer if
// OpenSRO's own build cache is cold) and to be fast on later calls.
func (c *Catalog) Refresh(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "go", "run", "./cmd/tools/sro-item-catalog")
	cmd.Dir = c.ServerDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	if runErr != nil {
		wrapped := fmt.Errorf("run sro-item-catalog: %w (%s)", runErr, strings.TrimSpace(stderr.String()))
		c.mu.Lock()
		c.loadErr = wrapped
		c.mu.Unlock()
		return wrapped
	}

	var payload struct {
		Items []Item `json:"items"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		wrapped := fmt.Errorf("decode sro-item-catalog output: %w", err)
		c.mu.Lock()
		c.loadErr = wrapped
		c.mu.Unlock()
		return wrapped
	}

	items := payload.Items
	sort.Slice(items, func(i, j int) bool {
		if items[i].Name != items[j].Name {
			return items[i].Name < items[j].Name
		}
		return items[i].Codename < items[j].Codename
	})

	c.mu.Lock()
	c.items = items
	c.loadedAt = time.Now()
	c.loadErr = nil
	c.mu.Unlock()
	return nil
}

// Search returns up to limit items whose name or codename contains query
// (case-insensitive, substring), plus the total number of matches. An
// empty query returns the first `limit` items (alphabetically by name)
// rather than the whole multi-thousand-row catalog, so an freshly opened
// picker isn't a wall of everything at once.
func (c *Catalog) Search(ctx context.Context, query string, limit int) (matches []Item, total int, err error) {
	if err := c.ensureLoaded(ctx); err != nil {
		return nil, 0, err
	}
	// 500 is a safety cap (serializing the full ~8,500-item catalog on
	// every keystroke of an empty query would be wasteful), not a
	// deliberate "narrow your search" nudge - a real search term almost
	// never matches more than a few hundred rows, and the UI scrolls
	// through whatever comes back rather than truncating it with a
	// "keep typing" prompt.
	if limit <= 0 || limit > 500 {
		limit = 300
	}

	query = strings.ToLower(strings.TrimSpace(query))

	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, item := range c.items {
		if query != "" &&
			!strings.Contains(strings.ToLower(item.Name), query) &&
			!strings.Contains(strings.ToLower(item.Codename), query) {
			continue
		}
		total++
		if len(matches) < limit {
			matches = append(matches, item)
		}
	}
	return matches, total, nil
}
