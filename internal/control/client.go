package control

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// APIError is a non-2xx control response.
type APIError struct {
	StatusCode int
	Kind       string
	Message    string
}

func (e *APIError) Error() string {
	if e.Kind != "" {
		return e.Kind + ": " + e.Message
	}
	return e.Message
}

func New(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Token:   token,
		HTTP: &http.Client{
			Timeout:   30 * time.Second,
			Transport: &http.Transport{Proxy: nil},
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// SetAdminToken updates the token used by subsequent control requests. The TUI
// calls it after a successful rotation.
func (c *Client) SetAdminToken(token string) { c.Token = token }

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var env ErrorEnvelope
		if json.Unmarshal(raw, &env) == nil && env.Error.Message != "" {
			return &APIError{StatusCode: resp.StatusCode, Kind: env.Error.Kind, Message: env.Error.Message}
		}
		return &APIError{StatusCode: resp.StatusCode, Message: fmt.Sprintf("%s: %s", resp.Status, strings.TrimSpace(string(raw)))}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func (c *Client) Health(ctx context.Context) (string, error) {
	var out struct {
		Nonce string `json:"nonce"`
	}
	err := c.do(ctx, http.MethodGet, "/health", nil, &out)
	return out.Nonce, err
}

func (c *Client) Status(ctx context.Context) (*Status, error) {
	var out Status
	err := c.do(ctx, http.MethodGet, "/status", nil, &out)
	return &out, err
}

func (c *Client) Preview(ctx context.Context) (*ReloadPreview, error) {
	var out ReloadPreview
	err := c.do(ctx, http.MethodPost, "/reload/preview", struct{}{}, &out)
	return &out, err
}

func (c *Client) Apply(ctx context.Context, revision, previewHash string) (*ReloadApply, error) {
	var out ReloadApply
	err := c.do(ctx, http.MethodPost, "/reload", map[string]string{
		"store_revision": revision,
		"preview_hash":   previewHash,
	}, &out)
	return &out, err
}

func (c *Client) Test(ctx context.Context, req TestRequest) (*TestResult, error) {
	clone := c.withTimeout(180 * time.Second)
	var out TestResult
	err := clone.do(ctx, http.MethodPost, "/test", req, &out)
	return &out, err
}

func (c *Client) withTimeout(timeout time.Duration) *Client {
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	return &Client{
		BaseURL: c.BaseURL,
		Token:   c.Token,
		HTTP: &http.Client{
			Timeout:       timeout,
			Transport:     httpClient.Transport,
			CheckRedirect: httpClient.CheckRedirect,
		},
	}
}

func (c *Client) ListDatabases(ctx context.Context, req TestRequest) (*DatabaseList, error) {
	// Discovery may have to start an SSM tunnel and authenticate; allow it
	// longer than the ordinary control requests. The caller's context still
	// bounds the operation.
	clone := c.withTimeout(180 * time.Second)
	var out DatabaseList
	err := clone.do(ctx, http.MethodPost, "/databases", req, &out)
	return &out, err
}

func (c *Client) RotateTokens(ctx context.Context) (*TokenRotateResult, error) {
	var out TokenRotateResult
	err := c.do(ctx, http.MethodPost, "/token/rotate", struct{}{}, &out)
	return &out, err
}

func (c *Client) Shutdown(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/shutdown", struct{}{}, nil)
}
