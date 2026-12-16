package ping

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/parkr/ping/analytics"
	"github.com/parkr/ping/cors"
	"github.com/parkr/ping/database"
	"github.com/parkr/ping/dnt"
	"github.com/parkr/ping/secgpc"
)

func TestPingEmptyReferrer(t *testing.T) {
	request, err := http.NewRequest("GET", "/ping", nil)
	if err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusBadRequest)

	expected := `(function(){console.error("empty referrer")})();`

	if recorder.Body.String() != expected {
		t.Errorf("handler returned unexpected body: got %v want %v",
			recorder.Body.String(), expected)
	}
}

func TestPingUnauthorizedHost(t *testing.T) {
	request, err := http.NewRequest("GET", "/ping", nil)
	if err != nil {
		t.Fatal(err)
	}

	request.Header.Set("Referer", "http://mehehe.org")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusUnauthorized)

	expected := `(function(){console.error("unauthorized host")})();`

	if recorder.Body.String() != expected {
		t.Errorf("handler returned unexpected body: got %v want %v",
			recorder.Body.String(), expected)
	}
}

func TestPingEmptyUserAgent(t *testing.T) {
	request, err := http.NewRequest("GET", "/ping", nil)
	if err != nil {
		t.Fatal(err)
	}

	request.Header.Set("Referer", "http://example.org")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusBadRequest)

	expected := `(function(){console.error("empty user-agent")})();`

	if recorder.Body.String() != expected {
		t.Errorf("handler returned unexpected body: got %v want %v",
			recorder.Body.String(), expected)
	}
}

func TestPingRequestNotToTrack(t *testing.T) {
	request, err := http.NewRequest("GET", "/ping", nil)
	if err != nil {
		t.Fatal(err)
	}

	request.Header.Set("Referer", "http://example.org")
	request.Header.Set("User-Agent", "go test client")
	request.Header.Set(dnt.DoNotTrackHeaderName, dnt.DoNotTrackHeaderValue)

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusNoContent)

	actual := recorder.Header().Get(dnt.DoNotTrackHeaderName)
	if actual != dnt.DoNotTrackHeaderValue {
		t.Errorf("Expected %s: %s, got: %v", dnt.DoNotTrackHeaderName, dnt.DoNotTrackHeaderValue, actual)
	}
}

func TestPingRequestGlobalPrivacyControl(t *testing.T) {
	request, err := http.NewRequest("GET", "/ping", nil)
	if err != nil {
		t.Fatal(err)
	}

	request.Header.Set("Referer", "http://example.org")
	request.Header.Set("User-Agent", "go test client")
	request.Header.Set(secgpc.SecGPCHeaderName, secgpc.SecGPCHeaderValue)

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusNoContent)

	actual := recorder.Header().Get(secgpc.SecGPCHeaderName)
	if actual != secgpc.SecGPCHeaderValue {
		t.Errorf("Expected %s: %s, got: %v", secgpc.SecGPCHeaderName, secgpc.SecGPCHeaderValue, actual)
	}
}

// BUG(jussi): Might crash because database check in database.go's init() will most
// likely return true because `checkIfSchemaExists` query doesn't include DB
func TestPingSuccess(t *testing.T) {
	var err error
	db, err = database.InitializeForTest()
	if err != nil {
		t.Fatalf("unexpected error initializing database: %+v", err)
	}

	visitCountStart, _ := analytics.ViewsForHostPath(db, "example.org", "/root")

	request, err := http.NewRequest("GET", "/ping", nil)
	if err != nil {
		t.Fatal(err)
	}

	request.Header.Set("Referer", "http://example.org/root")
	request.Header.Set("User-Agent", "go test client")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusCreated)

	expected := `(function(){})();`

	if recorder.Body.String() != expected {
		t.Errorf("handler returned unexpected body: got %v want %v",
			recorder.Body.String(), expected)
	}

	visitCountEnd, _ := analytics.ViewsForHostPath(db, "example.org", "/root")

	if visitCountEnd <= visitCountStart {
		t.Errorf("visit was not saved, got %v want %v",
			visitCountEnd, visitCountStart+1)
	}
}

func TestCountsOptionsPreflight(t *testing.T) {
	request, err := http.NewRequest(http.MethodOptions, "/counts", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Add("Origin", "https://example.org")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusNoContent)
	verifyCorsHeaders(t, recorder, "https://example.org")
}

func TestCountsMissingParam(t *testing.T) {
	request, err := http.NewRequest("POST", "/counts", nil)
	if err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusBadRequest)

	expected := `{"error":"missing param"}` + "\n"

	if recorder.Body.String() != expected {
		t.Errorf("handler returned unexpected body: got '%v' want %v",
			recorder.Body.String(), expected)
	}
}

func TestCountsMissingHostParam(t *testing.T) {
	request, err := http.NewRequest("POST", "/counts", strings.NewReader("path=/root"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusBadRequest)

	expected := `{"error":"missing param"}` + "\n"

	if recorder.Body.String() != expected {
		t.Errorf("handler returned unexpected body: got '%v' want %v",
			recorder.Body.String(), expected)
	}
}

func TestCountsValid(t *testing.T) {
	request, err := http.NewRequest("POST", "/counts", strings.NewReader("path=/root&host=example.org"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	if err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusOK)

	var body map[string]int
	json.NewDecoder(recorder.Body).Decode(&body)

	if val, ok := body["views"]; ok {
		if ok {
			if val < 1 {
				t.Errorf("Counts should have returned at least 1 view")
			}
		} else {
			t.Errorf("Counts did not return views")
		}
	}

	if val, ok := body["visitors"]; ok {
		if ok {
			if val < 1 {
				t.Errorf("Counts should have returned at least 1 visitor")
			}
		} else {
			t.Errorf("Counts did not return visitors")
		}
	}

}

func TestAllOptionsPreflight(t *testing.T) {
	request, err := http.NewRequest(http.MethodOptions, "/all", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Add("Origin", "https://example.org")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusNoContent)

	verifyCorsHeaders(t, recorder, "https://example.org")
}

func TestAllHost(t *testing.T) {
	request, err := http.NewRequest("POST", "/all", strings.NewReader("type=host"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	if err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusOK)

	var body map[string][]string
	json.NewDecoder(recorder.Body).Decode(&body)

	if len(body["entries"]) < 1 {
		t.Errorf("expected 'entries' to exist, but was '%#v'", body["entries"])
		return
	}

	expected := "example.org"
	firstElement := body["entries"][0]

	if firstElement != expected {
		t.Errorf("handler returned unexpected body: got '%v' want %v",
			firstElement, expected)
	}
}

func TestAllPath(t *testing.T) {
	request, err := http.NewRequest("POST", "/all", strings.NewReader("type=path"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	if err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"example.org"}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusOK)

	var body map[string][]string
	json.NewDecoder(recorder.Body).Decode(&body)

	if len(body["entries"]) < 1 {
		t.Errorf("expected 'entries' to exist, but was '%#v'", body["entries"])
		return
	}

	expected := "/root"
	firstElement := body["entries"][0]

	if firstElement != expected {
		t.Errorf("handler returned unexpected body: got '%v' want %v",
			firstElement, expected)
	}
}

func TestStats_Success(t *testing.T) {
	pingBaseURL := "http://ping.mywebsite.com"

	request, err := http.NewRequest("GET", "/stats.js", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Referer", pingBaseURL+"/foobar")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{"ping.mywebsite.com"}, pingBaseURL)
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusOK)
	verifyCorsHeaders(t, recorder, pingBaseURL)

	if contentType := recorder.Result().Header.Get("Content-Type"); contentType != "application/javascript; charset=utf-8" {
		t.Errorf("expected Content-Type %q, got %q", "application/javascript; charset=utf-8", contentType)
	}
	expectedContentLength := strconv.Itoa(recorder.Body.Len())
	if contentLength := recorder.Result().Header.Get("Content-Length"); contentLength != expectedContentLength {
		t.Errorf("expected Content-Length %q, got %q", expectedContentLength, contentLength)
	}

	allExpectedBodyContents := []string{
		"fetchPingStats",
		"document.addEventListener",
		"writePingStatsToHTML",
		"http://ping.mywebsite.com/counts",
	}
	for _, expectedBodyContents := range allExpectedBodyContents {
		if !strings.Contains(recorder.Body.String(), expectedBodyContents) {
			t.Errorf("handler returned body which does not contain %q: %s",
				expectedBodyContents, recorder.Body.String())
		}
	}
}

func TestHealth_NoDB(t *testing.T) {
	db = nil

	request, err := http.NewRequest("GET", "/_health", nil)
	if err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusInternalServerError)
}

func TestHealth_DB(t *testing.T) {
	var err error
	db, err = database.InitializeForTest()
	if err != nil {
		t.Errorf("unable to initialize database: %v", err)
	}

	request, err := http.NewRequest("GET", "/_health", nil)
	if err != nil {
		t.Fatal(err)
	}

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusOK)
}

func TestParseTrustedProxies(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    []netip.Prefix
		wantErr bool
	}{
		{
			name: "empty string returns nil",
			raw:  "",
			want: nil,
		},
		{
			name: "whitespace and commas only returns nil",
			raw:  "  ,  ",
			want: nil,
		},
		{
			name: "default loopbacks",
			raw:  "127.0.0.1/32,::1/128",
			want: []netip.Prefix{
				netip.MustParsePrefix("127.0.0.1/32"),
				netip.MustParsePrefix("::1/128"),
			},
		},
		{
			name: "mixed single IPs and CIDRs with spaces",
			raw:  " 10.0.0.0/8 , 192.0.2.1 , 2001:db8::/32 ",
			want: []netip.Prefix{
				netip.MustParsePrefix("10.0.0.0/8"),
				netip.MustParsePrefix("192.0.2.1/32"),
				netip.MustParsePrefix("2001:db8::/32"),
			},
		},
		{
			name:    "invalid CIDR returns error",
			raw:     "127.0.0.1/33",
			wantErr: true,
		},
		{
			name:    "invalid IP returns error",
			raw:     "not-an-ip",
			wantErr: true,
		},
		{
			name:    "valid then invalid returns error",
			raw:     "127.0.0.1, bad-cidr/24",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseTrustedProxies(tc.raw)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ParseTrustedProxies(%q) error = %v, wantErr %v", tc.raw, err, tc.wantErr)
			}
			if !tc.wantErr && !slices.Equal(got, tc.want) {
				t.Errorf("ParseTrustedProxies(%q) = %v, want %v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestPing_ClientIPExtraction(t *testing.T) {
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
			remoteAddr: "127.0.0.1:54321",
			xffHeaders: []string{"9.9.9.9, 203.0.113.5, 127.0.0.1"},
			wantIP:     "203.0.113.5",
		},
		{
			name:       "trusted IPv6 loopback proxy uses rightmost untrusted IP",
			remoteAddr: "[::1]:54321",
			xffHeaders: []string{"9.9.9.9, 2001:db8::42, ::1"},
			wantIP:     "2001:db8::42",
		},
		{
			name:       "trusted proxy walks multiple X-Forwarded-For headers right to left",
			remoteAddr: "127.0.0.1:54321",
			xffHeaders: []string{"9.9.9.9", "203.0.113.8, 127.0.0.1"},
			wantIP:     "203.0.113.8",
		},
		{
			name:       "trusted proxy with malformed X-Forwarded-For falls back to peer IP",
			remoteAddr: "127.0.0.1:54321",
			xffHeaders: []string{"not-an-ip"},
			wantIP:     "127.0.0.1",
		},
		{
			name:       "trusted proxy stops at malformed X-Forwarded-For entry",
			remoteAddr: "127.0.0.1:54321",
			xffHeaders: []string{"1.2.3.4, not-an-ip"},
			wantIP:     "127.0.0.1",
		},
		{
			name:       "trusted proxy with only trusted X-Forwarded-For hops falls back to peer IP",
			remoteAddr: "127.0.0.1:54321",
			xffHeaders: []string{"127.0.0.1, ::1"},
			wantIP:     "127.0.0.1",
		},
		{
			name:       "IPv6 remote address strips port",
			remoteAddr: "[2001:db8::1]:43210",
			xffHeaders: []string{"1.2.3.4"},
			wantIP:     "2001:db8::1",
		},
		{
			name:       "IPv6 remote address strips zone and port",
			remoteAddr: "[fe80::1%eth0]:43210",
			wantIP:     "fe80::1",
		},
		{
			name:       "trusted proxy strips IPv6 zone in X-Forwarded-For",
			remoteAddr: "[::1]:54321",
			xffHeaders: []string{"2001:db8::2%eth0, ::1"},
			wantIP:     "2001:db8::2",
		},
		{
			name:           "empty trusted proxies ignores X-Forwarded-For even from loopback",
			customTrusted:  true,
			trustedProxies: nil,
			remoteAddr:     "127.0.0.1:54321",
			xffHeaders:     []string{"1.2.3.4"},
			wantIP:         "127.0.0.1",
		},
		{
			name:           "custom CIDR trusted proxy trusts proxy range",
			customTrusted:  true,
			trustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
			remoteAddr:     "10.1.2.3:8080",
			xffHeaders:     []string{"198.51.100.7, 10.9.8.7"},
			wantIP:         "198.51.100.7",
		},
		{
			name:       "empty remote address ignores X-Forwarded-For",
			remoteAddr: "",
			xffHeaders: []string{"1.2.3.4"},
			wantIP:     "",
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

			request, err := http.NewRequest("GET", "/ping", nil)
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Referer", "http://example.org/root")
			request.Header.Set("User-Agent", "go test client")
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

func assertStatusCode(t *testing.T, recorder *httptest.ResponseRecorder, expectedCode int) {
	if recorder.Code != expectedCode {
		t.Errorf("handler expected status code %d, got %v",
			expectedCode, recorder.Code)
	}
}

func verifyCorsHeaders(t *testing.T, recorder *httptest.ResponseRecorder, origin string) {
	actual := recorder.Header().Get(cors.CorsAccessControlAllowOriginHeaderName)
	if actual != origin {
		t.Errorf("expected %s: %v, got: %v", cors.CorsAccessControlAllowOriginHeaderName, origin, actual)
	}

	expectedAllowedMethods := "GET, POST"
	actual = recorder.Header().Get(cors.CorsAccessControlAllowMethodsHeaderName)
	if actual != expectedAllowedMethods {
		t.Errorf("expected %s: %v, got: %v", cors.CorsAccessControlAllowMethodsHeaderName, expectedAllowedMethods, actual)
	}
}

func TestClose(t *testing.T) {
	origDB := db
	defer func() { db = origDB }()

	testDB, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("unexpected error initializing database: %v", err)
	}
	db = testDB

	if err := Close(); err != nil {
		t.Fatalf("expected Close() to succeed, got: %v", err)
	}
	if db != nil {
		t.Fatalf("expected db to be nil after Close()")
	}
	if err := Close(); err != nil {
		t.Fatalf("expected idempotent Close() on nil db to succeed, got: %v", err)
	}
}

func TestNilDBReturnsServiceUnavailable(t *testing.T) {
	origDB := db
	db = nil
	defer func() { db = origDB }()

	handler := NewHandler([]string{"example.org"}, "")

	t.Run("ping", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, "/ping", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Referer", "http://example.org/root")
		req.Header.Set("User-Agent", "go test client")

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assertStatusCode(t, rec, http.StatusServiceUnavailable)
		expected := `(function(){console.error("database unavailable")})();`
		if rec.Body.String() != expected {
			t.Errorf("got body %q want %q", rec.Body.String(), expected)
		}
	})

	t.Run("submit.js", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, "/submit.js", strings.NewReader("host=example.org&path=/root"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Referer", "https://example.org/")
		req.Header.Set("User-Agent", "go test client")

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assertStatusCode(t, rec, http.StatusServiceUnavailable)
		expected := `(function(){console.error("database unavailable")})();`
		if rec.Body.String() != expected {
			t.Errorf("got body %q want %q", rec.Body.String(), expected)
		}
	})

	t.Run("counts", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, "/counts", strings.NewReader("host=example.org&path=/root"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assertStatusCode(t, rec, http.StatusServiceUnavailable)
		expected := `{"error":"database unavailable"}` + "\n"
		if rec.Body.String() != expected {
			t.Errorf("got body %q want %q", rec.Body.String(), expected)
		}
	})

	t.Run("all", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, "/all", strings.NewReader("type=host"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assertStatusCode(t, rec, http.StatusServiceUnavailable)
		expected := `{"error":"database unavailable"}` + "\n"
		if rec.Body.String() != expected {
			t.Errorf("got body %q want %q", rec.Body.String(), expected)
		}
	})
}

func TestMethodNotAllowed(t *testing.T) {
	origDB := db
	testDB, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("unexpected error initializing database: %v", err)
	}
	db = testDB
	defer func() {
		_ = testDB.Close()
		db = origDB
	}()

	handler := NewHandler([]string{"example.org"}, "http://ping.mywebsite.com")

	tests := []struct {
		name       string
		method     string
		target     string
		wantStatus int
		wantAllow  string
	}{
		{"HEAD /ping.js", http.MethodHead, "/ping.js", http.StatusMethodNotAllowed, "GET"},
		{"HEAD /ping", http.MethodHead, "/ping", http.StatusMethodNotAllowed, "GET"},
		{"POST /ping", http.MethodPost, "/ping", http.StatusMethodNotAllowed, "GET"},
		{"GET /submit.js", http.MethodGet, "/submit.js?host=example.org&path=/blocked", http.StatusMethodNotAllowed, "POST"},
		{"HEAD /submit", http.MethodHead, "/submit", http.StatusMethodNotAllowed, "POST"},
		{"PUT /counts", http.MethodPut, "/counts", http.StatusMethodNotAllowed, "GET, POST"},
		{"DELETE /all", http.MethodDelete, "/all", http.StatusMethodNotAllowed, "GET, POST"},
		{"POST /_health", http.MethodPost, "/_health", http.StatusMethodNotAllowed, "GET, HEAD"},
		{"HEAD /_health", http.MethodHead, "/_health", http.StatusOK, ""},
		{"POST /stats.js", http.MethodPost, "/stats.js", http.StatusMethodNotAllowed, "GET, HEAD"},
		{"HEAD /stats.js", http.MethodHead, "/stats.js", http.StatusOK, ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(tc.method, tc.target, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Referer", "https://example.org/blocked")
			req.Header.Set("User-Agent", "go test client")

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assertStatusCode(t, rec, tc.wantStatus)
			if tc.wantAllow != "" {
				if got := rec.Header().Get("Allow"); got != tc.wantAllow {
					t.Errorf("expected Allow header %q, got %q", tc.wantAllow, got)
				}
			}
		})
	}

	views, err := analytics.ViewsForHostPath(db, "example.org", "/blocked")
	if err != nil {
		t.Fatalf("error querying views: %v", err)
	}
	if views != 0 {
		t.Errorf("expected 0 visits recorded after 405 responses, got %d", views)
	}
}

func TestBodyLimitsAndMultipartRejection(t *testing.T) {
	origDB := db
	testDB, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("unexpected error initializing database: %v", err)
	}
	db = testDB
	defer func() {
		_ = testDB.Close()
		db = origDB
	}()

	handler := NewHandler([]string{"example.org"}, "")

	t.Run("oversized body with Content-Length returns 413 on /counts", func(t *testing.T) {
		body := "host=example.org&path=/" + strings.Repeat("a", maxBodyBytes)
		req, err := http.NewRequest(http.MethodPost, "/counts", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assertStatusCode(t, rec, http.StatusRequestEntityTooLarge)
	})

	t.Run("oversized chunked body without Content-Length returns 413 on /counts", func(t *testing.T) {
		body := "host=example.org&path=/" + strings.Repeat("a", maxBodyBytes)
		req, err := http.NewRequest(http.MethodPost, "/counts", io.NopCloser(strings.NewReader(body)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assertStatusCode(t, rec, http.StatusRequestEntityTooLarge)
	})

	t.Run("exact maxBodyBytes body is allowed on /counts", func(t *testing.T) {
		prefix := "host=example.org&path=/"
		body := prefix + strings.Repeat("a", maxBodyBytes-len(prefix))
		req, err := http.NewRequest(http.MethodPost, "/counts", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assertStatusCode(t, rec, http.StatusOK)
	})

	t.Run("oversized body returns 413 on /all", func(t *testing.T) {
		body := "type=host&extra=" + strings.Repeat("a", maxBodyBytes)
		req, err := http.NewRequest(http.MethodPost, "/all", io.NopCloser(strings.NewReader(body)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assertStatusCode(t, rec, http.StatusRequestEntityTooLarge)
	})

	t.Run("multipart/form-data returns 415 on /counts", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, "/counts", strings.NewReader("--abc\r\n"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "multipart/form-data; boundary=abc")

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assertStatusCode(t, rec, http.StatusUnsupportedMediaType)
	})

	t.Run("multipart/form-data case-insensitive returns 415 on /all", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, "/all", strings.NewReader("--abc\r\n"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "MULTIPART/FORM-DATA; boundary=abc")

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assertStatusCode(t, rec, http.StatusUnsupportedMediaType)
	})

	t.Run("multipart/form-data returns 415 on /ping", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, "/ping", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "multipart/form-data; boundary=abc")
		req.Header.Set("Referer", "http://example.org/root")
		req.Header.Set("User-Agent", "go test client")

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		assertStatusCode(t, rec, http.StatusUnsupportedMediaType)
	})
}
