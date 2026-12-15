/*
===========================================================================

iconproxy.go - real item-icon thumbnails for the web UI, via Vite

OpenSRO's client-next dev server (ViteAddr, loopback-only, already running
alongside GameWorld/Agent on the same box the console runs on) already
serves every item's icon as a static file at
/assets/images/Media_extracted/icon/<value-with-.ddj-replaced-by-.texture>
- the exact rule apps/client-next/.../native-image-path.ts's nativeImage()
uses. This package fetches that file and decodes it (internal/icondecode)
into a PNG the web UI's <img> tags can show directly. No OpenSRO server
code is touched or modified - this only reads a static file an already-
running dev server serves, the same way a player's browser would.

===========================================================================
*/
package iconproxy

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jesterboy38-sudo/OpenSro-Console/internal/icondecode"
)

const defaultViteAddr = "127.0.0.1:5180"

// Proxy fetches and caches decoded icon PNGs for the life of the process
// (OpenSRO's own game data, icons included, only changes with a server
// restart, so a long-lived cache is the right default here too).
type Proxy struct {
	viteAddr string
	http     *http.Client

	mu    sync.RWMutex
	cache map[string][]byte // normalized icon value -> PNG bytes
}

func New(viteAddr string) *Proxy {
	if viteAddr == "" {
		viteAddr = defaultViteAddr
	}
	return &Proxy{
		viteAddr: viteAddr,
		http:     &http.Client{Timeout: 8 * time.Second},
		cache:    make(map[string][]byte),
	}
}

// normalize mirrors native-image-path.ts/icon.ts: lowercase, backslashes
// to forward slashes, and the game's own ".ddj" extension dropped (the
// published URL always ends ".texture" instead).
func normalize(iconValue string) string {
	v := strings.ToLower(strings.ReplaceAll(iconValue, "\\", "/"))
	v = strings.TrimSuffix(v, ".ddj")
	return strings.Trim(v, "/")
}

// PNGFor returns the PNG-encoded bytes of an item's icon, fetching and
// decoding it on first use and caching the result.
func (p *Proxy) PNGFor(ctx context.Context, iconValue string) ([]byte, error) {
	key := normalize(iconValue)
	if key == "" {
		return nil, fmt.Errorf("iconproxy: empty icon value")
	}

	p.mu.RLock()
	cached, ok := p.cache[key]
	p.mu.RUnlock()
	if ok {
		return cached, nil
	}

	url := "http://" + p.viteAddr + "/assets/images/Media_extracted/icon/" + key + ".texture"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("iconproxy: build request: %w", err)
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("iconproxy: fetch %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("iconproxy: %s returned %s", url, resp.Status)
	}
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, fmt.Errorf("iconproxy: read %s: %w", url, err)
	}

	img, err := icondecode.Decode(payload)
	if err != nil {
		return nil, fmt.Errorf("iconproxy: decode %s: %w", key, err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("iconproxy: encode %s as PNG: %w", key, err)
	}

	p.mu.Lock()
	p.cache[key] = buf.Bytes()
	p.mu.Unlock()
	return buf.Bytes(), nil
}
