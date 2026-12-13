package covid

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/google/go-cmp/cmp"
)

func TestFeedTimeout(t *testing.T) {
	if got := newFeedClient().Timeout; got != 30*time.Second {
		t.Errorf("newFeedClient() timeout = %v, want 30s", got)
	}
}

func TestUpstreamTimeout(t *testing.T) {
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer feed.Close()
	client := &http.Client{Timeout: 50 * time.Millisecond}
	if _, err := fetchSummary(t.Context(), client, feed.URL); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("fetchSummary(stalled feed) error = %v, want deadline exceeded", err)
	}
}

func TestFetchSummaryInterruptedBody(t *testing.T) {
	for _, cause := range []error{context.DeadlineExceeded, context.Canceled} {
		failure := iotest.ErrReader(fmt.Errorf("private upstream detail: %w", cause))
		body := io.MultiReader(strings.NewReader(`{"Data":[{"Age":31},`), failure)
		client := &http.Client{Transport: &feedResponse{Reader: body, status: 200}}
		got, err := fetchSummary(t.Context(), client, "https://example.invalid/cases?token=private")
		if !errors.Is(err, cause) || strings.Contains(err.Error(), "private") {
			t.Errorf("fetchSummary(interrupted by %v) error = %v, want only the cancellation cause", cause, err)
		}
		if diff := cmp.Diff(summary{}, got); diff != "" {
			t.Errorf("fetchSummary(interrupted by %v) returned partial counts (-want +got):\n%s", cause, diff)
		}
	}
}

func TestFetchSummaryCanceledWithCause(t *testing.T) {
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("fetchSummary(canceled) contacted the feed")
	}))
	defer feed.Close()
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(errors.New("private reason"))
	if _, err := fetchSummary(ctx, feed.Client(), feed.URL); !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "private") {
		t.Errorf("fetchSummary(canceled) error = %v, want a sanitized cancellation", err)
	}
}

func TestFeedErrorRedaction(t *testing.T) {
	tests := []struct {
		name  string
		cause error
	}{
		{"signed URL", &url.Error{Op: "Get", URL: "https://example.invalid?signature=private", Err: io.ErrClosedPipe}},
		{"read error", errors.New("private connection detail")},
		{"malformed document", &jsontext.SyntacticError{JSONPointer: "/private"}},
		{"wrong field type", &json.SemanticError{JSONPointer: "/private"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(tt.cause.Error(), "private") {
				t.Fatalf("fixture %s does not contain the private marker", tt.name)
			}
			if err := feedError(t.Context(), tt.cause); err == nil || strings.Contains(err.Error(), "private") || errors.Is(err, tt.cause) {
				t.Errorf("feedError(%s) = %v, want a sanitized failure", tt.name, err)
			}
		})
	}
}

func TestFeedErrorNetworkTimeout(t *testing.T) {
	cause := &url.Error{Op: "Get", URL: "https://example.invalid?signature=private", Err: os.ErrDeadlineExceeded}
	if err := feedError(t.Context(), cause); !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "private") {
		t.Errorf("feedError(network timeout) = %v, want a sanitized deadline", err)
	}
}

func TestFetchSummaryClosesBody(t *testing.T) {
	for _, tt := range []struct {
		name   string
		status int
		body   string
	}{
		{"success", 200, `{"Data":[]}`},
		{"invalid JSON", 200, `{"Data":`},
		{"non-success", 500, "unavailable"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resp := &feedResponse{Reader: strings.NewReader(tt.body), status: tt.status}
			client := &http.Client{Transport: resp}
			_, err := fetchSummary(t.Context(), client, "http://example.invalid")
			if !resp.closed {
				t.Errorf("fetchSummary(%s) left response open, error = %v", tt.name, err)
			}
		})
	}
}

type feedResponse struct {
	io.Reader
	status int
	closed bool
}

func (r *feedResponse) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: r.status, Body: r}, nil
}

func (r *feedResponse) Close() error {
	r.closed = true
	return nil
}
