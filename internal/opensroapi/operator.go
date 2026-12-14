/*
===========================================================================

operator.go - client for GameWorld's operator API

Mirrors apps/server/internal/agent/api/operator.go in the OpenSRO repo,
mounted at /internal/operations/player on GameWorld's control listener
(127.0.0.1:8791 by default). Two things that endpoint requires beyond the
bearer token, both satisfied automatically by calling it from the same
machine the way this client does:

  - the connection must be loopback-to-loopback (RemoteAddr and Host both
    127.0.0.1/::1) with no Origin/X-Forwarded-For/Forwarded header
  - a custom header, X-SRO-Local-Diagnostics: 1

Every mutating call carries a random request id so a retried HTTP call
(say, after a network blip) cannot double-apply a silk or item grant -
the server recognizes a repeated id and will not replay it.

===========================================================================
*/
package opensroapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// OperatorClient talks to GameWorld's operator API.
type OperatorClient struct {
	BaseURL      string // e.g. "http://127.0.0.1:8791"
	Token        string
	OperatorName string // recorded in the audit log as who did this
	HTTP         *http.Client
}

// ItemGrant names one item codename and how many to give.
type ItemGrant struct {
	Codename string `json:"codename"`
	Count    uint32 `json:"count"`
}

// LookupCharacter reads a character's current state (the GET side of the
// operator endpoint): used to show the console operator what's actually
// on a character before granting or removing anything.
func (c *OperatorClient) LookupCharacter(ctx context.Context, character string) (json.RawMessage, error) {
	var out json.RawMessage
	query := url.Values{"character": {character}}
	err := c.call(ctx, http.MethodGet, "/internal/operations/player?"+query.Encode(), nil, &out)
	return out, err
}

// GrantItems gives one or more items to a character.
func (c *OperatorClient) GrantItems(ctx context.Context, character, reason string, items []ItemGrant) (json.RawMessage, error) {
	return c.mutate(ctx, operation{
		Character: character,
		Action:    "grant-items",
		Reason:    reason,
		Items:     items,
	})
}

// GrantSilk credits silk to a character's account.
func (c *OperatorClient) GrantSilk(ctx context.Context, character, reason string, amount uint32) (json.RawMessage, error) {
	return c.mutate(ctx, operation{
		Character: character,
		Action:    "grant-silk",
		Reason:    reason,
		Silk:      amount,
	})
}

// Kick ends a character's current session, same as a forced logout.
func (c *OperatorClient) Kick(ctx context.Context, character, reason, clause string) (json.RawMessage, error) {
	return c.mutate(ctx, operation{
		Character: character,
		Action:    "kick",
		Reason:    reason,
		Clause:    clause,
	})
}

// operation is the subset of OpenSRO's PlayerOperation this client knows
// how to fill in; ID and Operator are set by mutate itself.
type operation struct {
	ID          string      `json:"id"`
	Operator    string      `json:"operator"`
	Character   string      `json:"character"`
	Action      string      `json:"action,omitempty"`
	Items       []ItemGrant `json:"items,omitempty"`
	Reason      string      `json:"reason"`
	Silk        uint32      `json:"silk,omitempty"`
	Clause      string      `json:"clause,omitempty"`
	ConsoleRole string      `json:"consoleRole,omitempty"`
}

func (c *OperatorClient) mutate(ctx context.Context, op operation) (json.RawMessage, error) {
	id, err := requestID()
	if err != nil {
		return nil, err
	}
	op.ID = id
	op.Operator = c.OperatorName
	var out json.RawMessage
	err = c.call(ctx, http.MethodPost, "/internal/operations/player", op, &out)
	return out, err
}

func requestID() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate request id: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func (c *OperatorClient) call(ctx context.Context, method, path string, body any, out any) error {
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
	// Required by the server's localDiagnosticsRequest guard, alongside
	// connecting to a literal loopback address with no Origin/forwarding
	// headers (which this client never sets).
	req.Header.Set("X-SRO-Local-Diagnostics", "1")
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("call OpenSRO operator API: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&apiErr)
		if apiErr.Error != "" {
			return fmt.Errorf("operator API: %s", apiErr.Error)
		}
		return fmt.Errorf("operator API: unexpected status %d", resp.StatusCode)
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}
