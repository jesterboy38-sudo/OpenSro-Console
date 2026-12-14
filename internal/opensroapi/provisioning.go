/*
===========================================================================

provisioning.go - client for the Agent's account-provisioning API

Mirrors apps/server/internal/agent/provisioning/provisioning.go in the
OpenSRO repo:

	POST /v1/accounts                     {"id","password"}  -> 201 account
	GET  /v1/accounts/{id}                                    -> 200 account
	PUT  /v1/accounts/{id}/disabled       {"disabled"}        -> 204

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

// ProvisioningClient talks to the Agent's loopback-only provisioning API.
type ProvisioningClient struct {
	BaseURL string // e.g. "http://127.0.0.1:8789"
	Token   string
	HTTP    *http.Client
}

// Account is the public view of one game account.
type Account struct {
	ID           string `json:"id"`
	CreatedAt    string `json:"createdAt"`
	Disabled     bool   `json:"disabled"`
	BlockReason  string `json:"blockReason,omitempty"`
	BlockUntilMs int64  `json:"blockUntilMs,omitempty"`
}

func newClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second}
}

// CreateAccount adds one new game account.
func (c *ProvisioningClient) CreateAccount(ctx context.Context, id, password string) (Account, error) {
	var account Account
	err := c.call(ctx, http.MethodPost, "/v1/accounts", map[string]string{
		"id": id, "password": password,
	}, &account, http.StatusCreated)
	return account, err
}

// LookupAccount fetches one account's public info.
func (c *ProvisioningClient) LookupAccount(ctx context.Context, id string) (Account, error) {
	var account Account
	err := c.call(ctx, http.MethodGet, "/v1/accounts/"+id, nil, &account, http.StatusOK)
	return account, err
}

// SetDisabled enables or disables an account's ability to log in.
func (c *ProvisioningClient) SetDisabled(ctx context.Context, id string, disabled bool) error {
	return c.call(ctx, http.MethodPut, "/v1/accounts/"+id+"/disabled", map[string]bool{
		"disabled": disabled,
	}, nil, http.StatusNoContent)
}

func (c *ProvisioningClient) call(ctx context.Context, method, path string, body any, out any, wantStatus int) error {
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = newClient()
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
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("call OpenSRO provisioning API: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != wantStatus {
		var apiErr struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&apiErr)
		if apiErr.Message != "" {
			return fmt.Errorf("provisioning API: %s: %s", apiErr.Code, apiErr.Message)
		}
		return fmt.Errorf("provisioning API: unexpected status %d", resp.StatusCode)
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return fmt.Errorf("decode response: %w", err)
		}
	}
	return nil
}
