package cors

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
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
		{
			name:           "explicit empty origin header treated as absent",
			allowedHosts:   []string{"example.org"},
			origins:        []string{""},
			expectedStatus: http.StatusNoContent,
		},
		{
			name:           "port 8443 allowed with http scheme and mixed case",
			allowedHosts:   []string{"Example.ORG:8443"},
			origins:        []string{"HTTP://EXAMPLE.ORG:8443"},
			expectedStatus: http.StatusNoContent,
			expectedOrigin: "http://example.org:8443",
			expectedMethod: "GET, POST",
		},
		{
			name:           "ipv6 localhost with port allowed",
			allowedHosts:   []string{"[::1]:8080"},
			origins:        []string{"https://[::1]:8080"},
			expectedStatus: http.StatusNoContent,
			expectedOrigin: "https://[::1]:8080",
			expectedMethod: "GET, POST",
		},
		{
			name:           "ipv6 uppercase hex normalized",
			allowedHosts:   []string{"[2001:DB8::1]:8080"},
			origins:        []string{"HTTPS://[2001:DB8::1]:8080"},
			expectedStatus: http.StatusNoContent,
			expectedOrigin: "https://[2001:db8::1]:8080",
			expectedMethod: "GET, POST",
		},
		{
			name:           "ipv6 host port mismatch rejected",
			allowedHosts:   []string{"[::1]:8080"},
			origins:        []string{"https://[::1]:9090"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "oversized disallowed origin with path rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://example.org/" + strings.Repeat("a", 500)},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "oversized disallowed subdomain rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://" + strings.Repeat("a", 500) + ".example.org"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "percent-encoded host rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://example%2eorg"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "percent-encoded uppercase host rejected",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://EXAMPLE%2EORG"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "non-ascii origin rejected for ascii allowlist",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://ex\u212Aample.org"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "short non-ascii origin rejected for ascii allowlist",
			allowedHosts:   []string{"example.org"},
			origins:        []string{"https://café.org"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "non-ascii allowlisted host works case-insensitively",
			allowedHosts:   []string{"café.example.org"},
			origins:        []string{"HTTPS://CAFÉ.EXAMPLE.ORG"},
			expectedStatus: http.StatusNoContent,
			expectedOrigin: "https://café.example.org",
			expectedMethod: "GET, POST",
		},
		{
			name:           "mixed ascii and non-ascii allowlist allows ascii case-insensitively",
			allowedHosts:   []string{"example.org", "café.example.org"},
			origins:        []string{"HTTPS://EXAMPLE.ORG"},
			expectedStatus: http.StatusNoContent,
			expectedOrigin: "https://example.org",
			expectedMethod: "GET, POST",
		},
		{
			name:           "mixed ascii and non-ascii allowlist rejects oversized uppercase ascii origin",
			allowedHosts:   []string{"example.org", "café.example.org"},
			origins:        []string{"HTTPS://" + strings.Repeat("A", 500) + ".ORG"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "mixed ascii and non-ascii allowlist rejects moderately oversized uppercase ascii origin",
			allowedHosts:   []string{"example.org", "café.example.org"},
			origins:        []string{"HTTPS://" + strings.Repeat("A", 40) + ".ORG"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "mixed ascii and non-ascii allowlist rejects oversized uppercase non-ascii origin",
			allowedHosts:   []string{"example.org", "café.example.org"},
			origins:        []string{"HTTPS://CAFÉ." + strings.Repeat("A", 500) + ".ORG"},
			expectedStatus: http.StatusForbidden,
		},
		{
			name:           "non-ascii allowlist handles unicode case-conversion shrinkage from kelvin sign",
			allowedHosts:   []string{"kkkkk.org", "café.org"},
			origins:        []string{"HTTPS://\u212A\u212A\u212A\u212A\u212A.ORG"},
			expectedStatus: http.StatusNoContent,
			expectedOrigin: "https://kkkkk.org",
			expectedMethod: "GET, POST",
		},
		{
			name:           "non-ascii allowlist handles unicode case-conversion shrinkage from angstrom sign",
			allowedHosts:   []string{"åååå.org"},
			origins:        []string{"HTTPS://\u212B\u212B\u212B\u212B.ORG"},
			expectedStatus: http.StatusNoContent,
			expectedOrigin: "https://åååå.org",
			expectedMethod: "GET, POST",
		},
		{
			name:           "long allowlisted host over stack buffer size allowed case-insensitively",
			allowedHosts:   []string{strings.Repeat("a", 260) + ".org"},
			origins:        []string{"HTTPS://" + strings.Repeat("A", 260) + ".ORG"},
			expectedStatus: http.StatusNoContent,
			expectedOrigin: "https://" + strings.Repeat("a", 260) + ".org",
			expectedMethod: "GET, POST",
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

func TestNewMiddleware_RejectsMalformedAllowedHosts(t *testing.T) {
	malformedHosts := []string{
		"",
		"   ",
		"example.org/foo",
		"user@example.org",
		"user:pass@example.org",
		"example.org#frag",
		"example.org#",
		"example.org?q=1",
		"example.org?",
		"https://example.org",
		"http://example.org",
		"example%2eorg",
		"ex ample.org",
	}

	for _, host := range malformedHosts {
		t.Run(host, func(t *testing.T) {
			middleware := NewMiddleware([]string{host}, nil)
			if len(middleware.allowedOrigins) != 0 {
				t.Fatalf("expected allowedOrigins to be empty for malformed host %q, got: %v", host, middleware.allowedOrigins)
			}

			for _, origin := range []string{"https://example.org", "https://" + host} {
				recorder := httptest.NewRecorder()
				request, err := http.NewRequest(http.MethodOptions, "/foo", nil)
				if err != nil {
					t.Fatal(err)
				}
				request.Header.Set("Origin", origin)

				middleware.ServeHTTP(recorder, request)

				if recorder.Code != http.StatusForbidden {
					t.Errorf("origin %q: expected status %d, got: %d", origin, http.StatusForbidden, recorder.Code)
				}
				assertVaryOrigin(t, recorder)
				assertCORSHeaders(t, recorder, "", "")
			}
		})
	}
}

func TestCORSOriginBound_NonASCIIAllowlist(t *testing.T) {
	middleware := NewMiddleware([]string{"example.org", "café.example.org"}, nil)
	if middleware.maxOriginLen != len("https://café.example.org") {
		t.Fatalf("expected maxOriginLen %d, got: %d", len("https://café.example.org"), middleware.maxOriginLen)
	}
	if middleware.maxOriginInputLen <= middleware.maxOriginLen {
		t.Fatalf("expected maxOriginInputLen (%d) > maxOriginLen (%d)", middleware.maxOriginInputLen, middleware.maxOriginLen)
	}

	oversizedASCII := "HTTPS://" + strings.Repeat("A", 500) + ".ORG"
	oversizedNonASCII := "HTTPS://CAFÉ." + strings.Repeat("A", 500) + ".ORG"
	mediumASCII := "HTTPS://" + strings.Repeat("A", 40) + ".ORG"

	for _, origin := range []string{oversizedASCII, oversizedNonASCII, mediumASCII} {
		if sanitized, ok := middleware.allowCORSOrigin(origin); ok || sanitized != "" {
			t.Fatalf("expected oversized origin %q to be rejected, got (%q, %v)", origin, sanitized, ok)
		}
	}
}
