package port

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCleanTextDropsEscapeSequences(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                      "plain",
		"line\nnext\ttab":            "line\nnext\ttab",
		"\x1b]52;c;aGk=\x07title":    "]52;c;aGk=title",
		"red\x1b[31m\r\u009b0m":      "red[31m0m",
		"emoji 🚀 and accents é stay": "emoji 🚀 and accents é stay",
	} {
		if got := CleanText(in); got != want {
			t.Errorf("CleanText(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanStringsWalksNestedValues(t *testing.T) {
	type inner struct{ Title string }
	type outer struct {
		Name   string
		Ptr    *inner
		List   []inner
		Map    map[string]inner
		Raw    []byte
		hidden string
	}
	v := outer{
		Name:   "a\x1bb",
		Ptr:    &inner{"c\x1bd"},
		List:   []inner{{"e\x1bf"}},
		Map:    map[string]inner{"k\x1b": {"g\x1bh"}},
		Raw:    []byte("\x1b"),
		hidden: "\x1b",
	}
	CleanStrings(&v)
	if v.Name != "ab" || v.Ptr.Title != "cd" || v.List[0].Title != "ef" || v.Map["k"].Title != "gh" {
		t.Errorf("not cleaned: %+v ptr=%+v", v, *v.Ptr)
	}
	if len(v.Map) != 1 || string(v.Raw) != "\x1b" || v.hidden != "\x1b" {
		t.Errorf("raw bytes and unexported fields stay as they are: %+v", v)
	}
}

func TestDoCleansResponsesAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail" {
			http.Error(w, `{"message":"bad\u001b[2J"}`, http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"title":"x\u001b]0;pwned\u0007"}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL, &fakeTokens{tokens: []string{"t"}})

	var out struct{ Title string }
	if err := c.Do(context.Background(), http.MethodGet, "/ok", nil, &out); err != nil {
		t.Fatal(err)
	}
	if out.Title != "x]0;pwned" {
		t.Errorf("title = %q", out.Title)
	}
	var apiErr *APIError
	if err := c.Do(context.Background(), http.MethodGet, "/fail", nil, nil); !errors.As(err, &apiErr) || apiErr.Message != "bad[2J" {
		t.Errorf("err = %v", err)
	}
}
