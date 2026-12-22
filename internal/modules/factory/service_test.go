package factory

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/port-labs/port-cli/internal/api"
)

func TestActionsSendTheirOwnRequest(t *testing.T) {
	input := PendingInput{StageRun: "wi-1", Checkpoint: "approve"}
	for name, tt := range map[string]struct {
		act  func(*Service) error
		want string
	}{
		"retry":     {func(s *Service) error { return s.Retry(context.Background(), "a/b") }, `POST /factory/work-items/a%2Fb/retry {"do_it_myself":false}`},
		"cancel":    {func(s *Service) error { return s.Cancel(context.Background(), "wi") }, `POST /factory/work-items/wi/cancel {}`},
		"take over": {func(s *Service) error { return s.TakeOver(context.Background(), "wi", "use v2") }, `POST /factory/work-items/wi/take-over {"guidance":"use v2"}`},
		"decide": {func(s *Service) error {
			_, err := s.Decide(context.Background(), "wi", input, "ok", map[string]string{"notes": "fine", "size": "2"})
			return err
		}, `POST /factory/work-items/wi/decision {"button":"ok","stage_run":"wi-1","checkpoint":"approve","notes":"fine","fields":{"size":"2"}}`},
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			status := http.StatusOK
			s := newTestService(t, func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				got = append(got, r.Method+" "+r.URL.EscapedPath()+" "+string(body))
				w.WriteHeader(status)
				_, _ = io.WriteString(w, `{"message":"nope"}`)
			})
			if err := tt.act(s); err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || got[0] != tt.want {
				t.Errorf("requests = %v, want %s", got, tt.want)
			}
			status = http.StatusUnprocessableEntity
			if err := tt.act(s); err == nil || !strings.Contains(err.Error(), "nope") {
				t.Errorf("err = %v, want the API's message", err)
			}
		})
	}
}

func TestDecideReportsAnIgnoredAnswer(t *testing.T) {
	for body, want := range map[string]bool{`{"ignored":true}`: true, `{"ignored":false}`: false, ``: false} {
		s := newTestService(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, body) })
		if got, err := s.Decide(context.Background(), "wi", PendingInput{}, "ok", nil); err != nil || got != want {
			t.Errorf("answer %q: ignored = %v, %v, want %v", body, got, err, want)
		}
	}
}

func TestStateActions(t *testing.T) {
	for state, want := range map[State][3]bool{ // retry, cancel, take over
		StateQueued:        {false, true, false},
		StateRunning:       {false, true, true},
		StateAwaitingInput: {false, true, false},
		StateFailed:        {true, true, true},
		StateDone:          {false, false, false},
		StateCancelled:     {false, false, false},
	} {
		if got := [3]bool{state.CanRetry(), state.CanCancel(), state.CanTakeOver()}; got != want {
			t.Errorf("%s: retry, cancel, take over = %v, want %v", state, got, want)
		}
	}
}

func TestAFailedActionIsNeverRepeated(t *testing.T) {
	for name, fail := range map[string]func(http.ResponseWriter){
		"503":                func(w http.ResponseWriter) { http.Error(w, `{"message":"not now"}`, http.StatusServiceUnavailable) },
		"dropped connection": func(http.ResponseWriter) { panic(http.ErrAbortHandler) },
	} {
		t.Run(name, func(t *testing.T) {
			var hits atomic.Int32
			s := newTestService(t, func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				fail(w)
			})
			err := s.Retry(context.Background(), "wi")
			if err == nil || hits.Load() != 1 {
				t.Errorf("err = %v after %d requests, want an error after one", err, hits.Load())
			}
			var apiErr *api.APIError
			if name == "503" && (!errors.As(err, &apiErr) || err.Error() != "port api 503: not now") {
				t.Errorf("err = %v, want a short API error", err)
			}
		})
	}
}
