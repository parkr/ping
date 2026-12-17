package ping

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/parkr/ping/v2/analytics"
	"github.com/parkr/ping/v2/database"
	"github.com/parkr/ping/v2/dnt"
	"github.com/parkr/ping/v2/jsv2"
	"github.com/parkr/ping/v2/secgpc"
)

func TestPingV2_EmptyReferrer(t *testing.T) {
	request, err := http.NewRequest("GET", "/ping?v=2", nil)
	if err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	if status := recorder.Code; status != http.StatusBadRequest {
		t.Errorf("handler returned wrong status code: got %v want %v",
			status, http.StatusBadRequest)
	}

	expected := `(function(){console.error("empty referrer")})();`

	if recorder.Body.String() != expected {
		t.Errorf("handler returned unexpected body: got %v want %v",
			recorder.Body.String(), expected)
	}

}

func TestPingV2_UnauthorizedHost(t *testing.T) {
	request, err := http.NewRequest("GET", "/ping?v=2", nil)
	if err != nil {
		t.Fatal(err)
	}

	request.Header.Set("Referer", "http://mehehe.org")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	if status := recorder.Code; status != http.StatusUnauthorized {
		t.Errorf("handler returned wrong status code: got %v want %v",
			status, http.StatusForbidden)
	}

	expected := `(function(){console.error("unauthorized host")})();`

	if recorder.Body.String() != expected {
		t.Errorf("handler returned unexpected body: got %v want %v",
			recorder.Body.String(), expected)
	}
}

func TestPingV2_RequestNotToTrack(t *testing.T) {
	request, err := http.NewRequest("GET", "/ping?v=2", nil)
	if err != nil {
		t.Fatal(err)
	}

	request.Header.Set("Referer", "http://example.org")
	request.Header.Set("User-Agent", "go test client")
	request.Header.Set(dnt.DoNotTrackHeaderName, dnt.DoNotTrackHeaderValue)

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	if status := recorder.Code; status != http.StatusNoContent {
		t.Errorf("handler returned wrong status code: got %v want %v",
			status, http.StatusNoContent)
	}

	actual := recorder.Header().Get(dnt.DoNotTrackHeaderName)
	if actual != dnt.DoNotTrackHeaderValue {
		t.Errorf("Expected %s: %s, got: %v", dnt.DoNotTrackHeaderName, dnt.DoNotTrackHeaderValue, actual)
	}
}

func TestPingV2_RequestGlobalSecurityControl(t *testing.T) {
	request, err := http.NewRequest("GET", "/ping?v=2", nil)
	if err != nil {
		t.Fatal(err)
	}

	request.Header.Set("Referer", "http://example.org")
	request.Header.Set("User-Agent", "go test client")
	request.Header.Set(secgpc.SecGPCHeaderName, secgpc.SecGPCHeaderValue)

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	if status := recorder.Code; status != http.StatusNoContent {
		t.Errorf("handler returned wrong status code: got %v want %v",
			status, http.StatusNoContent)
	}

	actual := recorder.Header().Get(secgpc.SecGPCHeaderName)
	if actual != secgpc.SecGPCHeaderValue {
		t.Errorf("Expected %s: %s, got: %v", secgpc.SecGPCHeaderName, secgpc.SecGPCHeaderValue, actual)
	}
}

// BUG(jussi): Might crash because database check in database.go's init() will most
// likely return true because `checkIfSchemaExists` query doesn't include DB
func TestPingV2_Success(t *testing.T) {
	var err error
	db, err = database.InitializeForTest()
	if err != nil {
		t.Fatalf("unexpected error initializing database: %+v", err)
	}

	visitCountStart, _ := analytics.ViewsForHostPath(db, "example.org", "/root")

	request, err := http.NewRequest("GET", "/ping?v=2", nil)
	if err != nil {
		t.Fatal(err)
	}

	request.Header.Set("Referer", "http://example.org/root")
	request.Header.Set("User-Agent", "go test client")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusOK)

	expected := "function logVisit"
	if !strings.Contains(recorder.Body.String(), expected) {
		t.Errorf("pingv2 body does not contain expected string %q, got: %v",
			expected, recorder.Body.String())
	}

	visitCountEnd, _ := analytics.ViewsForHostPath(db, "example.org", "/root")

	if visitCountEnd != visitCountStart {
		t.Errorf("visit was saved but shouldn't have been, got %v want %v",
			visitCountEnd, visitCountStart)
	}
}

func TestPingV2_ConfiguredBaseURL(t *testing.T) {
	request, err := http.NewRequest("GET", "/ping?v=2", nil)
	if err != nil {
		t.Fatal(err)
	}

	request.Header.Set("Referer", "http://example.org/root")
	request.Header.Set("User-Agent", "go test client")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "https://analytics.example.net")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusOK)

	if got := recorder.Header().Get("Content-Type"); got != "application/javascript" {
		t.Errorf("Content-Type = %q, want %q", got, "application/javascript")
	}

	body := recorder.Body.String()
	wantLen := strconv.Itoa(len(body))
	if got := recorder.Header().Get("Content-Length"); got != wantLen {
		t.Errorf("Content-Length = %q, want %q", got, wantLen)
	}

	wantTarget := `new URL("https://analytics.example.net/submit.js")`
	if !strings.Contains(body, wantTarget) {
		t.Errorf("pingv2 body does not contain expected target %q, got:\n%s",
			wantTarget, body)
	}
	if strings.Contains(body, "ping.parkermoo.re") {
		t.Errorf("pingv2 body unexpectedly contains hardcoded ping.parkermoo.re:\n%s", body)
	}
}

func TestPingV2_EmptyBaseURLFallback(t *testing.T) {
	request, err := http.NewRequest("GET", "/ping.js?v=2", nil)
	if err != nil {
		t.Fatal(err)
	}

	request.Header.Set("Referer", "http://example.org/root")
	request.Header.Set("User-Agent", "go test client")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusOK)

	body := recorder.Body.String()
	wantTarget := "new URL('/submit.js', window.location.origin)"
	if !strings.Contains(body, wantTarget) {
		t.Errorf("pingv2 body does not contain expected fallback %q, got:\n%s",
			wantTarget, body)
	}
	if strings.Contains(body, "ping.parkermoo.re") {
		t.Errorf("pingv2 body unexpectedly contains hardcoded ping.parkermoo.re:\n%s", body)
	}
}

func TestSubmitV2_MissingHost(t *testing.T) {
	request, err := http.NewRequest("POST", "/submit.js", strings.NewReader("host=&path=/root"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("User-Agent", "go test client")
	request.Header.Set("Referer", "https://example.org")
	request.Header.Set("Origin", "https://example.org")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	if status := recorder.Code; status != http.StatusBadRequest {
		t.Errorf("handler returned wrong status code: got %v want %v",
			status, http.StatusBadRequest)
	}

	expected := "(function(){console.error(\"missing param\")})();"
	if recorder.Body.String() != expected {
		t.Errorf("submitv2 body is not expected string %q, got: %v",
			expected, recorder.Body.String())
	}

	verifyCorsHeaders(t, recorder, "https://example.org")
}

func TestSubmitV2_MissingPath(t *testing.T) {
	request, err := http.NewRequest("POST", "/submit.js", strings.NewReader("host=example.org&path="))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("User-Agent", "go test client")
	request.Header.Set("Referer", "https://example.org")
	request.Header.Set("Origin", "https://example.org")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	if status := recorder.Code; status != http.StatusBadRequest {
		t.Errorf("handler returned wrong status code: got %v want %v",
			status, http.StatusBadRequest)
	}

	expected := "(function(){console.error(\"missing param\")})();"
	if recorder.Body.String() != expected {
		t.Errorf("submitv2 body is not expected string %q, got: %v",
			expected, recorder.Body.String())
	}

	verifyCorsHeaders(t, recorder, "https://example.org")
}

func TestSubmitV2_InvalidHost(t *testing.T) {
	request, err := http.NewRequest("POST", "/submit.js", strings.NewReader(`host=\\.\\%21...boom%21%21&path=/root`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("User-Agent", "go test client")
	request.Header.Set("Referer", "https://example.org")
	request.Header.Set("Origin", "https://example.org")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	if status := recorder.Code; status != http.StatusBadRequest {
		t.Errorf("handler returned wrong status code: got %v want %v",
			status, http.StatusBadRequest)
	}

	expected := `(function(){console.error("invalid host")})();`
	if recorder.Body.String() != expected {
		t.Errorf("submitv2 body is not expected string %q, got: %v",
			expected, recorder.Body.String())
	}

	verifyCorsHeaders(t, recorder, "https://example.org")
}

func TestSubmitV2_UnauthorizedHost(t *testing.T) {
	request, err := http.NewRequest("POST", "/submit.js", strings.NewReader("host=unauthorized.org&path=/root"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("User-Agent", "go test client")
	request.Header.Set("Referer", "https://example.org")
	request.Header.Set("Origin", "https://example.org")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	if status := recorder.Code; status != http.StatusUnauthorized {
		t.Errorf("handler returned wrong status code: got %v want %v",
			status, http.StatusUnauthorized)
	}

	expected := "(function(){console.error(\"unauthorized host\")})();"
	if recorder.Body.String() != expected {
		t.Errorf("submitv2 body is not expected string %q, got: %v",
			expected, recorder.Body.String())
	}

	verifyCorsHeaders(t, recorder, "https://example.org")
}

func TestSubmitV2_MissingUserAgent(t *testing.T) {
	request, err := http.NewRequest("POST", "/submit.js", strings.NewReader("host=example.org&path=/root"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("User-Agent", "") // missing
	request.Header.Set("Referer", "https://example.org")
	request.Header.Set("Origin", "https://example.org")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	if status := recorder.Code; status != http.StatusBadRequest {
		t.Errorf("handler returned wrong status code: got %v want %v",
			status, http.StatusBadRequest)
	}

	expected := "(function(){console.error(\"empty user-agent\")})();"
	if recorder.Body.String() != expected {
		t.Errorf("submitv2 body is not expected string %q, got: %v",
			expected, recorder.Body.String())
	}

	verifyCorsHeaders(t, recorder, "https://example.org")
}

func TestSubmitV2_Success(t *testing.T) {
	var err error
	db, err = database.InitializeForTest()
	if err != nil {
		t.Fatalf("unexpected error initializing database: %+v", err)
	}

	visitCountStart, _ := analytics.ViewsForHostPath(db, "example.org", "/TestSubmitV2_Success")

	request, err := http.NewRequest("POST", "/submit.js", strings.NewReader("host=example.org&path=/TestSubmitV2_Success"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("User-Agent", "go test client")
	request.Header.Set("Referer", "https://example.org/")
	request.Header.Set("Origin", "https://example.org")
	request.RemoteAddr = "100.0.0.0"

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	if status := recorder.Code; status != http.StatusCreated {
		t.Errorf("handler returned wrong status code: got %v want %v",
			status, http.StatusCreated)
	}

	expected := "(function(){})();"
	if recorder.Body.String() != expected {
		t.Errorf("submitv2 body is not expected string %q, got: %v",
			expected, recorder.Body.String())
	}

	verifyCorsHeaders(t, recorder, "https://example.org")

	visitCountEnd, _ := analytics.ViewsForHostPath(db, "example.org", "/TestSubmitV2_Success")

	if visitCountEnd != visitCountStart+1 {
		t.Errorf("visit wasn't saved, got %v want %v",
			visitCountEnd, visitCountStart+1)
	}

	visit, err := database.Get(db, 1)
	if err != nil {
		t.Errorf("expected no error getting visit from db, got: %v", err)
	}

	expectedUserAgent := "go test client"
	if visit.UserAgent != expectedUserAgent {
		t.Errorf("expected visit user agent %q, got %v", expectedUserAgent, visit.UserAgent)
	}

	expectedIP := "100.0.0.0"
	if visit.IP != expectedIP {
		t.Errorf("expected visit ip %q, got: %v", expectedIP, visit.IP)
	}
}

func TestSubmitV2_Success_PreservesXForwardedForOverRemoteAddr(t *testing.T) {
	var err error
	db, err = database.InitializeForTest()
	if err != nil {
		t.Fatalf("unexpected error initializing database: %+v", err)
	}

	request, err := http.NewRequest("POST", "/submit.js", strings.NewReader("host=example.org&path=/TestSubmitV2_Success"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("User-Agent", "go test client")
	request.Header.Set("Referer", "https://example.org/")
	request.Header.Set("Origin", "https://example.org")
	request.Header.Set(xForwardedForHeaderName, "100.0.12.0")
	request.RemoteAddr = "127.0.0.1:12324"

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusCreated)

	expected := "(function(){})();"
	if recorder.Body.String() != expected {
		t.Errorf("submitv2 body is not expected string %q, got: %v",
			expected, recorder.Body.String())
	}

	verifyCorsHeaders(t, recorder, "https://example.org")

	visit, err := database.Get(db, 1)
	if err != nil {
		t.Errorf("expected no error getting visit from db, got: %v", err)
	}

	expectedIP := "100.0.12.0"
	if visit.IP != expectedIP {
		t.Errorf("expected visit ip %q, got: %v", expectedIP, visit.IP)
	}
}

func TestSubmitV2_BodyTooLarge(t *testing.T) {
	origDB := db
	testDB, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("unexpected error initializing database: %+v", err)
	}
	db = testDB
	defer func() {
		_ = testDB.Close()
		db = origDB
	}()

	handler := NewHandler([]string{"example.org"}, "")
	oversizedBody := "host=example.org&path=/" + strings.Repeat("a", maxBodyBytes)

	for _, tc := range []struct {
		name string
		body io.Reader
	}{
		{"known content length", strings.NewReader(oversizedBody)},
		{"unknown content length", io.NopCloser(strings.NewReader(oversizedBody))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, "/submit.js", tc.body)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("User-Agent", "go test client")
			req.Header.Set("Referer", "https://example.org/")
			req.Header.Set("Origin", "https://example.org")

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assertStatusCode(t, rec, http.StatusRequestEntityTooLarge)
			verifyCorsHeaders(t, rec, "https://example.org")
		})
	}
}

func TestSubmitV2_MultipartRejected(t *testing.T) {
	origDB := db
	testDB, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("unexpected error initializing database: %+v", err)
	}
	db = testDB
	defer func() {
		_ = testDB.Close()
		db = origDB
	}()

	body := "--testbound\r\nContent-Disposition: form-data; name=\"host\"\r\n\r\nexample.org\r\n--testbound\r\nContent-Disposition: form-data; name=\"path\"\r\n\r\n/multipart\r\n--testbound--\r\n"
	req, err := http.NewRequest(http.MethodPost, "/submit.js", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "multipart/form-data; boundary=testbound")
	req.Header.Set("User-Agent", "go test client")
	req.Header.Set("Referer", "https://example.org/")
	req.Header.Set("Origin", "https://example.org")

	rec := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(rec, req)

	assertStatusCode(t, rec, http.StatusUnsupportedMediaType)
	verifyCorsHeaders(t, rec, "https://example.org")

	views, err := analytics.ViewsForHostPath(db, "example.org", "/multipart")
	if err != nil {
		t.Fatalf("error querying views: %v", err)
	}
	if views != 0 {
		t.Errorf("expected 0 visits recorded for multipart request, got %d", views)
	}
}

func TestSubmitV2_OptionsPreflightStillAllowed(t *testing.T) {
	req, err := http.NewRequest(http.MethodOptions, "/submit.js", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "https://example.org")

	rec := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(rec, req)

	assertStatusCode(t, rec, http.StatusNoContent)
	verifyCorsHeaders(t, rec, "https://example.org")
}

func TestSubmitV2_ClientIPExtraction(t *testing.T) {
	origDB := db
	defer func() { db = origDB }()

	tests := []struct {
		name           string
		customTrusted  bool
		trustedProxies []netip.Prefix
		remoteAddr     string
		xffHeaders     []string
		wantIP         string
	}{
		{
			name:       "direct untrusted client ignores X-Forwarded-For and strips port",
			remoteAddr: "198.51.100.10:54321",
			xffHeaders: []string{"1.2.3.4"},
			wantIP:     "198.51.100.10",
		},
		{
			name:       "trusted loopback proxy uses rightmost untrusted IP",
			remoteAddr: "127.0.0.1:12324",
			xffHeaders: []string{"9.9.9.9, 203.0.113.5, 127.0.0.1"},
			wantIP:     "203.0.113.5",
		},
		{
			name:       "trusted loopback proxy preserves multiple X-Forwarded-For headers",
			remoteAddr: "127.0.0.1:12324",
			xffHeaders: []string{"9.9.9.9", "203.0.113.8, 127.0.0.1"},
			wantIP:     "203.0.113.8",
		},
		{
			name:       "trusted loopback proxy with malformed X-Forwarded-For falls back to peer IP",
			remoteAddr: "127.0.0.1:12324",
			xffHeaders: []string{"not-an-ip"},
			wantIP:     "127.0.0.1",
		},
		{
			name:       "IPv6 remote address strips port",
			remoteAddr: "[2001:db8::1]:43210",
			wantIP:     "2001:db8::1",
		},
		{
			name:           "empty trusted proxies ignores X-Forwarded-For even from loopback",
			customTrusted:  true,
			trustedProxies: nil,
			remoteAddr:     "127.0.0.1:12324",
			xffHeaders:     []string{"100.0.12.0"},
			wantIP:         "127.0.0.1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			testDB, err := database.InitializeForTest()
			if err != nil {
				t.Fatalf("unexpected error initializing database: %+v", err)
			}
			defer testDB.Close()
			db = testDB

			request, err := http.NewRequest("POST", "/submit.js", strings.NewReader("host=example.org&path=/TestSubmitV2_Success"))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			request.Header.Set("User-Agent", "go test client")
			request.Header.Set("Referer", "https://example.org/")
			request.Header.Set("Origin", "https://example.org")
			request.RemoteAddr = tc.remoteAddr
			for _, xff := range tc.xffHeaders {
				request.Header.Add(xForwardedForHeaderName, xff)
			}

			var handler http.Handler
			if tc.customTrusted {
				handler = NewHandlerWithTrustedProxies([]string{"example.org"}, "", tc.trustedProxies)
			} else {
				handler = NewHandler([]string{"example.org"}, "")
			}

			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			assertStatusCode(t, recorder, http.StatusCreated)
			verifyCorsHeaders(t, recorder, "https://example.org")

			visit, err := database.Get(db, 1)
			if err != nil {
				t.Fatalf("expected no error getting visit from db, got: %v", err)
			}
			if visit.IP != tc.wantIP {
				t.Errorf("visit.IP = %q, want %q", visit.IP, tc.wantIP)
			}
		})
	}
}

func TestSubmitV2_CrossTenantSpoofing(t *testing.T) {
	origDB := db
	testDB, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("unexpected error initializing database: %+v", err)
	}
	db = testDB
	defer func() {
		_ = testDB.Close()
		db = origDB
	}()

	request, err := http.NewRequest("POST", "/submit.js", strings.NewReader("host=site-b.org&path=/root"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("User-Agent", "go test client")
	request.Header.Set("Referer", "https://site-a.org/")
	request.Header.Set("Origin", "https://site-a.org")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"site-a.org", "site-b.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusUnauthorized)

	expected := `(function(){console.error("unauthorized host")})();`
	if recorder.Body.String() != expected {
		t.Errorf("submitv2 body is not expected string %q, got: %v",
			expected, recorder.Body.String())
	}

	verifyCorsHeaders(t, recorder, "https://site-a.org")

	views, err := analytics.ViewsForHostPath(db, "site-b.org", "/root")
	if err != nil {
		t.Fatalf("unexpected error querying views: %+v", err)
	}
	if views != 0 {
		t.Errorf("expected 0 views for spoofed host site-b.org, got %d", views)
	}
}

func TestSubmitV2_CaseInsensitiveHostMatch(t *testing.T) {
	origDB := db
	testDB, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("unexpected error initializing database: %+v", err)
	}
	db = testDB
	defer func() {
		_ = testDB.Close()
		db = origDB
	}()

	request, err := http.NewRequest("POST", "/submit.js", strings.NewReader("host=EXAMPLE.ORG&path=/case"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("User-Agent", "go test client")
	request.Header.Set("Referer", "https://example.org/")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusCreated)
	expected := `(function(){})();`
	if recorder.Body.String() != expected {
		t.Errorf("submitv2 body is not expected string %q, got: %v",
			expected, recorder.Body.String())
	}
}

func TestSubmitV2_HostPortMismatch(t *testing.T) {
	request, err := http.NewRequest("POST", "/submit.js", strings.NewReader("host=example.org:8080&path=/root"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("User-Agent", "go test client")
	request.Header.Set("Referer", "https://example.org/")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusUnauthorized)

	expected := `(function(){console.error("unauthorized host")})();`
	if recorder.Body.String() != expected {
		t.Errorf("submitv2 body is not expected string %q, got: %v",
			expected, recorder.Body.String())
	}
}

func TestSubmitV2_AuthoritySmuggling(t *testing.T) {
	tests := []struct {
		name string
		host string
	}{
		{name: "userinfo @", host: "example.org@evil.com"},
		{name: "query ?", host: "example.org?a=1"},
		{name: "fragment #", host: "example.org#frag"},
		{name: "path /", host: "example.org/evil"},
		{name: "backslash", host: `example.org\evil`},
		{name: "whitespace space", host: "example.org evil"},
		{name: "whitespace tab", host: "example.org\tevil"},
		{name: "control newline", host: "example.org\n"},
		{name: "control nul", host: "example.org\x00"},
		{name: "percent-encoded @", host: "example.org%40evil.com"},
		{name: "percent-encoded /", host: "example.org%2fevil"},
		{name: "invalid UTF-8", host: "example.org\xff"},
		{name: "invalid port", host: "example.org:notaport"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			form := url.Values{}
			form.Set("host", tc.host)
			form.Set("path", "/root")

			request, err := http.NewRequest("POST", "/submit.js", strings.NewReader(form.Encode()))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			request.Header.Set("User-Agent", "go test client")
			request.Header.Set("Referer", "https://example.org/")
			request.Header.Set("Origin", "https://example.org")

			recorder := httptest.NewRecorder()
			handler := NewHandler([]string{"example.org"}, "")
			handler.ServeHTTP(recorder, request)

			assertStatusCode(t, recorder, http.StatusBadRequest)

			expected := `(function(){console.error("invalid host")})();`
			if recorder.Body.String() != expected {
				t.Errorf("submitv2 body is not expected string %q, got: %v",
					expected, recorder.Body.String())
			}

			verifyCorsHeaders(t, recorder, "https://example.org")
		})
	}
}

func TestSubmitV2_InvalidPath(t *testing.T) {
	tests := []struct {
		name string
		path string
	}{
		{name: "relative path", path: "relative"},
		{name: "protocol-relative path", path: "//evil.com/x"},
		{name: "triple-slash path", path: "///evil.com/x"},
		{name: "carriage return", path: "/bad\rpath"},
		{name: "newline", path: "/bad\npath"},
		{name: "nul byte", path: "/bad\x00path"},
		{name: "tab control char", path: "/bad\tpath"},
		{name: "exceeds max length", path: "/" + strings.Repeat("a", maxSubmitPathLength)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			form := url.Values{}
			form.Set("host", "example.org")
			form.Set("path", tc.path)

			request, err := http.NewRequest("POST", "/submit.js", strings.NewReader(form.Encode()))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			request.Header.Set("User-Agent", "go test client")
			request.Header.Set("Referer", "https://example.org/")
			request.Header.Set("Origin", "https://example.org")

			recorder := httptest.NewRecorder()
			handler := NewHandler([]string{"example.org"}, "")
			handler.ServeHTTP(recorder, request)

			assertStatusCode(t, recorder, http.StatusBadRequest)

			expected := `(function(){console.error("invalid path")})();`
			if recorder.Body.String() != expected {
				t.Errorf("submitv2 body is not expected string %q, got: %v",
					expected, recorder.Body.String())
			}

			verifyCorsHeaders(t, recorder, "https://example.org")
		})
	}
}

func TestSubmitV2_MaxPathLengthAllowed(t *testing.T) {
	origDB := db
	testDB, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("unexpected error initializing database: %+v", err)
	}
	db = testDB
	defer func() {
		_ = testDB.Close()
		db = origDB
	}()

	maxPath := "/" + strings.Repeat("a", maxSubmitPathLength-1)
	form := url.Values{}
	form.Set("host", "example.org")
	form.Set("path", maxPath)

	request, err := http.NewRequest("POST", "/submit.js", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("User-Agent", "go test client")
	request.Header.Set("Referer", "https://example.org/")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusCreated)
}

func TestSubmitV2_DirectEmptyReferer(t *testing.T) {
	request, err := http.NewRequest("POST", "/submit.js", strings.NewReader("host=example.org&path=/root"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("User-Agent", "go test client")

	recorder := httptest.NewRecorder()
	submitv2Handler{}.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusBadRequest)
	expected := `(function(){console.error("invalid referrer")})();`
	if recorder.Body.String() != expected {
		t.Errorf("submitv2 body is not expected string %q, got: %v",
			expected, recorder.Body.String())
	}
}

func TestPingHandler_GetV2FastPathUsesPrecomputedScript(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "/ping?v=2", nil)
	if err != nil {
		t.Fatal(err)
	}

	h := pingHandler{
		pingBaseURL: "https://fallback.example.org",
		v2Script:    jsv2.NewScript("https://precomputed.example.org"),
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	assertStatusCode(t, rec, http.StatusOK)
	if body := rec.Body.String(); !strings.Contains(body, "https://precomputed.example.org/submit.js") || strings.Contains(body, "fallback.example.org") {
		t.Fatalf("expected GET /ping?v=2 fast path to use precomputed v2Script, got:\n%s", body)
	}

	fallbackHandler := pingHandler{pingBaseURL: "https://fallback.example.org"}
	fallbackRec := httptest.NewRecorder()
	fallbackHandler.ServeHTTP(fallbackRec, req)
	assertStatusCode(t, fallbackRec, http.StatusOK)
	if body := fallbackRec.Body.String(); !strings.Contains(body, "https://fallback.example.org/submit.js") {
		t.Fatalf("expected fallback to pingBaseURL when v2Script is nil, got:\n%s", body)
	}
}
