package baymi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Client is a lightweight Go HTTP client for a running baymi control server.
type Client struct {
	BaseURL string
	HTTP    *http.Client
}

// NewClient creates a Client targeting addr (e.g. "127.0.0.1:8789" or "http://127.0.0.1:8789").
func NewClient(addr string) *Client {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		addr = DefaultAddr
	}
	if !strings.HasPrefix(addr, "http://") && !strings.HasPrefix(addr, "https://") {
		addr = "http://" + addr
	}
	return &Client{
		BaseURL: strings.TrimRight(addr, "/"),
		HTTP:    &http.Client{Timeout: 5 * time.Second},
	}
}

// DefaultClient returns a Client using BLINKT_ADDR (or BAYMI_ADDR) if set, else DefaultAddr.
func DefaultClient() *Client {
	for _, key := range []string{"BAYMI_ADDR", "BLINKT_ADDR"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return NewClient(v)
		}
	}
	return NewClient(DefaultAddr)
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 5 * time.Second}
}

func (c *Client) do(ctx context.Context, method, path string, reqBody, out any) error {
	var body io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return err
	}
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("baymi HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode baymi response: %w", err)
		}
	}
	return nil
}

// SetLease claims or refreshes a Blinkt lease.
func (c *Client) SetLease(ctx context.Context, req LeaseRequest) (LeaseSnapshot, error) {
	var snap LeaseSnapshot
	err := c.do(ctx, http.MethodPost, "/v1/lease", req, &snap)
	return snap, err
}

// TriggerEffect plays a short one-shot animation over the active Blinkt state.
func (c *Client) TriggerEffect(ctx context.Context, req EffectRequest) (EffectSnapshot, error) {
	var snap EffectSnapshot
	err := c.do(ctx, http.MethodPost, "/v1/effect", req, &snap)
	return snap, err
}

// ClearLease releases the lease held by source, returning true if one existed.
func (c *Client) ClearLease(ctx context.Context, source string) (bool, error) {
	var res struct {
		Cleared bool `json:"cleared"`
	}
	err := c.do(ctx, http.MethodDelete, "/v1/lease/"+url.PathEscape(strings.TrimSpace(source)), nil, &res)
	return res.Cleared, err
}

// ClearAll releases all active leases and effects.
func (c *Client) ClearAll(ctx context.Context) error {
	return c.do(ctx, http.MethodDelete, "/v1/leases", nil, nil)
}

// State retrieves the current active owner, active effect, and unexpired leases.
func (c *Client) State(ctx context.Context) (StateSnapshot, error) {
	var snap StateSnapshot
	err := c.do(ctx, http.MethodGet, "/v1/state", nil, &snap)
	return snap, err
}
