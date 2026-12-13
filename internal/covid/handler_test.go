package covid

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"log"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/go-cmp/cmp"
)

func TestSummary(t *testing.T) {
	const target = "/cases?region=th&value=a%20b+c%2Fs;v=1?&value=%2f"
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.RequestURI != target {
			t.Errorf("ServeHTTP(summary) sent %s %s, want GET %s", r.Method, r.RequestURI, target)
		}
		if _, err := io.WriteString(w, `{"Data":[{"ProvinceId":1,"Province":"เลย","Age":42,"Other":true},{"Age":null}]}`); err != nil {
			t.Errorf("write feed: %v", err)
		}
	}))
	defer feed.Close()
	handler := newTestHandler(t, feed.URL+target)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/covid/summary?region=other", nil))
	header := rec.Result().Header
	if rec.Code != 200 || header.Get("Content-Type") != "application/json" || header.Get("Cache-Control") != "no-store" {
		t.Errorf("ServeHTTP(summary) = %d %v, want 200 JSON with no-store", rec.Code, header)
	}
	var got map[string]map[string]int
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("ServeHTTP(GET /covid/summary) returned invalid JSON: %v", err)
	}
	want := map[string]map[string]int{"Province": {"เลย": 1}, "AgeGroup": {"31-60": 1, "N/A": 1}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("ServeHTTP(summary) mismatch (-want +got):\n%s", diff)
	}
}

func TestLocalRoutes(t *testing.T) {
	readMethods := []string{"GET", "HEAD"}
	tests := []struct {
		name, method, path string
		status             int
		allow              []string
	}{
		{"service info", "GET", "/", 200, nil},
		{"health", "GET", "/healthz", 200, nil},
		{"missing", "GET", "/unknown", 404, nil},
		{"post summary", "POST", "/covid/summary", 405, readMethods},
		{"delete health", "DELETE", "/healthz", 405, readMethods},
		{"put root", "PUT", "/", 405, readMethods},
		{"trailing slash", "GET", "/covid/summary/", 404, nil},
		{"escaped slash", "GET", "/covid%2Fsummary", 404, nil},
		{"extra slash", "GET", "/covid//summary", 404, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Errorf("ServeHTTP(%s %s) called upstream %s", tt.method, tt.path, r.URL)
			}))
			defer feed.Close()
			handler := newTestHandler(t, feed.URL)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
			if rec.Code != tt.status {
				t.Errorf("ServeHTTP(%s %s) = %d, want %d", tt.method, tt.path, rec.Code, tt.status)
			}
			var methods []string
			for _, value := range rec.Result().Header.Values("Allow") {
				for method := range strings.SplitSeq(value, ",") {
					methods = append(methods, strings.TrimSpace(method))
				}
			}
			slices.Sort(methods)
			if diff := cmp.Diff(tt.allow, methods); diff != "" {
				t.Errorf("ServeHTTP(%s %s) Allow mismatch (-want +got):\n%s", tt.method, tt.path, diff)
			}
		})
	}
}

func TestFetchFailure(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"unavailable", 500, "private feed error"},
		{"partial content", 206, `{"Data":[{"Age":31}]}`},
		{"malformed", 200, `{}`},
		{"redirect", 302, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/" {
					t.Errorf("ServeHTTP(%s) followed redirect to %s", tt.name, r.URL)
				}
				w.Header().Set("Location", "/other")
				w.WriteHeader(tt.status)
				if _, err := io.WriteString(w, tt.body); err != nil {
					t.Errorf("write feed: %v", err)
				}
			}))
			defer feed.Close()
			handler := newTestHandler(t, feed.URL)
			rec := httptest.NewRecorder()
			start := time.Now().Unix()
			handler.ServeHTTP(rec, httptest.NewRequest("GET", "/covid/summary", nil))
			if rec.Code != 503 {
				t.Errorf("ServeHTTP(%s) = %d, want 503", tt.name, rec.Code)
			}
			var got map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("ServeHTTP(GET /covid/summary, %s) returned invalid JSON: %v", tt.name, err)
			}
			stamp, ok := got["timestamp"].(float64)
			if !ok || stamp < float64(start) || stamp > float64(time.Now().Unix()) || math.Trunc(stamp) != stamp {
				t.Errorf("ServeHTTP(%s) timestamp = %v, want current Unix seconds", tt.name, got["timestamp"])
			}
			want := map[string]any{"message": "failed to fetch COVID data", "timestamp": stamp}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("ServeHTTP(%s) mismatch (-want +got):\n%s", tt.name, diff)
			}
		})
	}
}

func TestDecompressedLimit(t *testing.T) {
	const limit = 4 << 20
	for _, tt := range []struct{ size, status int }{{limit, 200}, {limit + 1, 503}} {
		feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			const data = `{"Data":[]}`
			if _, err := io.WriteString(gz, data+strings.Repeat(" ", tt.size-len(data))); err != nil {
				t.Errorf("write compressed feed: %v", err)
			}
			if err := gz.Close(); err != nil {
				t.Errorf("close compressed feed: %v", err)
			}
		}))
		handler := newTestHandler(t, feed.URL)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest("GET", "/covid/summary", nil))
		feed.Close()
		if rec.Code != tt.status {
			t.Errorf("ServeHTTP(%d bytes) = %d, want %d", tt.size, rec.Code, tt.status)
		}
	}
}

func TestUntrustedTLS(t *testing.T) {
	feed := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("ServeHTTP(untrusted TLS) sent a request")
	}))
	feed.Config.ErrorLog = log.New(io.Discard, "", 0)
	feed.StartTLS()
	defer feed.Close()
	logs := captureLogs(t)
	rec := httptest.NewRecorder()
	newTestHandler(t, feed.URL+"?token=private").ServeHTTP(rec, httptest.NewRequest("GET", "/covid/summary?private=example", nil))
	if rec.Code != 503 {
		t.Errorf("ServeHTTP(untrusted TLS) = %d, want 503", rec.Code)
	}
	var event map[string]any
	if err := json.Unmarshal(logs.Bytes(), &event); err != nil || event["reason"] != "feed request failed" || strings.Contains(logs.String(), "private") {
		t.Errorf("ServeHTTP(untrusted TLS) log = %q, want a feed request failure", logs.String())
	}
}

func TestRequestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	canceled := make(chan struct{})
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		select {
		case <-r.Context().Done():
			close(canceled)
		case <-time.After(3 * time.Second):
			t.Error("ServeHTTP(canceled) left upstream running")
		}
	}))
	defer feed.Close()
	req := httptest.NewRequestWithContext(ctx, "GET", "/covid/summary", nil)
	newTestHandler(t, feed.URL).ServeHTTP(httptest.NewRecorder(), req)
	select {
	case <-canceled:
	case <-time.After(3 * time.Second):
		t.Error("ServeHTTP(canceled) did not propagate cancellation")
	}
}

func TestInvalidSource(t *testing.T) {
	for _, source := range []string{
		"", "://", "ftp://feed", "https:///path", "http://:8080",
		"https://user:password@example.org", "https://feed/#fragment",
		"http://localhost]:8080/cases", "https://host]/feed", "https://[::1]]/feed",
		"https://feed:65536", "http://feed:0", "http://feed:",
		"http://feed/?q=a b", "http://feed/?q=%zz", "http://feed/?q=%2",
		"http://feed/?q=[bad]", "https://feed/?q=a|b",
	} {
		if _, err := NewHandler(source); err == nil {
			t.Errorf("NewHandler(%q) succeeded, want error", source)
		}
	}
}

func TestIPv6Source(t *testing.T) {
	for _, source := range []string{"https://[::1]/cases", "http://[::1]:8080/cases", "https://[fe80::1%25en0]/cases"} {
		if _, err := NewHandler(source); err != nil {
			t.Errorf("NewHandler(%q) failed: %v", source, err)
		}
	}
}

func TestServiceInfo(t *testing.T) {
	handler := newTestHandler(t, "https://example.invalid")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Errorf("ServeHTTP(GET /) returned invalid JSON: %v", err)
	} else if diff := cmp.Diff(map[string]string{"message": "COVID API"}, got); diff != "" {
		t.Errorf("ServeHTTP(root) mismatch (-want +got):\n%s", diff)
	}
	head := httptest.NewRecorder()
	handler.ServeHTTP(head, httptest.NewRequest("HEAD", "/", nil))
	if got := head.Result().Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("ServeHTTP(HEAD /) Content-Type = %q, want application/json", got)
	}
}

func TestHealth(t *testing.T) {
	handler := newTestHandler(t, "https://example.invalid")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/healthz", nil))
	if got := rec.Body.String(); got != "OK" {
		t.Errorf("ServeHTTP(healthz) = %q, want OK", got)
	}
	head := httptest.NewRecorder()
	handler.ServeHTTP(head, httptest.NewRequest("HEAD", "/healthz", nil))
	for method, resp := range map[string]*httptest.ResponseRecorder{"GET": rec, "HEAD": head} {
		if got := resp.Result().Header.Get("Content-Type"); got != "text/plain; charset=utf-8" {
			t.Errorf("ServeHTTP(%s /healthz) Content-Type = %q, want UTF-8 plain text", method, got)
		}
	}
}

func TestSummaryHead(t *testing.T) {
	for _, tt := range []struct {
		name                   string
		feedStatus, wantStatus int
	}{
		{"valid", 200, 200},
		{"unavailable", 500, 503},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != "GET" {
					t.Errorf("ServeHTTP(HEAD %s) upstream method = %s, want GET", tt.name, r.Method)
				}
				w.WriteHeader(tt.feedStatus)
				if _, err := io.WriteString(w, `{"Data":[]}`); err != nil {
					t.Errorf("write feed: %v", err)
				}
			}))
			defer feed.Close()
			api := httptest.NewServer(newTestHandler(t, feed.URL))
			defer api.Close()
			resp, err := api.Client().Head(api.URL + "/covid/summary")
			if err != nil {
				t.Fatalf("HEAD summary: %v", err)
			}
			body, err := io.ReadAll(resp.Body)
			if closeErr := resp.Body.Close(); closeErr != nil {
				t.Errorf("close HEAD response: %v", closeErr)
			}
			if err != nil {
				t.Fatalf("read HEAD response: %v", err)
			}
			if got := requests.Load(); got != 1 {
				t.Errorf("ServeHTTP(HEAD %s) fetched %d times, want 1", tt.name, got)
			}
			if resp.StatusCode != tt.wantStatus || len(body) != 0 || resp.Header.Get("Content-Type") != "application/json" || resp.Header.Get("Cache-Control") != "no-store" {
				t.Errorf("ServeHTTP(HEAD %s) = %d %v and %d bytes, want %d JSON with no-store and no body", tt.name, resp.StatusCode, resp.Header, len(body), tt.wantStatus)
			}
		})
	}
}

func TestSummaryWriteFailure(t *testing.T) {
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.WriteString(w, `{"Data":[]}`); err != nil {
			t.Errorf("write feed: %v", err)
		}
	}))
	defer feed.Close()
	logs := captureLogs(t)
	handler := newTestHandler(t, feed.URL)
	handler.ServeHTTP(failedWriter{httptest.NewRecorder()}, httptest.NewRequest("GET", "/covid/summary?private=example", nil))
	var event map[string]any
	if err := json.Unmarshal(logs.Bytes(), &event); err != nil {
		t.Fatalf("ServeHTTP(disconnected) logs = %q, want one JSON event: %v", logs.String(), err)
	}
	if event["level"] != "WARN" || strings.Contains(logs.String(), "private") {
		t.Errorf("ServeHTTP(disconnected) log = %v, want a sanitized warning", event)
	}
}

func TestSummaryLogs(t *testing.T) {
	tests := []struct {
		name, body, level, reason string
	}{
		{"valid", `{"Data":[{"Age":30,"ProvinceId":1,"Province":"private","District":"private"}]}`, "INFO", ""},
		{"wrong type", `{"Data":[{"Age":"private"}]}`, "WARN", "invalid feed data"},
		{"missing array", `{"private":[]}`, "WARN", "invalid feed data"},
		{"malformed", `{"private":`, "WARN", "invalid feed data"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, err := io.WriteString(w, tt.body); err != nil {
					t.Errorf("write %s feed: %v", tt.name, err)
				}
			}))
			defer feed.Close()
			logs := captureLogs(t)
			handler := newTestHandler(t, feed.URL+"?token=private")
			handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/covid/summary?private=example", nil))
			var event map[string]any
			if err := json.Unmarshal(logs.Bytes(), &event); err != nil {
				t.Fatalf("ServeHTTP(%s) logs = %q, want one JSON event: %v", tt.name, logs.String(), err)
			}
			elapsed, ok := event["duration"].(float64)
			reason, _ := event["reason"].(string)
			if !ok || elapsed < 0 || event["level"] != tt.level || reason != tt.reason || strings.Contains(logs.String(), "private") {
				t.Errorf("ServeHTTP(%s) log = %v, want sanitized %s with duration and reason %q", tt.name, event, tt.level, tt.reason)
			}
		})
	}
}

func TestUntrustedForwardingHeaders(t *testing.T) {
	handler := newTestHandler(t, "https://example.invalid")
	handler.GET("/client", func(c *gin.Context) { c.String(http.StatusOK, c.ClientIP()) })
	req := httptest.NewRequest("GET", "/client", nil)
	req.RemoteAddr = "192.0.2.1:50000"
	req.Header.Set("X-Forwarded-For", "203.0.113.2")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if got := rec.Body.String(); got != "192.0.2.1" {
		t.Errorf("ServeHTTP(forwarded client) reported %q, want peer 192.0.2.1", got)
	}
}

func TestRecovery(t *testing.T) {
	var diagnostics bytes.Buffer
	saved := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = &diagnostics
	t.Cleanup(func() { gin.DefaultErrorWriter = saved })
	logs := captureLogs(t)
	handler := newTestHandler(t, "https://example.invalid")
	handler.GET("/failure", func(*gin.Context) { panic("private error") })
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest("GET", "/failure?token=private", nil))
	if diagnostics.Len() != 0 || strings.Contains(logs.String(), "private") {
		t.Error("ServeHTTP(panic) wrote raw diagnostics or disclosed the panic value")
	}
	var event map[string]any
	if err := json.Unmarshal(logs.Bytes(), &event); err != nil || event["level"] != "ERROR" || event["route"] != "/failure" {
		t.Errorf("ServeHTTP(panic) log = %q, want a single ERROR event for /failure", logs.String())
	}
	if rec.Code != 500 || rec.Body.Len() != 0 {
		t.Errorf("ServeHTTP(panic) = %d %q, want 500 without details", rec.Code, rec.Body.String())
	}
}

func TestCaptureLogsRestoresDefaults(t *testing.T) {
	logger, output, flags := slog.Default(), log.Writer(), log.Flags()
	t.Run("capture", func(t *testing.T) { captureLogs(t) })
	if slog.Default() != logger || log.Writer() != output || log.Flags() != flags {
		t.Errorf("captureLogs() left writer %T and flags %d, want original loggers, writer %T and flags %d", log.Writer(), log.Flags(), output, flags)
	}
}

type failedWriter struct{ *httptest.ResponseRecorder }

func (w failedWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func newTestHandler(t *testing.T, source string) *gin.Engine {
	t.Helper()
	handler, err := NewHandler(source)
	if err != nil {
		t.Fatalf("NewHandler(%q) failed: %v", source, err)
	}
	return handler
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	saved, output, flags := slog.Default(), log.Writer(), log.Flags()
	t.Cleanup(func() {
		slog.SetDefault(saved)
		log.SetOutput(output)
		log.SetFlags(flags)
	})
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	return &logs
}
