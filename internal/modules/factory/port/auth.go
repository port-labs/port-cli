package port

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/port-labs/port-cli/internal/config"
	"github.com/port-labs/port-cli/internal/useragent"
)

type TokenSource interface {
	Token(ctx context.Context) (string, error)
	Invalidate()
}

// NewTokenSource uses the CLI's login for org, falling back to its client credentials like the other commands.
// "My work" resolves against the calling user, so client credentials work only if they act as a user.
func NewTokenSource(manager *config.ConfigManager, org string, orgConfig config.OrganizationConfig) (TokenSource, error) {
	apiURL, err := parseAPIURL(orgConfig.APIURL)
	if err != nil {
		return nil, err
	}
	var fallback fetchFunc
	if orgConfig.ClientID != "" && orgConfig.ClientSecret != "" {
		fallback = clientCredentialsFetcher(apiURL, orgConfig.ClientID, orgConfig.ClientSecret)
	}
	return &cachingSource{fetch: loginFetcher(manager, org, fallback)}, nil
}

type fetchFunc func(ctx context.Context) (string, error)

type cachingSource struct {
	mu     sync.Mutex
	fetch  fetchFunc
	token  string
	expiry time.Time
}

const expiryBuffer = 2 * time.Minute

func (s *cachingSource) Token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.token != "" && time.Now().Before(s.expiry.Add(-expiryBuffer)) {
		return s.token, nil
	}

	token, err := s.fetch(ctx)
	if err != nil {
		return "", err
	}
	s.token = token
	s.expiry = jwtExpiry(token)
	return token, nil
}

func (s *cachingSource) Invalidate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = ""
}

func loginFetcher(manager *config.ConfigManager, org string, fallback fetchFunc) fetchFunc {
	return func(ctx context.Context) (string, error) {
		token, err := manager.GetOrRefreshToken(ctx, org)
		if err == nil {
			return token.Token, nil
		}
		if !config.ShouldIgnoreGetOrRefreshTokenError(err) {
			return "", err
		}
		if fallback != nil {
			return fallback(ctx)
		}
		// A login that can't be refreshed still works until it expires.
		if token != nil && time.Now().Before(token.Claims.Expiry) {
			return token.Token, nil
		}
		return "", fmt.Errorf("not logged in to Port, run `%s`: %w", config.CmdAuthLogin, err)
	}
}

func clientCredentialsFetcher(apiURL, clientID, clientSecret string) fetchFunc {
	httpClient := newHTTPClient()
	return func(ctx context.Context) (string, error) {
		body, err := json.Marshal(struct {
			ClientID     string `json:"clientId"`
			ClientSecret string `json:"clientSecret"`
		}{clientID, clientSecret})
		if err != nil {
			return "", fmt.Errorf("encoding access token request: %w", err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL+"/auth/access_token", bytes.NewReader(body))
		if err != nil {
			return "", fmt.Errorf("building access token request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", useragent.String())

		resp, err := httpClient.Do(req)
		if err != nil {
			return "", fmt.Errorf("requesting access token: %w", err)
		}
		defer func() { _ = resp.Body.Close() }()

		var out struct {
			AccessToken string `json:"accessToken"`
			Message     string `json:"message"`
		}
		decodeErr := json.NewDecoder(resp.Body).Decode(&out)
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("requesting access token failed (%s): %s", resp.Status, CleanText(out.Message))
		}
		if decodeErr != nil {
			return "", fmt.Errorf("decoding access token response: %w", decodeErr)
		}
		if out.AccessToken == "" {
			return "", errors.New("the access token response has no token")
		}
		return out.AccessToken, nil
	}
}

// The signature isn't verified: the expiry only decides how long to cache.
func jwtExpiry(token string) time.Time {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Now().Add(5 * time.Minute)
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Now().Add(5 * time.Minute)
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Exp == 0 {
		return time.Now().Add(5 * time.Minute)
	}
	return time.Unix(claims.Exp, 0)
}
