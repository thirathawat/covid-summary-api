package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"
	"github.com/google/go-cmp/cmp"
	"github.com/thirathawat/covid-summary-api/internal/covid"
)

func TestOpenAPI(t *testing.T) {
	doc, routes := loadOpenAPI(t)

	// The schema validator skips HEAD and 304. Compare the full set of
	// method, path and status combinations independently.
	documented := make(map[string]bool)
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			for code := range op.Responses.Map() {
				documented[method+" "+path+" "+code] = true
			}
		}
	}

	const cases = `{"Data":[{"Age":30,"Province":"Bangkok","ProvinceId":1},{"Age":60},{"Age":61},{}]}`
	tests := []struct {
		name, feed                 string
		headers                    http.Header
		localStatus, summaryStatus int
	}{
		{"populated", cases, nil, 200, 200},
		{"empty", `{"Data":[]}`, nil, 200, 200},
		{"invalid", `{"Data":null}`, nil, 200, 503},
		{"not modified", cases, http.Header{"If-None-Match": {"*"}}, 304, 304},
		{"precondition failed", cases, http.Header{"If-Match": {`"other"`}}, 412, 412},
	}

	observed := make(map[string]bool)
	for _, tt := range tests {
		source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, err := io.WriteString(w, tt.feed); err != nil {
				t.Errorf("write %s feed: %v", tt.name, err)
			}
		}))
		t.Cleanup(source.Close)
		handler, err := covid.NewHandler(source.URL)
		if err != nil {
			t.Errorf("NewHandler(%s) failed: %v", tt.name, err)
			continue
		}

		wantStatus := map[string]int{"/": tt.localStatus, "/healthz": tt.localStatus, "/covid/summary": tt.summaryStatus}
		for _, endpoint := range handler.Routes() {
			req := httptest.NewRequest(endpoint.Method, endpoint.Path, nil)
			req.Header = tt.headers.Clone()
			route, _, err := routes.FindRoute(req)
			if err != nil {
				t.Errorf("FindRoute(%s %s, %s) failed: %v", endpoint.Method, endpoint.Path, tt.name, err)
				continue
			}

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			key := fmt.Sprintf("%s %s %d", endpoint.Method, endpoint.Path, rec.Code)
			observed[key] = true
			if want := wantStatus[endpoint.Path]; rec.Code != want {
				t.Errorf("ServeHTTP(%s %s, %s) = %d, want %d", endpoint.Method, endpoint.Path, tt.name, rec.Code, want)
			}
			header := rec.Result().Header
			if got := header.Get("Cache-Control"); got != "no-store" {
				t.Errorf("ServeHTTP(%s, %s) Cache-Control = %q, want no-store", key, tt.name, got)
			}
			wantBody := endpoint.Method == http.MethodGet && (rec.Code == 200 || rec.Code == 503)
			if gotBody := rec.Body.Len() > 0; gotBody != wantBody {
				t.Errorf("ServeHTTP(%s, %s) has body = %t, want %t", key, tt.name, gotBody, wantBody)
			}
			input := &openapi3filter.ResponseValidationInput{
				RequestValidationInput: &openapi3filter.RequestValidationInput{Request: req, Route: route},
				Status:                 rec.Code,
				Header:                 header,
			}
			input.SetBodyBytes(rec.Body.Bytes())
			if err := openapi3filter.ValidateResponse(t.Context(), input); err != nil {
				t.Errorf("ValidateResponse(%s, %s) failed: %v", key, tt.name, err)
			}
		}
	}
	if diff := cmp.Diff(documented, observed); diff != "" {
		t.Errorf("ServeHTTP responses differ from OpenAPI (-want +got):\n%s", diff)
	}
}

func TestOpenAPIDefinitions(t *testing.T) {
	doc, _ := loadOpenAPI(t)
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			headers := make(map[string]bool)
			for _, param := range slices.Concat(item.Parameters, op.Parameters) {
				if param.Value.In == openapi3.ParameterInHeader {
					headers[http.CanonicalHeaderKey(param.Value.Name)] = true
				}
			}
			for _, name := range []string{"If-Match", "If-None-Match"} {
				if !headers[name] {
					t.Errorf("OpenAPI(%s %s) omits request header %s", method, path, name)
				}
			}
			for code, ref := range op.Responses.Map() {
				response := ref.Value
				if !requiresCacheControl(response.Headers) {
					t.Errorf("OpenAPI(%s %s %s) must require Cache-Control", method, path, code)
				}
				wantContent := method == http.MethodGet && (code == "200" || code == "503")
				if gotContent := len(response.Content) > 0; gotContent != wantContent {
					t.Errorf("OpenAPI(%s %s %s) has content = %t, want %t", method, path, code, gotContent, wantContent)
				}
				for mediaType, media := range response.Content {
					if media.Schema == nil {
						t.Errorf("OpenAPI(%s %s %s) omits the %s schema", method, path, code, mediaType)
					}
				}
			}
		}
	}
}

func TestOpenAPIInvalidSummary(t *testing.T) {
	_, routes := loadOpenAPI(t)
	req := httptest.NewRequest("GET", "/covid/summary", nil)
	route, _, err := routes.FindRoute(req)
	if err != nil {
		t.Fatalf("FindRoute(GET /covid/summary) failed: %v", err)
	}
	for _, body := range []string{
		`{"Province":{},"AgeGroup":{"unknown":1}}`,
		`{"Province":{"Bangkok":0},"AgeGroup":{}}`,
		`{"Province":{},"AgeGroup":{"61+":0}}`,
	} {
		input := &openapi3filter.ResponseValidationInput{
			RequestValidationInput: &openapi3filter.RequestValidationInput{Request: req, Route: route},
			Status:                 http.StatusOK,
			Header:                 http.Header{"Cache-Control": {"no-store"}, "Content-Type": {"application/json"}},
		}
		input.SetBodyBytes([]byte(body))
		if err := openapi3filter.ValidateResponse(t.Context(), input); err == nil {
			t.Errorf("ValidateResponse(GET /covid/summary, %s) accepted an invalid summary", body)
		}
	}
}

func requiresCacheControl(headers openapi3.Headers) bool {
	for name, header := range headers {
		if strings.EqualFold(name, "Cache-Control") {
			return header.Value.Required
		}
	}
	return false
}

func loadOpenAPI(t *testing.T) (*openapi3.T, routers.Router) {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromFile("openapi.yaml")
	if err != nil {
		t.Fatalf("load openapi.yaml: %v", err)
	}
	if doc.OpenAPIMajorMinor() == "" {
		t.Fatalf("openapi.yaml declares unsupported OpenAPI version %q", doc.OpenAPI)
	}
	routes, err := legacy.NewRouter(doc)
	if err != nil {
		t.Fatalf("validate openapi.yaml: %v", err)
	}
	return doc, routes
}
