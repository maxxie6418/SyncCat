package syncthing

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"synccat/agent/internal/observe"
)

type snapshotTransport func(*http.Request) (*http.Response, error)

func (fn snapshotTransport) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func TestObservationConnectionReadBudget(t *testing.T) {
	for _, tc := range []struct {
		name  string
		calls int
		want  error
	}{
		{"ok", 1, nil},
		{"transient", 2, nil},
		{"unavailable", 2, errUnavailable},
		{"rejected", 1, observe.ErrReadRejected},
		{"malformed", 1, observe.ErrInvalidReading},
		{"missing", 1, observe.ErrInvalidReading},
		{"timeout", 1, context.DeadlineExceeded},
		{"cancel", 1, context.Canceled},
		{"stopped", 1, observe.ErrEngineStopped},
		{"already stopped", 0, observe.ErrEngineStopped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget := time.Second
			if tc.name == "timeout" {
				budget = 50 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(t.Context(), budget)
			defer cancel()
			done := make(chan struct{})
			if tc.name == "already stopped" {
				close(done)
			}
			calls := 0
			client := &http.Client{Transport: snapshotTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != "GET" || req.URL.Path != "/rest/system/connections" {
					t.Fatal("observation attempted another operation")
				}
				deadline, _ := req.Context().Deadline()
				limit, _ := ctx.Deadline()
				if deadline.IsZero() || deadline.After(limit) {
					t.Fatal("extended read deadline")
				}
				body, status := `{"connections":{}}`, http.StatusOK
				switch tc.name {
				case "transient", "unavailable":
					if calls == 1 || tc.name == "unavailable" {
						return nil, io.ErrUnexpectedEOF
					}
				case "rejected":
					status = http.StatusForbidden
				case "malformed":
					body = "{"
				case "missing":
					body = "{}"
				case "timeout":
					<-req.Context().Done()
					return nil, req.Context().Err()
				case "cancel":
					cancel()
					return nil, context.Canceled
				case "stopped":
					close(done)
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			api := engineAPI{client: client, address: "127.0.0.1"}
			snapshot, err := api.observationConnections(ctx, done)
			if calls != tc.calls || !errors.Is(err, tc.want) || (err == nil) != (snapshot.Connections != nil) {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
		})
	}
}
