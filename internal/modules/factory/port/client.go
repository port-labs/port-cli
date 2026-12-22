package port

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/port-labs/port-cli/internal/useragent"
)

type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("port api %d: %s", e.Status, e.Message)
	}
	if e.Code != "" {
		return fmt.Sprintf("port api %d: %s", e.Status, e.Code)
	}
	return fmt.Sprintf("port api %d", e.Status)
}

type Client struct {
	apiURL string
	tokens TokenSource
	http   *http.Client
}

// Tokens go to this host only, so it must be https unless it's the local machine.
func NewClient(apiURL string, tokens TokenSource) (*Client, error) {
	apiURL, err := parseAPIURL(apiURL)
	if err != nil {
		return nil, err
	}
	return &Client{
		apiURL: apiURL,
		tokens: tokens,
		http:   newHTTPClient(),
	}, nil
}

// Never follow redirects, so credentials can't be replayed to another host.
func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func parseAPIURL(apiURL string) (string, error) {
	u, err := url.Parse(apiURL)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid Port API URL %q", apiURL)
	}
	switch u.Scheme {
	case "https":
		return strings.TrimRight(apiURL, "/"), nil
	case "http":
		if host := u.Hostname(); host == "localhost" || host == "127.0.0.1" || host == "::1" {
			return strings.TrimRight(apiURL, "/"), nil
		}
	}
	return "", fmt.Errorf("invalid Port API URL %q: use https", apiURL)
}

func (c *Client) AppURL() string { return appURL(c.apiURL) }

func AppURL(apiURL string) (string, error) {
	apiURL, err := parseAPIURL(apiURL)
	if err != nil {
		return "", err
	}
	return appURL(apiURL), nil
}

// appURL guesses: api.getport.io -> app.getport.io.
func appURL(apiURL string) string {
	return strings.Replace(strings.TrimSuffix(apiURL, "/v1"), "://api.", "://app.", 1)
}

// A 401 triggers one retry with a fresh token.
func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	err := c.do(ctx, method, path, body, out)
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
		c.tokens.Invalidate()
		err = c.do(ctx, method, path, body, out)
	}
	return err
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	token, err := c.tokens.Token(ctx)
	if err != nil {
		return err
	}

	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encoding request: %w", err)
		}
		reader = bytes.NewReader(payload)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.apiURL+path, reader)
	if err != nil {
		return fmt.Errorf("building %s %s: %w", method, path, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", useragent.String())
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return err // a *url.Error, which names the method and URL
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("reading %s %s response: %w", method, path, err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		apiErr := &APIError{Status: resp.StatusCode}
		var payload struct {
			Error   string `json:"error"`
			Message string `json:"message"`
		}
		if json.Unmarshal(data, &payload) == nil {
			apiErr.Code, apiErr.Message = CleanText(payload.Error), CleanText(payload.Message)
		}
		return apiErr
	}

	if out == nil || len(data) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("decoding %s %s: %w", method, path, err)
	}
	CleanStrings(out)
	return nil
}
