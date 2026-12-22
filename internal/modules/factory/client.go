package factory

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/port-labs/port-cli/internal/api"
	"github.com/port-labs/port-cli/internal/config"
)

const clientTimeout = 30 * time.Second

// Client is the CLI's API client for a long-running terminal UI: it renews the login and cleans what the API returns.
type Client struct {
	api            *api.Client
	apiURL         string
	manager        *config.ConfigManager
	org            string
	hasCredentials bool
}

// Tokens go to this host only, so it must be https unless it's the local machine.
func NewClient(manager *config.ConfigManager, org string, orgConfig config.OrganizationConfig) (*Client, error) {
	apiURL, err := parseAPIURL(orgConfig.APIURL)
	if err != nil {
		return nil, err
	}
	return &Client{
		api: api.NewClient(api.ClientOpts{
			ClientID:      orgConfig.ClientID,
			ClientSecret:  orgConfig.ClientSecret,
			APIURL:        apiURL,
			Timeout:       clientTimeout,
			CheckRedirect: refuseRedirect,
		}),
		apiURL:         apiURL,
		manager:        manager,
		org:            org,
		hasCredentials: orgConfig.ClientID != "" && orgConfig.ClientSecret != "",
	}, nil
}

// Never follow redirects, so credentials can't be replayed to another host.
func refuseRedirect(req *http.Request, _ []*http.Request) error {
	return fmt.Errorf("refusing to follow a redirect to %s", req.URL.Host)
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

// appURL guesses: api.getport.io -> app.getport.io.
func appURL(apiURL string) string {
	return strings.Replace(strings.TrimSuffix(apiURL, "/v1"), "://api.", "://app.", 1)
}

// Authenticate renews the org's login when it's due. Without one, the API client uses the org's client credentials.
func (c *Client) Authenticate(ctx context.Context) error {
	token, err := c.manager.GetOrRefreshToken(ctx, c.org)
	switch {
	case err == nil:
		c.api.SetToken(token)
		return nil
	case !config.ShouldIgnoreGetOrRefreshTokenError(err):
		return err
	case !c.hasCredentials:
		return fmt.Errorf("not logged in to Port, run `%s`: %w", config.CmdAuthLogin, err)
	}
	return nil
}

// Do sends a request once, since repeating an action such as a retry isn't safe.
func (c *Client) Do(ctx context.Context, method, path string, body, out any) error {
	if err := c.Authenticate(ctx); err != nil {
		return err
	}
	if err := c.api.RequestOnce(ctx, api.RequestParams{Method: method, Endpoint: path, Data: body}, out); err != nil {
		return newRequestError(err)
	}
	cleanStrings(out)
	return nil
}

// requestError is an API client error with a text that's short and safe enough to show in the terminal.
type requestError struct {
	text string
	err  error
}

func newRequestError(err error) error {
	text := err.Error()
	var apiErr *api.APIError
	if errors.As(err, &apiErr) {
		text = fmt.Sprintf("port api %d", apiErr.StatusCode)
		if detail := cmp.Or(apiErr.Message, apiErr.Code); detail != "" {
			text += ": " + detail
		}
	}
	return &requestError{text: cleanText(text), err: err}
}

func (e *requestError) Error() string { return e.text }

func (e *requestError) Unwrap() error { return e.err }
