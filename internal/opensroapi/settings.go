/*
===========================================================================

settings.go - client for GameWorld's shard-settings API

Mirrors apps/server/internal/platform/settingsapi in the OpenSRO repo,
mounted at /internal/operations/settings/v1 on the same control listener
and operator token as operator.go. This is what backs seasonal event
toggles (SRO_HALLOWEEN_EVENT, SRO_CHRISTMAS_EVENT, SRO_CHRISTMAS_EVENT_MODE,
...) and several mall-adjacent switches (SRO_MALL_AVATARS,
SRO_MALL_EXTRA_GOODS, SRO_MALL_TRANSPORT_SPEED, SRO_MALL_RIDE_SPEED,
SRO_MALL_STARTER_SILK) - all live, no rebuild or restart needed. The
mall's actual item catalogue and prices (which packages exist, what they
cost) are a separate, authored Go source file in the server
(item/commerce/mallcategories.go) and are NOT reachable here; changing
those needs an edit to that file and a rebuild, which is what the updater
(see internal/updater) is for.

Every setting change here goes through the same propose -> approve flow
the server itself defines, using the signed-in console operator's name as
both the proposer and approver (a single-admin setup approves its own
proposals immediately; the server would queue it instead if a deployment
configures a second required approver).

===========================================================================
*/
package opensroapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// SettingsClient talks to GameWorld's shard-settings API.
type SettingsClient struct {
	BaseURL string // e.g. "http://127.0.0.1:8791"
	Token   string
	Staff   string // recorded as who proposed/approved each change
	HTTP    *http.Client
}

const settingsPath = "/internal/operations/settings/v1"

// Setting is one tunable or shard flag as the server reports it. Value
// and Default are `any`, not float64: most settings are numeric or
// on/off, but a mode-style setting (e.g. SRO_CHRISTMAS_EVENT_MODE) is a
// string ("winter", "so_ok_2006") - confirmed against a live server,
// which rejects a client that assumes every setting is a number.
type Setting struct {
	Key     string  `json:"key"`
	Env     string  `json:"env"`
	Group   string  `json:"group"`
	Label   string  `json:"label"`
	Help    string  `json:"help"`
	Kind    string  `json:"kind"`
	Unit    string  `json:"unit"`
	Value   any     `json:"value"`
	Enabled bool    `json:"enabled"`
	Default any     `json:"default"`
	Min     float64 `json:"min"`
	Max     float64 `json:"max"`
}

// List returns every tunable and shard flag the server exposes, read-only.
// The console groups these by Group ("Seasonal events", "Item mall", ...)
// so the UI does not need its own hardcoded list of keys.
func (c *SettingsClient) List(ctx context.Context) ([]Setting, error) {
	var out struct {
		Settings []Setting `json:"settings"`
		Flags    []Setting `json:"flags"`
	}
	if err := c.call(ctx, http.MethodGet, settingsPath, nil, &out); err != nil {
		return nil, err
	}
	return append(out.Settings, out.Flags...), nil
}

// Set proposes a new value for one key and, as the same operator,
// immediately approves it - the common case for a console with one
// admin. Returns "applied" or "queued" (a second approver is required).
func (c *SettingsClient) Set(ctx context.Context, key, to, reason string) (string, error) {
	var proposed struct {
		ID string `json:"id"`
	}
	err := c.call(ctx, http.MethodPost, settingsPath+"/proposals", map[string]string{
		"key": key, "to": to, "reason": reason,
	}, &proposed)
	if err != nil {
		return "", err
	}
	var approved struct {
		Result string `json:"result"`
	}
	err = c.call(ctx, http.MethodPost, settingsPath+"/proposals/"+proposed.ID+"/approve", map[string]string{}, &approved)
	return approved.Result, err
}

func (c *SettingsClient) call(ctx context.Context, method, path string, body any, out any) error {
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	var reader *bytes.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		reader = bytes.NewReader(payload)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-SRO-Local-Diagnostics", "1")
	req.Header.Set("X-OpenSRO-Staff", c.Staff)
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("call OpenSRO settings API: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&apiErr)
		if apiErr.Error.Message != "" {
			return fmt.Errorf("settings API: %s: %s", apiErr.Error.Code, apiErr.Error.Message)
		}
		return fmt.Errorf("settings API: unexpected status %d", resp.StatusCode)
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}
