package ping

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/parkr/ping/v2/analytics"
	"github.com/parkr/ping/v2/cors"
	"github.com/parkr/ping/v2/database"
	"github.com/parkr/ping/v2/dnt"
	"github.com/parkr/ping/v2/secgpc"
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

func TestCountsUnauthorizedHost(t *testing.T) {
	cases := []struct {
		name         string
		allowedHosts []string
		form         string
	}{
		{
			name:         "unallowed host",
			allowedHosts: []string{"example.org"},
			form:         "path=/root&host=evil.org",
		},
		{
			name:         "empty allowlist ignores empty strings",
			allowedHosts: []string{"", " "},
			form:         "path=/root&host=example.org",
		},
		{
			name:         "whitespace-only host rejected",
			allowedHosts: []string{"example.org", ""},
			form:         "path=/root&host=%20%20%20",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request, err := http.NewRequest("POST", "/counts", strings.NewReader(tc.form))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

			recorder := httptest.NewRecorder()
			handler := NewHandler(tc.allowedHosts, "")
			handler.ServeHTTP(recorder, request)

			assertStatusCode(t, recorder, http.StatusUnauthorized)

			expected := `{"error":"unauthorized host"}` + "\n"
			if recorder.Body.String() != expected {
				t.Errorf("handler returned unexpected body: got %q want %q",
					recorder.Body.String(), expected)
			}
		})
	}
}

func TestCountsAllowedHostNormalized(t *testing.T) {
	origDB := db
	defer func() { db = origDB }()

	testDB, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("unexpected error initializing database: %+v", err)
	}
	defer testDB.Close()
	db = testDB

	visit := &database.Visit{
		IP:        "127.0.0.1",
		Host:      "example.org",
		Path:      "/root",
		UserAgent: "go test client",
		CreatedAt: "2026-01-01 00:00:00",
	}
	if err := visit.Save(db); err != nil {
		t.Fatalf("unexpected error saving visit: %v", err)
	}

	request, err := http.NewRequest("POST", "/counts", strings.NewReader("path=/root&host=example.org"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	recorder := httptest.NewRecorder()
	handler := NewHandler([]string{" Example.ORG ", ""}, "")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusOK)

	var body map[string]int
	if err := json.NewDecoder(recorder.Body).Decode(&body); err != nil {
		t.Fatalf("unexpected error decoding body: %v", err)
	}
	if body["views"] != 1 || body["visitors"] != 1 {
		t.Errorf("expected 1 view and 1 visitor, got %+v", body)
	}

	// Verify request host is also trimmed/lowercased against allowlist.
	request2, err := http.NewRequest("POST", "/counts", strings.NewReader("path=/root&host=%20EXAMPLE.ORG%20"))
	if err != nil {
		t.Fatal(err)
	}
	request2.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	recorder2 := httptest.NewRecorder()
	NewHandler([]string{"example.org"}, "").ServeHTTP(recorder2, request2)
	assertStatusCode(t, recorder2, http.StatusOK)
}

func TestCountsExactJSONSerialization(t *testing.T) {
	origDB := db
	defer func() { db = origDB }()

	testDB, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("unexpected error initializing database: %+v", err)
	}
	defer testDB.Close()
	db = testDB

	_, err = db.Exec(`
		INSERT INTO visits (ip, host, path, user_agent, created_at) VALUES
		('10.0.0.1', 'example.org', '/exact', 'ua', '2026-01-01 00:00:00'),
		('10.0.0.1', 'example.org', '/exact', 'ua', '2026-01-01 00:00:01'),
		('10.0.0.2', 'example.org', '/exact', 'ua', '2026-01-01 00:00:02');`)
	if err != nil {
		t.Fatalf("unexpected error seeding visits: %v", err)
	}

	handler := NewHandler([]string{"example.org"}, "")

	for _, tc := range []struct {
		name     string
		target   string
		wantBody string
	}{
		{
			name:     "non-zero counts",
			target:   "/counts?host=example.org&path=/exact",
			wantBody: `{"views":3,"visitors":2}`,
		},
		{
			name:     "zero counts",
			target:   "/counts?host=example.org&path=/missing",
			wantBody: `{"views":0,"visitors":0}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, tc.target, nil)
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assertStatusCode(t, rec, http.StatusOK)
			if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
				t.Errorf("Content-Type = %q, want %q", ct, "application/json; charset=utf-8")
			}
			if got := rec.Body.String(); got != tc.wantBody {
				t.Errorf("body = %q, want %q", got, tc.wantBody)
			}
		})
	}
}

func TestAllOptionsPreflight(t *testing.T) {
	t.Run("disabled when adminToken is empty", func(t *testing.T) {
		request, err := http.NewRequest(http.MethodOptions, "/all", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Add("Origin", "https://example.org")

		recorder := httptest.NewRecorder()
		handler := NewHandler([]string{"example.org"}, "")
		handler.ServeHTTP(recorder, request)

		assertStatusCode(t, recorder, http.StatusNotFound)
		verifyNoCorsHeaders(t, recorder)
	})

	t.Run("unauthorized when adminToken set without Bearer token", func(t *testing.T) {
		request, err := http.NewRequest(http.MethodOptions, "/all", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Add("Origin", "https://example.org")

		recorder := httptest.NewRecorder()
		handler := NewHandlerWithAdminToken([]string{"example.org"}, "", "test-secret")
		handler.ServeHTTP(recorder, request)

		assertStatusCode(t, recorder, http.StatusUnauthorized)
		verifyNoCorsHeaders(t, recorder)
	})
}

func TestAllDisabledByDefault(t *testing.T) {
	for _, tc := range []struct {
		name   string
		method string
		target string
		body   string
		auth   string
	}{
		{name: "get without auth", method: http.MethodGet, target: "/all?type=host"},
		{name: "post without auth", method: http.MethodPost, target: "/all", body: "type=host"},
		{name: "empty bearer token", method: http.MethodGet, target: "/all?type=host", auth: "Bearer "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, err := http.NewRequest(tc.method, tc.target, strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			if tc.body != "" {
				request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}
			if tc.auth != "" {
				request.Header.Set("Authorization", tc.auth)
			}

			recorder := httptest.NewRecorder()
			handler := NewHandler([]string{"example.org"}, "")
			handler.ServeHTTP(recorder, request)

			assertStatusCode(t, recorder, http.StatusNotFound)
			verifyNoCorsHeaders(t, recorder)
		})
	}
}

func TestAllUnauthorized(t *testing.T) {
	cases := []struct {
		name string
		auth string
	}{
		{name: "missing header", auth: ""},
		{name: "wrong scheme", auth: "Basic dGVzdC1zZWNyZXQ="},
		{name: "bare bearer", auth: "Bearer"},
		{name: "empty bearer", auth: "Bearer "},
		{name: "wrong token", auth: "Bearer wrong-secret"},
		{name: "prefix token", auth: "Bearer test-secre"},
		{name: "extended token", auth: "Bearer test-secret-extra"},
	}

	handler := NewHandlerWithAdminToken([]string{"example.org"}, "", "test-secret")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request, err := http.NewRequest(http.MethodGet, "/all?type=host", nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.auth != "" {
				request.Header.Set("Authorization", tc.auth)
			}

			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)

			assertStatusCode(t, recorder, http.StatusUnauthorized)
			verifyNoCorsHeaders(t, recorder)
		})
	}
}

func TestAllHost(t *testing.T) {
	request, err := http.NewRequest("POST", "/all", strings.NewReader("type=host"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Authorization", "Bearer test-secret")
	request.Header.Set("Origin", "https://example.org")

	recorder := httptest.NewRecorder()
	handler := NewHandlerWithAdminToken([]string{"example.org"}, "", "test-secret")
	handler.ServeHTTP(recorder, request)

	assertStatusCode(t, recorder, http.StatusOK)
	verifyNoCorsHeaders(t, recorder)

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
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Authorization", "Bearer test-secret")

	recorder := httptest.NewRecorder()
	handler := NewHandlerWithAdminToken([]string{"example.org"}, "", "test-secret")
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

func TestAllPagination(t *testing.T) {
	origDB := db
	defer func() { db = origDB }()

	testDB, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("unexpected error initializing database: %+v", err)
	}
	defer testDB.Close()
	db = testDB

	handler := NewHandlerWithAdminToken([]string{"example.org"}, "", "test-secret")

	doAll := func(target string) *httptest.ResponseRecorder {
		req, err := http.NewRequest(http.MethodGet, target, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer test-secret")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// Empty DB returns []string{} (not null).
	rec := doAll("/all?type=path")
	assertStatusCode(t, rec, http.StatusOK)
	if rec.Body.String() != `{"entries":[]}` {
		t.Fatalf("expected empty JSON array, got %s", rec.Body.String())
	}

	// Insert 1005 distinct paths to verify default (100), max (1000), and offset slicing.
	tx, err := db.Beginx()
	if err != nil {
		t.Fatalf("unexpected error starting transaction: %v", err)
	}
	for i := 0; i < 1005; i++ {
		_, err := tx.Exec(
			`INSERT INTO visits (ip, host, path, user_agent, created_at) VALUES (?, ?, ?, ?, ?)`,
			"127.0.0.1", "example.org", fmt.Sprintf("/p%04d", i), "go test client", "2026-01-01 00:00:00",
		)
		if err != nil {
			t.Fatalf("unexpected error inserting row %d: %v", i, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("unexpected error committing transaction: %v", err)
	}

	// Default limit = 100, offset = 0.
	rec = doAll("/all?type=path")
	assertStatusCode(t, rec, http.StatusOK)
	var body map[string][]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if len(body["entries"]) != 100 {
		t.Fatalf("expected default 100 entries, got %d", len(body["entries"]))
	}
	if body["entries"][0] != "/p0000" || body["entries"][99] != "/p0099" {
		t.Errorf("unexpected default page bounds: first=%q last=%q", body["entries"][0], body["entries"][99])
	}

	// Explicit limit & offset.
	rec = doAll("/all?type=path&limit=2&offset=3")
	assertStatusCode(t, rec, http.StatusOK)
	body = nil
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if len(body["entries"]) != 2 || body["entries"][0] != "/p0003" || body["entries"][1] != "/p0004" {
		t.Errorf("unexpected sliced entries: %+v", body["entries"])
	}

	// Limit above max (1000) is clamped to 1000.
	rec = doAll("/all?type=path&limit=1500")
	assertStatusCode(t, rec, http.StatusOK)
	body = nil
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if len(body["entries"]) != 1000 {
		t.Errorf("expected clamped 1000 entries, got %d", len(body["entries"]))
	}

	// Partial tail page (analytics.ListDistinctColumn caps at 1000 ordered rows).
	rec = doAll("/all?type=path&limit=10&offset=995")
	assertStatusCode(t, rec, http.StatusOK)
	body = nil
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if len(body["entries"]) != 5 || body["entries"][0] != "/p0995" || body["entries"][4] != "/p0999" {
		t.Errorf("unexpected tail entries: %+v", body["entries"])
	}

	// Out-of-range offset returns []string{} without panicking.
	for _, target := range []string{"/all?type=path&limit=10&offset=1000", "/all?type=path&offset=999999"} {
		rec = doAll(target)
		assertStatusCode(t, rec, http.StatusOK)
		if rec.Body.String() != `{"entries":[]}` {
			t.Errorf("%s: expected empty JSON array, got %s", target, rec.Body.String())
		}
	}

	// Invalid pagination parameters return 400.
	for _, target := range []string{
		"/all?type=path&limit=0",
		"/all?type=path&limit=-1",
		"/all?type=path&limit=abc",
		"/all?type=path&offset=-1",
		"/all?type=path&offset=abc",
	} {
		rec = doAll(target)
		assertStatusCode(t, rec, http.StatusBadRequest)
	}
}

func TestStats_Success(t *testing.T) {
	pingBaseURL := "http://ping.mywebsite.com"

	request, err := http.NewRequest("GET", "/stats.js", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Referer", pingBaseURL+"/foobar")
	request.Header.Set("Origin", pingBaseURL)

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

func TestSecurityHeadersAllEndpoints(t *testing.T) {
	origDB := db
	defer func() { db = origDB }()

	testDB, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("unexpected error initializing database: %+v", err)
	}
	defer testDB.Close()
	db = testDB

	handler := NewHandlerWithAdminToken([]string{"example.org"}, "http://example.org", "test-secret")

	testCases := []struct {
		name                string
		method              string
		target              string
		body                string
		headers             map[string]string
		expectedCode        int
		expectedContentType string
	}{
		{
			name:                "health",
			method:              http.MethodGet,
			target:              "/_health",
			expectedCode:        http.StatusOK,
			expectedContentType: "text/plain; charset=utf-8",
		},
		{
			name:         "health_method_not_allowed",
			method:       http.MethodPost,
			target:       "/_health",
			expectedCode: http.StatusMethodNotAllowed,
		},
		{
			name:   "ping_v1",
			method: http.MethodGet,
			target: "/ping",
			headers: map[string]string{
				"Referer":    "http://example.org/root",
				"User-Agent": "go test client",
			},
			expectedCode:        http.StatusCreated,
			expectedContentType: "application/javascript; charset=utf-8",
		},
		{
			name:   "ping_js",
			method: http.MethodGet,
			target: "/ping.js",
			headers: map[string]string{
				"Referer":    "http://example.org/root",
				"User-Agent": "go test client",
			},
			expectedCode:        http.StatusCreated,
			expectedContentType: "application/javascript; charset=utf-8",
		},
		{
			name:   "ping_v2",
			method: http.MethodGet,
			target: "/ping?v=2",
			headers: map[string]string{
				"Referer":    "http://example.org/root",
				"User-Agent": "go test client",
			},
			expectedCode:        http.StatusOK,
			expectedContentType: "application/javascript",
		},
		{
			name:   "ping_dnt",
			method: http.MethodGet,
			target: "/ping",
			headers: map[string]string{
				"Referer":    "http://example.org/root",
				"User-Agent": "go test client",
				"DNT":        "1",
			},
			expectedCode: http.StatusNoContent,
		},
		{
			name:   "ping_sec_gpc",
			method: http.MethodGet,
			target: "/ping",
			headers: map[string]string{
				"Referer":    "http://example.org/root",
				"User-Agent": "go test client",
				"Sec-GPC":    "1",
			},
			expectedCode: http.StatusNoContent,
		},
		{
			name:   "submit",
			method: http.MethodPost,
			target: "/submit",
			body:   "host=example.org&path=/root",
			headers: map[string]string{
				"Content-Type": "application/x-www-form-urlencoded",
				"Referer":      "https://example.org/",
				"User-Agent":   "go test client",
			},
			expectedCode:        http.StatusCreated,
			expectedContentType: "application/javascript; charset=utf-8",
		},
		{
			name:   "submit_js",
			method: http.MethodPost,
			target: "/submit.js",
			body:   "host=example.org&path=/root",
			headers: map[string]string{
				"Content-Type": "application/x-www-form-urlencoded",
				"Referer":      "https://example.org/",
				"User-Agent":   "go test client",
			},
			expectedCode:        http.StatusCreated,
			expectedContentType: "application/javascript; charset=utf-8",
		},
		{
			name:   "counts",
			method: http.MethodPost,
			target: "/counts",
			body:   "host=example.org&path=/root",
			headers: map[string]string{
				"Content-Type": "application/x-www-form-urlencoded",
			},
			expectedCode:        http.StatusOK,
			expectedContentType: "application/json; charset=utf-8",
		},
		{
			name:                "counts_missing_param",
			method:              http.MethodPost,
			target:              "/counts",
			expectedCode:        http.StatusBadRequest,
			expectedContentType: "application/json; charset=utf-8",
		},
		{
			name:   "counts_options",
			method: http.MethodOptions,
			target: "/counts",
			headers: map[string]string{
				"Origin": "https://example.org",
			},
			expectedCode: http.StatusNoContent,
		},
		{
			name:   "all",
			method: http.MethodPost,
			target: "/all",
			body:   "type=host",
			headers: map[string]string{
				"Content-Type":  "application/x-www-form-urlencoded",
				"Authorization": "Bearer test-secret",
			},
			expectedCode:        http.StatusOK,
			expectedContentType: "application/json; charset=utf-8",
		},
		{
			name:                "stats_js",
			method:              http.MethodGet,
			target:              "/stats.js",
			expectedCode:        http.StatusOK,
			expectedContentType: "application/javascript; charset=utf-8",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			request, err := http.NewRequest(tc.method, tc.target, strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			for k, v := range tc.headers {
				request.Header.Set(k, v)
			}

			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)

			assertStatusCode(t, recorder, tc.expectedCode)
			verifySecurityHeaders(t, recorder)
			if tc.expectedContentType != "" {
				actualContentType := recorder.Header().Get("Content-Type")
				if actualContentType != tc.expectedContentType {
					t.Errorf("expected Content-Type %q, got %q", tc.expectedContentType, actualContentType)
				}
			}
		})
	}
}

func TestClosedDBErrorsAreSanitized(t *testing.T) {
	origDB := db
	defer func() { db = origDB }()

	closedDB, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("unexpected error initializing database: %+v", err)
	}
	if err := closedDB.Close(); err != nil {
		t.Fatalf("unexpected error closing database: %+v", err)
	}
	db = closedDB

	handler := NewHandlerWithAdminToken([]string{"example.org"}, "", "test-secret")

	testCases := []struct {
		name                string
		method              string
		target              string
		body                string
		headers             map[string]string
		expectedBody        string
		expectedContentType string
	}{
		{
			name:                "health",
			method:              http.MethodGet,
			target:              "/_health",
			expectedBody:        "database unavailable\n",
			expectedContentType: "text/plain; charset=utf-8",
		},
		{
			name:   "ping",
			method: http.MethodGet,
			target: "/ping",
			headers: map[string]string{
				"Referer":    "http://example.org/root",
				"User-Agent": "go test client",
			},
			expectedBody:        `(function(){console.error("unable to record visit")})();`,
			expectedContentType: "application/javascript; charset=utf-8",
		},
		{
			name:   "counts",
			method: http.MethodPost,
			target: "/counts",
			body:   "host=example.org&path=/root",
			headers: map[string]string{
				"Content-Type": "application/x-www-form-urlencoded",
			},
			expectedBody:        `{"error":"unable to query analytics"}` + "\n",
			expectedContentType: "application/json; charset=utf-8",
		},
		{
			name:   "all_host",
			method: http.MethodPost,
			target: "/all",
			body:   "type=host",
			headers: map[string]string{
				"Content-Type":  "application/x-www-form-urlencoded",
				"Authorization": "Bearer test-secret",
			},
			expectedBody:        `{"error":"unable to query analytics"}` + "\n",
			expectedContentType: "application/json; charset=utf-8",
		},
		{
			name:   "all_path",
			method: http.MethodPost,
			target: "/all",
			body:   "type=path",
			headers: map[string]string{
				"Content-Type":  "application/x-www-form-urlencoded",
				"Authorization": "Bearer test-secret",
			},
			expectedBody:        `{"error":"unable to query analytics"}` + "\n",
			expectedContentType: "application/json; charset=utf-8",
		},
	}

	leakedSubstrings := []string{"database is closed", "sql:", "sqlite"}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			request, err := http.NewRequest(tc.method, tc.target, strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			for k, v := range tc.headers {
				request.Header.Set(k, v)
			}

			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)

			assertStatusCode(t, recorder, http.StatusInternalServerError)
			verifySecurityHeaders(t, recorder)

			actualContentType := recorder.Header().Get("Content-Type")
			if actualContentType != tc.expectedContentType {
				t.Errorf("expected Content-Type %q, got %q", tc.expectedContentType, actualContentType)
			}

			body := recorder.Body.String()
			if body != tc.expectedBody {
				t.Errorf("handler returned unexpected body: got %q want %q", body, tc.expectedBody)
			}
			for _, leaked := range leakedSubstrings {
				if strings.Contains(strings.ToLower(body), leaked) {
					t.Errorf("response body leaked internal error %q: %q", leaked, body)
				}
			}
		})
	}
}

func TestPingV1InvalidReferrerSanitized(t *testing.T) {
	testCases := []struct {
		name    string
		referer string
	}{
		{name: "empty", referer: ""},
		{name: "malformed", referer: "://bad"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			request, err := http.NewRequest(http.MethodGet, "/ping", nil)
			if err != nil {
				t.Fatal(err)
			}
			if tc.referer != "" {
				request.Header.Set("Referer", tc.referer)
			}

			recorder := httptest.NewRecorder()
			(pingHandler{}).pingv1(recorder, request)

			assertStatusCode(t, recorder, http.StatusBadRequest)
			expected := `(function(){console.error("invalid referrer")})();`
			if recorder.Body.String() != expected {
				t.Errorf("handler returned unexpected body: got %q want %q", recorder.Body.String(), expected)
			}
		})
	}
}

func TestWriteJsonResponseMarshalErrorSanitized(t *testing.T) {
	recorder := httptest.NewRecorder()
	writeJsonResponse(recorder, make(chan int))

	assertStatusCode(t, recorder, http.StatusInternalServerError)
	actualContentType := recorder.Header().Get("Content-Type")
	if actualContentType != "application/json; charset=utf-8" {
		t.Errorf("expected Content-Type %q, got %q", "application/json; charset=utf-8", actualContentType)
	}
	expected := `{"error":"unable to serialize response"}` + "\n"
	if recorder.Body.String() != expected {
		t.Errorf("unexpected body: got %q want %q", recorder.Body.String(), expected)
	}
}

func assertStatusCode(t *testing.T, recorder *httptest.ResponseRecorder, expectedCode int) {
	if recorder.Code != expectedCode {
		t.Errorf("handler expected status code %d, got %v",
			expectedCode, recorder.Code)
	}
}

func verifySecurityHeaders(t *testing.T, recorder *httptest.ResponseRecorder) {
	t.Helper()

	expectedHeaders := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Cache-Control":          "no-store",
	}
	for name, expected := range expectedHeaders {
		if actual := recorder.Header().Get(name); actual != expected {
			t.Errorf("expected %s: %q, got %q", name, expected, actual)
		}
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

	if !slices.Contains(recorder.Header().Values("Vary"), "Origin") {
		t.Errorf("expected Vary header to include Origin, got: %v", recorder.Header().Values("Vary"))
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

	handler := NewHandlerWithAdminToken([]string{"example.org"}, "", "test-secret")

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
		req.Header.Set("Authorization", "Bearer test-secret")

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

	handler := NewHandlerWithAdminToken([]string{"example.org"}, "http://ping.mywebsite.com", "test-secret")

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
			req.Header.Set("Authorization", "Bearer test-secret")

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

	handler := NewHandlerWithAdminToken([]string{"example.org"}, "", "test-secret")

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
		req.Header.Set("Authorization", "Bearer test-secret")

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
		req.Header.Set("Authorization", "Bearer test-secret")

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

func verifyNoCorsHeaders(t *testing.T, recorder *httptest.ResponseRecorder) {
	if actual := recorder.Header().Get(cors.CorsAccessControlAllowOriginHeaderName); actual != "" {
		t.Errorf("expected no %s header, got: %v", cors.CorsAccessControlAllowOriginHeaderName, actual)
	}
	if actual := recorder.Header().Get(cors.CorsAccessControlAllowMethodsHeaderName); actual != "" {
		t.Errorf("expected no %s header, got: %v", cors.CorsAccessControlAllowMethodsHeaderName, actual)
	}
}

func TestIsValidHost_Differential(t *testing.T) {
	referenceIsValidHost := func(host string) bool {
		if host == "" || !utf8.ValidString(host) {
			return false
		}
		for _, r := range host {
			if r == '/' || r == '\\' || r == '?' || r == '#' || r == '@' || unicode.IsSpace(r) || unicode.IsControl(r) {
				return false
			}
		}
		u, err := url.Parse("https://" + host)
		if err != nil {
			return false
		}
		return u.User == nil && u.Host == host && u.Path == "" && u.RawQuery == "" && u.Fragment == ""
	}

	hosts := []string{
		"",
		"example.org",
		"sub.example.org:8080",
		"EXAMPLE.ORG",
		"127.0.0.1",
		"127.0.0.1:8080",
		"[::1]",
		"[::1]:8080",
		"[fe80::1%25eth0]",
		"[::1",
		"[127.0.0.1]",
		"example.org:",
		":8080",
		"example.org:0",
		"example.org:notaport",
		"example.org:80:80",
		"user@example.org",
		"example.org@evil.com",
		"example.org/evil",
		`example.org\evil`,
		"example.org?a=1",
		"example.org#frag",
		"example.org evil",
		"example.org\tevil",
		"example.org\nevil",
		"example.org\revil",
		"example.org\x00",
		"example.org\x7f",
		"example.org\u00a0",
		"example.org\u0085",
		"example.org%40evil.com",
		"example.org%2fevil",
		"café.example.org",
		"example.org\xff",
		"..",
		"-",
		"_invalid_",
		"[::1]/foo",
		"[::1]\u00a0",
	}

	for _, host := range hosts {
		got := isValidHost(host)
		want := referenceIsValidHost(host)
		if got != want {
			t.Errorf("isValidHost(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestIsValidPath_Differential(t *testing.T) {
	referenceIsValidPath := func(path string) bool {
		if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || len(path) > maxSubmitPathLength {
			return false
		}
		for _, r := range path {
			if unicode.IsControl(r) {
				return false
			}
		}
		return true
	}

	paths := []string{
		"",
		"/",
		"//",
		"//evil.com/x",
		"///evil.com/x",
		"relative",
		"/2026/12/hello-world?utm_source=feed#top",
		"/café/日本語",
		"/raw\x9bbyte",
		"/ctrl\x00path",
		"/ctrl\npath",
		"/ctrl\rpath",
		"/ctrl\tpath",
		"/ctrl\x1fpath",
		"/ctrl\x7fpath",
		"/c1\u0085path",
		"/c1\u009bpath",
		"/sep\u2028path",
		"/\x00",
		"/" + strings.Repeat("a", maxSubmitPathLength-1),
		"/" + strings.Repeat("a", maxSubmitPathLength),
	}

	for _, path := range paths {
		got := isValidPath(path)
		want := referenceIsValidPath(path)
		if got != want {
			t.Errorf("isValidPath(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestExtractClientIP_XFFEdgeCases(t *testing.T) {
	tests := []struct {
		name       string
		remoteAddr string
		xffHeaders []string
		want       string
	}{
		{
			name:       "trailing comma in XFF falls back to peer IP",
			remoteAddr: "127.0.0.1:54321",
			xffHeaders: []string{"1.2.3.4,"},
			want:       "127.0.0.1",
		},
		{
			name:       "leading comma with trusted rightmost falls back to peer IP",
			remoteAddr: "127.0.0.1:54321",
			xffHeaders: []string{",127.0.0.1"},
			want:       "127.0.0.1",
		},
		{
			name:       "empty middle entry stops traversal",
			remoteAddr: "127.0.0.1:54321",
			xffHeaders: []string{"1.2.3.4, , 127.0.0.1"},
			want:       "127.0.0.1",
		},
		{
			name:       "empty XFF header value falls back to peer IP",
			remoteAddr: "127.0.0.1:54321",
			xffHeaders: []string{""},
			want:       "127.0.0.1",
		},
		{
			name:       "earlier empty XFF header stopped by later trusted hop",
			remoteAddr: "127.0.0.1:54321",
			xffHeaders: []string{"", "127.0.0.1"},
			want:       "127.0.0.1",
		},
		{
			name:       "untrusted IP before trailing trusted hop across headers",
			remoteAddr: "127.0.0.1:54321",
			xffHeaders: []string{"198.51.100.1", "127.0.0.1, ::1"},
			want:       "198.51.100.1",
		},
		{
			name:       "bare IPv4 remote addr",
			remoteAddr: "198.51.100.10",
			want:       "198.51.100.10",
		},
		{
			name:       "bare IPv6 trusted remote addr",
			remoteAddr: "::1",
			xffHeaders: []string{"203.0.113.9, ::1"},
			want:       "203.0.113.9",
		},
		{
			name:       "remote addr with non-numeric port falls back via SplitHostPort",
			remoteAddr: "127.0.0.1:notaport",
			xffHeaders: []string{"203.0.113.9"},
			want:       "203.0.113.9",
		},
		{
			name:       "invalid remote addr preserves SplitHostPort host fallback",
			remoteAddr: "bad-host:8080",
			want:       "bad-host",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, "/ping", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.RemoteAddr = tc.remoteAddr
			for _, xff := range tc.xffHeaders {
				req.Header.Add(xForwardedForHeaderName, xff)
			}

			if got := extractClientIP(req, defaultTrustedProxies); got != tc.want {
				t.Errorf("extractClientIP() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestExtractClientIP_IPv4ExactnessAndIPv6Canonicalization(t *testing.T) {
	tests := []struct {
		name       string
		remoteAddr string
		xffHeaders []string
		want       string
	}{
		{
			name:       "direct IPv4 preserves exact canonical string",
			remoteAddr: "198.51.100.10:54321",
			want:       "198.51.100.10",
		},
		{
			name:       "direct IPv4 with surrounding whitespace trims cleanly",
			remoteAddr: "  198.51.100.10:54321  ",
			want:       "198.51.100.10",
		},
		{
			name:       "direct IPv4 rejects leading zeros via fallback",
			remoteAddr: "010.0.0.1:54321",
			want:       "010.0.0.1",
		},
		{
			name:       "direct uncanonical IPv6 compresses to RFC 5952 form",
			remoteAddr: "[2001:0db8:0000:0000:0000:0000:0000:0001]:43210",
			want:       "2001:db8::1",
		},
		{
			name:       "direct IPv6 strips zone identifier",
			remoteAddr: "[fe80:0000::0001%eth0]:43210",
			want:       "fe80::1",
		},
		{
			name:       "direct IPv4-mapped IPv6 canonicalizes",
			remoteAddr: "[0:0:0:0:0:ffff:192.0.2.1]:43210",
			want:       "::ffff:192.0.2.1",
		},
		{
			name:       "XFF IPv4 preserves exact canonical string",
			remoteAddr: "127.0.0.1:54321",
			xffHeaders: []string{" 203.0.113.5 , 127.0.0.1 "},
			want:       "203.0.113.5",
		},
		{
			name:       "XFF non-canonical IPv4 with leading zeros is rejected",
			remoteAddr: "127.0.0.1:54321",
			xffHeaders: []string{"010.0.0.1, 127.0.0.1"},
			want:       "127.0.0.1",
		},
		{
			name:       "XFF uncanonical IPv6 compresses to RFC 5952 form",
			remoteAddr: "127.0.0.1:54321",
			xffHeaders: []string{"2001:0db8:0000:0000::0042, 127.0.0.1"},
			want:       "2001:db8::42",
		},
		{
			name:       "XFF IPv6 strips zone identifier and canonicalizes",
			remoteAddr: "[::1]:54321",
			xffHeaders: []string{"fe80:0000::0002%en0, ::1"},
			want:       "fe80::2",
		},
		{
			name:       "XFF IPv4-mapped IPv6 canonicalizes",
			remoteAddr: "127.0.0.1:54321",
			xffHeaders: []string{"0:0:0:0:0:ffff:192.0.2.9, 127.0.0.1"},
			want:       "::ffff:192.0.2.9",
		},
		{
			name:       "XFF all trusted IPv6 loopback falls back to canonicalized IPv6 peer",
			remoteAddr: "[0:0:0:0:0:0:0:1%lo0]:54321",
			xffHeaders: []string{"127.0.0.1, ::1"},
			want:       "::1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, "/ping", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.RemoteAddr = tc.remoteAddr
			for _, xff := range tc.xffHeaders {
				req.Header.Add(xForwardedForHeaderName, xff)
			}

			if got := extractClientIP(req, defaultTrustedProxies); got != tc.want {
				t.Errorf("extractClientIP() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestInitializeAndClose_DualWriterAndReaderHandles(t *testing.T) {
	origDB, origReadDB, origReadDBSource := db, readDB, readDBSource
	db, readDB, readDBSource = nil, nil, nil
	defer func() {
		_ = Close()
		db = origDB
		readDB = origReadDB
		readDBSource = origReadDBSource
	}()

	// Failing Initialize calls must leave no partial open handles behind.
	for _, badConn := range []string{"", "   ", ":memory:"} {
		if err := Initialize(badConn); err == nil {
			t.Fatalf("Initialize(%q) expected error, got nil", badConn)
		}
		if db != nil || readDB != nil || readDBSource != nil || readerDB() != nil {
			t.Fatalf("Initialize(%q) left non-nil db handles: db=%v readDB=%v readDBSource=%v", badConn, db, readDB, readDBSource)
		}
	}

	dbPath := filepath.Join(t.TempDir(), "dual-pool.sqlite3")
	if err := Initialize(dbPath); err != nil {
		t.Fatalf("Initialize(%q) error: %v", dbPath, err)
	}

	if db == nil || readDB == nil || readDB == db || readDBSource != db || readerDB() != readDB {
		t.Fatalf("unexpected handle wiring after Initialize: db=%p readDB=%p readDBSource=%p readerDB=%p", db, readDB, readDBSource, readerDB())
	}
	if maxWriter := db.Stats().MaxOpenConnections; maxWriter != 1 {
		t.Errorf("expected writer MaxOpenConnections=1, got %d", maxWriter)
	}
	if maxReader := readDB.Stats().MaxOpenConnections; maxReader < 2 || maxReader > 8 {
		t.Errorf("expected reader MaxOpenConnections in [2, 8], got %d", maxReader)
	}

	var queryOnly int
	if err := readDB.QueryRow("PRAGMA query_only;").Scan(&queryOnly); err != nil {
		t.Fatalf("querying readDB PRAGMA query_only: %v", err)
	}
	if queryOnly != 1 {
		t.Errorf("expected readDB query_only=1, got %d", queryOnly)
	}
	if _, err := readDB.Exec(`INSERT INTO visits (ip, host, path, user_agent, created_at) VALUES ('127.0.0.1', 'example.org', '/ro', 'ua', '2026-12-17 00:00:00')`); err == nil {
		t.Fatal("expected INSERT on readDB to fail")
	}

	handler := NewHandlerWithAdminToken([]string{"example.org"}, "", "test-secret")

	// Write a visit via /ping (writer handle).
	pingReq, err := http.NewRequest(http.MethodGet, "/ping", nil)
	if err != nil {
		t.Fatal(err)
	}
	pingReq.Header.Set("Referer", "https://example.org/dual-pool")
	pingReq.Header.Set("User-Agent", "go test client")
	pingRec := httptest.NewRecorder()
	handler.ServeHTTP(pingRec, pingReq)
	assertStatusCode(t, pingRec, http.StatusCreated)

	// Read endpoints succeed via readDB.
	countsReq, err := http.NewRequest(http.MethodGet, "/counts?host=example.org&path=/dual-pool", nil)
	if err != nil {
		t.Fatal(err)
	}
	countsRec := httptest.NewRecorder()
	handler.ServeHTTP(countsRec, countsReq)
	assertStatusCode(t, countsRec, http.StatusOK)
	if got := countsRec.Body.String(); got != `{"views":1,"visitors":1}` {
		t.Errorf("counts body = %q, want %q", got, `{"views":1,"visitors":1}`)
	}

	allReq, err := http.NewRequest(http.MethodGet, "/all?type=path", nil)
	if err != nil {
		t.Fatal(err)
	}
	allReq.Header.Set("Authorization", "Bearer test-secret")
	allRec := httptest.NewRecorder()
	handler.ServeHTTP(allRec, allReq)
	assertStatusCode(t, allRec, http.StatusOK)
	if got := allRec.Body.String(); got != `{"entries":["/dual-pool"]}` {
		t.Errorf("all body = %q, want %q", got, `{"entries":["/dual-pool"]}`)
	}

	healthReq, err := http.NewRequest(http.MethodGet, "/_health", nil)
	if err != nil {
		t.Fatal(err)
	}
	healthRec := httptest.NewRecorder()
	handler.ServeHTTP(healthRec, healthReq)
	assertStatusCode(t, healthRec, http.StatusOK)

	// Prove /counts, /all, and /_health route through readDB (while /ping uses writer db).
	if err := readDB.Close(); err != nil {
		t.Fatalf("closing readDB directly: %v", err)
	}
	for _, tc := range []struct {
		name string
		req  *http.Request
	}{
		{name: "counts", req: httptest.NewRequest(http.MethodGet, "/counts?host=example.org&path=/dual-pool", nil)},
		{name: "all", req: func() *http.Request {
			r := httptest.NewRequest(http.MethodGet, "/all?type=path", nil)
			r.Header.Set("Authorization", "Bearer test-secret")
			return r
		}()},
		{name: "health", req: httptest.NewRequest(http.MethodGet, "/_health", nil)},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, tc.req)
		assertStatusCode(t, rec, http.StatusInternalServerError)
	}

	pingWhileReaderClosed := httptest.NewRecorder()
	handler.ServeHTTP(pingWhileReaderClosed, pingReq)
	assertStatusCode(t, pingWhileReaderClosed, http.StatusCreated)

	// Re-initializing replaces prior handles cleanly; Close() closes both writer and reader.
	if err := Initialize(dbPath); err != nil {
		t.Fatalf("re-Initialize(%q) error: %v", dbPath, err)
	}
	writerHandle := db
	readerHandle := readDB

	if err := Close(); err != nil {
		t.Fatalf("Close() error: %v", err)
	}
	if db != nil || readDB != nil || readDBSource != nil || readerDB() != nil {
		t.Fatalf("expected nil handles after Close(); got db=%v readDB=%v readDBSource=%v", db, readDB, readDBSource)
	}
	if err := writerHandle.Ping(); err == nil {
		t.Error("expected writerHandle.Ping() to fail after Close()")
	}
	if err := readerHandle.Ping(); err == nil {
		t.Error("expected readerHandle.Ping() to fail after Close()")
	}
	if err := Close(); err != nil {
		t.Fatalf("expected idempotent Close() error=nil, got: %v", err)
	}
}

func TestReaderDBFallback_DirectTestDBWithoutInitialize(t *testing.T) {
	origDB, origReadDB, origReadDBSource := db, readDB, readDBSource
	defer func() {
		db = origDB
		readDB = origReadDB
		readDBSource = origReadDBSource
	}()

	testDB, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("InitializeForTest() error: %v", err)
	}
	defer testDB.Close()

	// Also populate a stale closed readDB from a different source to verify readDBSource guard.
	staleDB, err := database.InitializeForTest()
	if err != nil {
		t.Fatalf("InitializeForTest() for staleDB error: %v", err)
	}
	_ = staleDB.Close()

	db = testDB
	readDB = staleDB
	readDBSource = staleDB

	if got := readerDB(); got != testDB {
		t.Fatalf("expected readerDB() fallback to testDB (%p), got %p", testDB, got)
	}

	handler := NewHandlerWithAdminToken([]string{"example.org"}, "", "test-secret")

	pingReq := httptest.NewRequest(http.MethodGet, "/ping", nil)
	pingReq.Header.Set("Referer", "https://example.org/fallback")
	pingReq.Header.Set("User-Agent", "go test client")
	pingRec := httptest.NewRecorder()
	handler.ServeHTTP(pingRec, pingReq)
	assertStatusCode(t, pingRec, http.StatusCreated)

	countsRec := httptest.NewRecorder()
	handler.ServeHTTP(countsRec, httptest.NewRequest(http.MethodGet, "/counts?host=example.org&path=/fallback", nil))
	assertStatusCode(t, countsRec, http.StatusOK)
	if got := countsRec.Body.String(); got != `{"views":1,"visitors":1}` {
		t.Errorf("counts body = %q, want %q", got, `{"views":1,"visitors":1}`)
	}

	allReq := httptest.NewRequest(http.MethodGet, "/all?type=path", nil)
	allReq.Header.Set("Authorization", "Bearer test-secret")
	allRec := httptest.NewRecorder()
	handler.ServeHTTP(allRec, allReq)
	assertStatusCode(t, allRec, http.StatusOK)
	if got := allRec.Body.String(); got != `{"entries":["/fallback"]}` {
		t.Errorf("all body = %q, want %q", got, `{"entries":["/fallback"]}`)
	}

	healthRec := httptest.NewRecorder()
	handler.ServeHTTP(healthRec, httptest.NewRequest(http.MethodGet, "/_health", nil))
	assertStatusCode(t, healthRec, http.StatusOK)
	if got := healthRec.Body.String(); got != "healthy" {
		t.Errorf("health body = %q, want %q", got, "healthy")
	}
}

func TestInitialize_ConcurrentHTTPWritesAndReads(t *testing.T) {
	origDB, origReadDB, origReadDBSource := db, readDB, readDBSource
	db, readDB, readDBSource = nil, nil, nil
	defer func() {
		_ = Close()
		db = origDB
		readDB = origReadDB
		readDBSource = origReadDBSource
	}()

	dbPath := filepath.Join(t.TempDir(), "concurrent-http.sqlite3")
	if err := Initialize(dbPath); err != nil {
		t.Fatalf("Initialize(%q) error: %v", dbPath, err)
	}

	handler := NewHandlerWithAdminToken([]string{"example.org"}, "", "test-secret")

	// Seed an initial visit so /counts always finds valid JSON data.
	seedReq := httptest.NewRequest(http.MethodGet, "/ping", nil)
	seedReq.Header.Set("Referer", "https://example.org/concurrent")
	seedReq.Header.Set("User-Agent", "seed-client")
	seedRec := httptest.NewRecorder()
	handler.ServeHTTP(seedRec, seedReq)
	assertStatusCode(t, seedRec, http.StatusCreated)

	const (
		writers         = 8
		writesPerWriter = 15
		readers         = 16
		readsPerReader  = 25
	)

	start := make(chan struct{})
	errCh := make(chan error, writers*writesPerWriter+readers*readsPerReader)
	var wg sync.WaitGroup

	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			<-start
			for i := 0; i < writesPerWriter; i++ {
				req := httptest.NewRequest(http.MethodGet, "/ping", nil)
				req.Header.Set("Referer", "https://example.org/concurrent")
				req.Header.Set("User-Agent", "concurrent-writer")
				req.RemoteAddr = fmt.Sprintf("198.51.100.%d:1234", workerID+1)
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				if rec.Code != http.StatusCreated {
					errCh <- fmt.Errorf("writer %d iter %d: status=%d body=%s", workerID, i, rec.Code, rec.Body.String())
					return
				}
			}
		}(w)
	}

	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func(readerID int) {
			defer wg.Done()
			<-start
			for i := 0; i < readsPerReader; i++ {
				req := httptest.NewRequest(http.MethodGet, "/counts?host=example.org&path=/concurrent", nil)
				req.Header.Set("Referer", "https://example.org/concurrent")
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					errCh <- fmt.Errorf("reader %d iter %d: status=%d body=%s", readerID, i, rec.Code, rec.Body.String())
					return
				}
			}
		}(r)
	}

	close(start)
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Errorf("concurrent HTTP error: %v", err)
	}

	countsRec := httptest.NewRecorder()
	handler.ServeHTTP(countsRec, httptest.NewRequest(http.MethodGet, "/counts?host=example.org&path=/concurrent", nil))
	assertStatusCode(t, countsRec, http.StatusOK)
	var body struct {
		Views    int `json:"views"`
		Visitors int `json:"visitors"`
	}
	if err := json.Unmarshal(countsRec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decoding final counts: %v", err)
	}
	wantViews := 1 + writers*writesPerWriter
	if body.Views != wantViews {
		t.Errorf("final views = %d, want %d", body.Views, wantViews)
	}
	if body.Visitors != writers+1 {
		t.Errorf("final visitors = %d, want %d", body.Visitors, writers+1)
	}
}
