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
game client resolves to a served game-archive image, a GPU texture
container rather than something a plain <img> tag can show as-is). This
package passes the value through as-is; internal/icondecode and
internal/iconproxy do the actual decode-and-serve work for the web UI.

Category and level, like the old ItemGiver tool's filters, are both
derived client-side from fields sro-item-catalog already emits - nothing
here (or in OpenSRO itself) needed extending to get them:
  - Category comes from typeFlags, which packs the native item's
    TypeID1..4 the same way RefItemData does (see OpenSRO's own
    equiproster.go TypeFlags() doc comment); categoryOf below mirrors the
    old tool's TypeID2/TypeID3 -> category table exactly (verified
    against its app.py source).
  - Level comes from the quad requirement arrays (requirementTypes/
    requirementValues): slot 0 holds the character-level requirement
    when requirementTypes[0] == 1 (confirmed against OpenSRO's own
    itemrefs.go comment: "CH heavy [1,-1,-1,-1]/[35,0,0,0]"), matching
    the old tool's ReqLevel1 SQL column one for one.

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

	TypeFlags         uint16   `json:"typeFlags"`
	RequirementTypes  [4]int64 `json:"requirementTypes"`
	RequirementValues [4]int64 `json:"requirementValues"`

	// Category and Level are derived once at load time (see categoryOf/
	// levelOf below), not re-decoded on every search - the picker filters
	// on these directly.
	Category string `json:"category"`
	Level    int    `json:"level"`
}

// categoryOf mirrors the old ItemGiver tool's category_of(): TypeID2/
// TypeID3, unpacked from the packed typeFlags word (TID1<<2 | TID2<<5 |
// TID3<<7 | TID4<<11 - OpenSRO's own equiproster.go TypeFlags()).
func categoryOf(typeFlags uint16) string {
	tid2 := int((typeFlags >> 5) & 0x3)
	tid3 := int((typeFlags >> 7) & 0xf)
	switch tid2 {
	case 1:
		switch tid3 {
		case 1, 9:
			return "Garment"
		case 2, 10:
			return "Protector"
		case 3, 11:
			return "Armor"
		case 4:
			return "Shield"
		case 5, 12:
			return "Accessory"
		case 6:
			return "Weapon"
		case 7:
			return "Job / trade item"
		case 13, 14:
			return "Avatar"
		default:
			return "Equipment"
		}
	case 2:
		return "Pet / transport"
	case 3:
		switch tid3 {
		case 1, 2:
			return "Potion / cure"
		case 10, 11:
			return "Alchemy / elixir"
		default:
			return "Consumable / other"
		}
	default:
		return "Other"
	}
}

// Categories lists every category categoryOf can return, in the same
// order the old tool's filter dropdown used (CATEGORIES in app.py),
// "All items" first for a picker's "no filter" option.
var Categories = []string{
	"All items", "Weapon", "Shield", "Armor", "Protector", "Garment", "Accessory", "Avatar",
	"Job / trade item", "Pet / transport", "Potion / cure", "Alchemy / elixir", "Consumable / other",
}

// levelOf returns the item's required character level, or 0 if it has
// none - slot 0 of the quad requirement arrays when its type is 1.
func levelOf(types, values [4]int64) int {
	if types[0] == 1 {
		return int(values[0])
	}
	return 0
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
	for i := range items {
		items[i].Category = categoryOf(items[i].TypeFlags)
		items[i].Level = levelOf(items[i].RequirementTypes, items[i].RequirementValues)
	}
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

// SearchFilter narrows Search beyond the free-text query. A zero value
// (empty Category, both levels 0) matches everything - the old tool's
// "All items" / no level range.
type SearchFilter struct {
	Category string
	MinLevel int
	MaxLevel int // 0 means "no upper bound"
}

// Search returns up to limit items whose name or codename contains query
// (case-insensitive, substring) and that pass filter, plus the total
// number of matches. An empty query returns the first `limit` items
// (alphabetically by name) rather than the whole multi-thousand-row
// catalog, so an freshly opened picker isn't a wall of everything at
// once.
func (c *Catalog) Search(ctx context.Context, query string, limit int, filter SearchFilter) (matches []Item, total int, err error) {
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
		if filter.Category != "" && filter.Category != "All items" && item.Category != filter.Category {
			continue
		}
		if filter.MinLevel > 0 && item.Level < filter.MinLevel {
			continue
		}
		if filter.MaxLevel > 0 && item.Level > filter.MaxLevel {
			continue
		}
		total++
		if len(matches) < limit {
			matches = append(matches, item)
		}
	}
	return matches, total, nil
}
