package port

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type fakeTokens struct {
	tokens      []string
	calls       int
	invalidated int
}

func (f *fakeTokens) Token(context.Context) (string, error) {
	token := f.tokens[min(f.calls, len(f.tokens)-1)]
	f.calls++
	return token, nil
}

func (f *fakeTokens) Invalidate() { f.invalidated++ }

func newTestClient(t *testing.T, url string, tokens TokenSource) *Client {
	t.Helper()
	c, err := NewClient(url, tokens)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDoRetriesOnceWithFreshTokenOn401(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		if len(seen) == 1 {
			http.Error(w, `{"error":"expired"}`, http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	tokens := &fakeTokens{tokens: []string{"old", "new"}}
	var out struct{ OK bool }
	if err := newTestClient(t, srv.URL, tokens).Do(context.Background(), http.MethodGet, "/x", nil, &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || tokens.invalidated != 1 {
		t.Errorf("ok=%v invalidated=%d", out.OK, tokens.invalidated)
	}
	if len(seen) != 2 || seen[0] != "Bearer old" || seen[1] != "Bearer new" {
		t.Errorf("authorization headers = %v", seen)
	}
}

func TestDoReturnsAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"form_not_ready","message":"not yet"}`, http.StatusConflict)
	}))
	defer srv.Close()

	err := newTestClient(t, srv.URL, &fakeTokens{tokens: []string{"t"}}).Do(context.Background(), http.MethodPost, "/x", struct{}{}, nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusConflict || apiErr.Code != "form_not_ready" || apiErr.Message != "not yet" {
		t.Fatalf("got %#v", err)
	}
}

func TestDoDoesNotFollowRedirects(t *testing.T) {
	var otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { otherHits.Add(1) }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()

	err := newTestClient(t, srv.URL, &fakeTokens{tokens: []string{"t"}}).Do(context.Background(), http.MethodPost, "/x", struct{}{}, nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusTemporaryRedirect {
		t.Fatalf("want a 307 APIError, got %v", err)
	}
	if otherHits.Load() != 0 {
		t.Error("the redirect target was contacted")
	}
}

func TestClientCredentialsDoNotFollowRedirects(t *testing.T) {
	var otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { otherHits.Add(1) }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()

	if _, err := clientCredentialsFetcher(srv.URL, "id", "secret")(context.Background()); err == nil {
		t.Fatal("want an error")
	}
	if otherHits.Load() != 0 {
		t.Error("the client secret was sent to the redirect target")
	}
}

func TestNewClientValidatesAPIURL(t *testing.T) {
	for url, ok := range map[string]bool{
		"https://api.getport.io/v1": true,
		"http://localhost:3000/v1":  true,
		"http://127.0.0.1:3000":     true,
		"http://api.getport.io/v1":  false,
		"ftp://api.getport.io":      false,
		"api.getport.io/v1":         false,
		"":                          false,
	} {
		_, err := NewClient(url, &fakeTokens{tokens: []string{"t"}})
		if (err == nil) != ok {
			t.Errorf("NewClient(%q) error = %v, want ok=%v", url, err, ok)
		}
	}
}

func TestNewClientTrimsTrailingSlash(t *testing.T) {
	c := newTestClient(t, "https://api.getport.io/v1/", &fakeTokens{tokens: []string{"t"}})
	if got := c.AppURL(); got != "https://app.getport.io" {
		t.Errorf("AppURL = %q", got)
	}
}

func TestClientCredentialsReportsStatusOfNonJSONErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "<html>bad gateway</html>", http.StatusBadGateway)
	}))
	defer srv.Close()
	_, err := clientCredentialsFetcher(srv.URL, "id", "secret")(context.Background())
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Errorf("err = %v, want the 502 status", err)
	}
}
