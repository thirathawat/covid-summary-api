package covid

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPreconditions(t *testing.T) {
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.WriteString(w, `{"Data":[]}`); err != nil {
			t.Errorf("write feed: %v", err)
		}
	}))
	defer feed.Close()
	handler := newTestHandler(t, feed.URL)
	tests := []struct {
		name    string
		headers http.Header
		status  int
	}{
		{"exists", http.Header{"If-Match": {"*"}}, 200},
		{"unknown tag", http.Header{"If-Match": {`"revision"`}}, 412},
		{"multiple tags", http.Header{"If-Match": {`"a"`, `"b"`}}, 412},
		{"match takes priority", http.Header{"If-Match": {`"v1"`}, "If-None-Match": {"*"}}, 412},
		{"existing representation", http.Header{"If-None-Match": {" * "}}, 304},
		{"no entity tag", http.Header{"If-None-Match": {`"a", W/"b"`}}, 200},
		{"both wildcards", http.Header{"If-Match": {"*"}, "If-None-Match": {"*"}}, 304},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, path := range []string{"/", "/healthz", "/covid/summary"} {
				for _, method := range []string{"GET", "HEAD"} {
					rec := httptest.NewRecorder()
					req := httptest.NewRequest(method, path, nil)
					req.Header = tt.headers.Clone()
					handler.ServeHTTP(rec, req)
					header := rec.Result().Header
					if rec.Code != tt.status || header.Get("Cache-Control") != "no-store" {
						t.Errorf("ServeHTTP(%s %s, %s) = %d %v, want %d with no-store", method, path, tt.name, rec.Code, header, tt.status)
					}
					wantBody := method == "GET" && tt.status == 200
					if gotBody := rec.Body.Len() != 0; gotBody != wantBody {
						t.Errorf("ServeHTTP(%s %s, %s) has body = %t, want %t", method, path, tt.name, gotBody, wantBody)
					}
				}
			}
		})
	}
}

func TestPreconditionsDoNotMaskErrors(t *testing.T) {
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer feed.Close()
	handler := newTestHandler(t, feed.URL)
	for _, tt := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/missing", 404},
		{"HEAD", "/missing", 404},
		{"POST", "/covid/summary", 405},
		{"GET", "/covid/summary", 503},
		{"HEAD", "/covid/summary", 503},
	} {
		req := httptest.NewRequest(tt.method, tt.path, nil)
		req.Header.Set("If-None-Match", "*")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		wantBody := tt.method != "HEAD"
		if gotBody := rec.Body.Len() != 0; gotBody != wantBody {
			t.Errorf("ServeHTTP(%s %s, If-None-Match *) has body = %t, want %t", tt.method, tt.path, gotBody, wantBody)
		}
		if rec.Code != tt.status {
			t.Errorf("ServeHTTP(%s %s, If-None-Match *) = %d, want %d", tt.method, tt.path, rec.Code, tt.status)
		}
	}
}
