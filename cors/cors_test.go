package cors

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func assertVaryOrigin(t *testing.T, recorder *httptest.ResponseRecorder) {
	t.Helper()
	if !slices.Contains(recorder.Header().Values("Vary"), "Origin") {
		t.Errorf("expected Vary header to contain %q, got: %v", "Origin", recorder.Header().Values("Vary"))
	}
}

func assertCORSHeaders(t *testing.T, recorder *httptest.ResponseRecorder, expectedOrigin, expectedMethods string) {
	t.Helper()
	if actual := recorder.Header().Get(CorsAccessControlAllowMethodsHeaderName); actual != expectedMethods {
		t.Errorf("expected %s: %q, got: %q", CorsAccessControlAllowMethodsHeaderName, expectedMethods, actual)
	}
	if actual := recorder.Header().Get(CorsAccessControlAllowOriginHeaderName); actual != expectedOrigin {
		t.Errorf("expected %s: %q, got: %q", CorsAccessControlAllowOriginHeaderName, expectedOrigin, actual)
	}
}

func TestAddCorsHeaders_OriginRequestHeader_Success(t *testing.T) {
	middleware := NewMiddleware([]string{"example.org"}, nil)

	recorder := httptest.NewRecorder()
	request, err := http.NewRequest(http.MethodOptions, "/foo", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Add("Origin", "https://example.org")

	middleware.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNoContent {
		t.Errorf("expected status %d, got: %d", http.StatusNoContent, recorder.Code)
	}
	assertVaryOrigin(t, recorder)
	assertCORSHeaders(t, recorder, "https://example.org", "GET, POST")
}

func TestAddCorsHeaders_RefererRequestHeader_Success(t *testing.T) {
	middleware := NewMiddleware([]string{"example.org"}, nil)

	recorder := httptest.NewRecorder()
	request, err := http.NewRequest(http.MethodOptions, "/foo", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Add("Referer", "https://example.org")

	middleware.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNoContent {
		t.Errorf("expected status %d, got: %d", http.StatusNoContent, recorder.Code)
	}
	assertVaryOrigin(t, recorder)
	assertCORSHeaders(t, recorder, "", "")
}

func TestAddCorsHeaders_NeitherRequestHeader_Success(t *testing.T) {
	middleware := NewMiddleware([]string{"example.org"}, nil)

	recorder := httptest.NewRecorder()
	request, err := http.NewRequest(http.MethodOptions, "/foo", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Add("FooBar", "https://example.org")

	middleware.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNoContent {
		t.Errorf("expected status %d, got: %d", http.StatusNoContent, recorder.Code)
	}
	assertVaryOrigin(t, recorder)
	assertCORSHeaders(t, recorder, "", "")
}

func TestAddCorsHeaders_UnparseableRequestHeader_Success(t *testing.T) {
	middleware := NewMiddleware([]string{"example.org"}, nil)

	recorder := httptest.NewRecorder()
	request, err := http.NewRequest(http.MethodOptions, "/foo", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Add("Origin", "foo-bar-bang:/\bingboom")

	middleware.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusForbidden {
		t.Errorf("expected status %d, got: %d", http.StatusForbidden, recorder.Code)
	}
	assertVaryOrigin(t, recorder)
	assertCORSHeaders(t, recorder, "", "")
}

func TestCORSOriginValidation_Options(t *testing.T) {
	tests := []struct {
		name           string
		allowedHosts   []string
		origins        []string
		expectedStatus int
		expectedOrigin string
		expectedMethod string
	}{
		{
			name:           "empty allowedHosts entry cannot match null origin",
			allowedHosts:   []string{""},
			origins:        []string{"null"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "whitespace allowedHosts entry cannot match https origin",
			allowedHosts:   []string{"", "   "},
			origins:        []string{"https://example.org"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "empty allowedHosts entry cannot match file scheme",
			allowedHosts:   []string{""},
			origins:        []string{"file://"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "null origin rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"null"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "file scheme rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"file://example.org"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "javascript scheme rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"javascript://example.org"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "ftp scheme rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"ftp://example.org"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "userinfo rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://user@example.org"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "userinfo with password rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://user:pass@example.org"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "empty userinfo rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://@example.org"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "path rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://example.org/path"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "trailing slash path rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://example.org/"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "query and fragment rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://example.org?q=1#frag"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "query only rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://example.org?q=1"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "fragment only rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://example.org#frag"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "force query rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://example.org?"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "empty fragment hash rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://example.org#"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "opaque url rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https:example.org"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "port mismatch rejected when port not allowlisted",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://example.org:9999"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "port allowed when explicitly allowlisted",
			allowedHosts:   []string{"example.org:9999"},
			origins:        []string{"https://example.org:9999"},
			expectedStatus: http.StatusNoContent,
			expectedOrigin: "https://example.org:9999",
			expectedMethod: "GET, POST",
		},
		{
			name:           "allowlisted host with port 8443 allowed",
			allowedHosts:   []string{"example.org:8443"},
			origins:        []string{"https://example.org:8443"},
			expectedStatus: http.StatusNoContent,
			expectedOrigin: "https://example.org:8443",
			expectedMethod: "GET, POST",
		},
		{
			name:           "host without port rejected when only port 8443 allowlisted",
			allowedHosts:   []string{"example.org:8443"},
			origins:        []string{"https://example.org"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "case-insensitive origin normalized to lowercase",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://EXAMPLE.ORG"},
			expectedStatus: http.StatusNoContent,
			expectedOrigin: "https://example.org",
			expectedMethod: "GET, POST",
		},
		{
			name:           "case-insensitive scheme and trimmed allowlist",
			allowedHosts:   []string{" Example.ORG "},
			origins:        []string{"HTTP://EXAMPLE.ORG"},
			expectedStatus: http.StatusNoContent,
			expectedOrigin: "http://example.org",
			expectedMethod: "GET, POST",
		},
		{
			name:           "multiple origin headers rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://example.org", "https://evil.org"},
			expectedStatus: http.StatusForbidden,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			middleware := NewMiddleware(tc.allowedHosts, nil)

			recorder := httptest.NewRecorder()
			request, err := http.NewRequest(http.MethodOptions, "/foo", nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, origin := range tc.origins {
				request.Header.Add("Origin", origin)
			}

			middleware.ServeHTTP(recorder, request)

			if recorder.Code != tc.expectedStatus {
				t.Errorf("expected status %d, got: %d", tc.expectedStatus, recorder.Code)
			}
			assertVaryOrigin(t, recorder)
			assertCORSHeaders(t, recorder, tc.expectedOrigin, tc.expectedMethod)
		})
	}
}

func TestCORSNonOptionsRequests(t *testing.T) {
	tests := []struct {
		name           string
		origin         string
		referer        string
		expectedOrigin string
		expectedMethod string
	}{
		{
			name:           "allowed origin emits CORS headers and Vary",
			origin:         "https://EXAMPLE.ORG",
			expectedOrigin: "https://example.org",
			expectedMethod: "GET, POST",
		},
		{
			name:           "disallowed origin delegates without Allow headers",
			origin:         "https://evil.org",
			expectedOrigin: "",
			expectedMethod: "",
		},
		{
			name:           "referer without origin delegates without Allow headers",
			referer:        "https://example.org",
			expectedOrigin: "",
			expectedMethod: "",
		},
		{
			name:           "absent origin delegates without Allow headers",
			expectedOrigin: "",
			expectedMethod: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			nextCalled := false
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				nextCalled = true
				w.WriteHeader(http.StatusOK)
			})
			middleware := NewMiddleware([]string{"example.org"}, next)

			recorder := httptest.NewRecorder()
			recorder.Header().Add("Vary", "Accept-Encoding")
			request, err := http.NewRequest(http.MethodGet, "/stats.js", nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.origin != "" {
				request.Header.Set("Origin", tc.origin)
			}
			if tc.referer != "" {
				request.Header.Set("Referer", tc.referer)
			}

			middleware.ServeHTTP(recorder, request)

			if !nextCalled {
				t.Fatal("expected next handler to be called")
			}
			if recorder.Code != http.StatusOK {
				t.Errorf("expected status %d, got: %d", http.StatusOK, recorder.Code)
			}
			assertVaryOrigin(t, recorder)
			if !slices.Contains(recorder.Header().Values("Vary"), "Accept-Encoding") {
				t.Errorf("expected existing Vary header value to be preserved, got: %v", recorder.Header().Values("Vary"))
			}
			assertCORSHeaders(t, recorder, tc.expectedOrigin, tc.expectedMethod)
		})
	}
}
