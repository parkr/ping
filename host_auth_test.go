package ping

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/parkr/ping/v2/database"
)

func TestHostAuth_EmptyAllowlistRejectsAllReferers(t *testing.T) {
	allowlists := []struct {
		name  string
		hosts []string
	}{
		{name: "single empty string", hosts: []string{""}},
		{name: "nil slice", hosts: nil},
		{name: "empty slice", hosts: []string{}},
		{name: "whitespace entries", hosts: []string{" ", "\t"}},
	}

	cases := []struct {
		referer  string
		wantCode int
		wantBody string
	}{
		{
			referer:  "/foo",
			wantCode: http.StatusBadRequest,
			wantBody: `(function(){console.error("invalid referrer")})();`,
		},
		{
			referer:  "http:///foo",
			wantCode: http.StatusBadRequest,
			wantBody: `(function(){console.error("invalid referrer")})();`,
		},
		{
			referer:  "file:///etc/passwd",
			wantCode: http.StatusBadRequest,
			wantBody: `(function(){console.error("invalid referrer")})();`,
		},
		{
			referer:  "//example.org/foo",
			wantCode: http.StatusBadRequest,
			wantBody: `(function(){console.error("invalid referrer")})();`,
		},
		{
			referer:  "https://example.org/foo",
			wantCode: http.StatusUnauthorized,
			wantBody: `(function(){console.error("unauthorized host")})();`,
		},
	}

	for _, al := range allowlists {
		handler := NewHandler(al.hosts, "")
		for _, tc := range cases {
			t.Run(al.name+"_"+tc.referer, func(t *testing.T) {
				req, err := http.NewRequest(http.MethodGet, "/ping", nil)
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Referer", tc.referer)
				req.Header.Set("User-Agent", "go test client")

				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)

				assertStatusCode(t, rec, tc.wantCode)
				if rec.Body.String() != tc.wantBody {
					t.Errorf("got body %q, want %q", rec.Body.String(), tc.wantBody)
				}
			})
		}
	}
}

func TestHostAuth_RefererSchemeUserinfoAndParseErrors(t *testing.T) {
	handler := NewHandler([]string{"example.org"}, "")

	invalidReferers := []string{
		"javascript://example.org",
		"javascript://example.org/foo",
		"ftp://example.org",
		"file:///etc/passwd",
		"/foo",
		"http:///foo",
		"//example.org/foo",
		"https://user@example.org",
		"https://user:pass@example.org/page",
		"https://@example.org/page",
		"http://[::1",
		"https://%zz",
	}

	for _, ref := range invalidReferers {
		t.Run("reject_"+ref, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, "/ping", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Referer", ref)
			req.Header.Set("User-Agent", "go test client")

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assertStatusCode(t, rec, http.StatusBadRequest)
			wantBody := `(function(){console.error("invalid referrer")})();`
			if rec.Body.String() != wantBody {
				t.Errorf("Referer %q: got body %q, want %q", ref, rec.Body.String(), wantBody)
			}
		})
	}

	t.Run("accept_uppercase_host_v2", func(t *testing.T) {
		for _, ref := range []string{"https://EXAMPLE.ORG/page", "HTTP://Example.Org/page"} {
			req, err := http.NewRequest(http.MethodGet, "/ping?v=2", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Referer", ref)
			req.Header.Set("User-Agent", "go test client")

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assertStatusCode(t, rec, http.StatusOK)
		}
	})

	t.Run("accept_uppercase_host_v1", func(t *testing.T) {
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

		req, err := http.NewRequest(http.MethodGet, "/ping", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Referer", "https://EXAMPLE.ORG/page")
		req.Header.Set("User-Agent", "go test client")

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assertStatusCode(t, rec, http.StatusCreated)
		wantBody := `(function(){})();`
		if rec.Body.String() != wantBody {
			t.Errorf("got body %q, want %q", rec.Body.String(), wantBody)
		}
	})
}

func TestHostAuth_NormalizesAllowedHostsWhitespaceCaseAndPorts(t *testing.T) {
	handler := NewHandler([]string{" example.org ", "", " Sub.Example.COM:8443 "}, "")

	tests := []struct {
		referer  string
		wantCode int
	}{
		{referer: "https://example.org/page", wantCode: http.StatusOK},
		{referer: "https://sub.example.com:8443/page", wantCode: http.StatusOK},
		{referer: "https://SUB.EXAMPLE.COM:8443/page", wantCode: http.StatusOK},
		{referer: "https://sub.example.com/page", wantCode: http.StatusUnauthorized},
		{referer: "https://other.org/page", wantCode: http.StatusUnauthorized},
	}

	for _, tc := range tests {
		t.Run(tc.referer, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, "/ping?v=2", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Referer", tc.referer)
			req.Header.Set("User-Agent", "go test client")

			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			assertStatusCode(t, rec, tc.wantCode)
		})
	}
}

func TestSubmitV2_SchemePreservationAndRefererValidation(t *testing.T) {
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

	t.Run("preserves http referer scheme and accepts uppercase host", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, "/submit.js", strings.NewReader("host=EXAMPLE.ORG&path=/v2page"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("User-Agent", "go test client")
		req.Header.Set("Referer", "http://example.org/")

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assertStatusCode(t, rec, http.StatusCreated)
		if rec.Body.String() != `(function(){})();` {
			t.Errorf("got body %q, want %q", rec.Body.String(), `(function(){})();`)
		}
	})

	t.Run("rejects javascript outer referer", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, "/submit.js", strings.NewReader("host=example.org&path=/v2page"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("User-Agent", "go test client")
		req.Header.Set("Referer", "javascript://example.org")

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assertStatusCode(t, rec, http.StatusBadRequest)
		if rec.Body.String() != `(function(){console.error("invalid referrer")})();` {
			t.Errorf("got body %q", rec.Body.String())
		}
	})

	t.Run("rejects userinfo in form host", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodPost, "/submit.js", strings.NewReader("host=user@example.org&path=/v2page"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("User-Agent", "go test client")
		req.Header.Set("Referer", "https://example.org/")

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		assertStatusCode(t, rec, http.StatusBadRequest)
		if rec.Body.String() != `(function(){console.error("invalid host")})();` {
			t.Errorf("got body %q", rec.Body.String())
		}
	})
}

func TestParseHTTPReferer_Differential(t *testing.T) {
	resolveWithFastPath := func(raw string) (host, path string, ok bool) {
		if h, p, fastOK := parseHTTPReferer(raw); fastOK {
			return h, p, true
		}
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Host == "" {
			return "", "", false
		}
		return u.Host, u.Path, true
	}

	resolveReference := func(raw string) (host, path string, ok bool) {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Host == "" {
			return "", "", false
		}
		return u.Host, u.Path, true
	}

	cases := []string{
		"",
		"/",
		"/foo",
		"//example.org/foo",
		"http:///foo",
		"example.org/foo",
		"http://example.org",
		"https://example.org",
		"http://example.org/",
		"https://example.org/",
		"https://example.org/2026/12/post",
		"https://sub-1.example.org:8080/2026/12/post",
		"http://127.0.0.1:8080/a/b",
		"https://EXAMPLE.ORG/CasePath",
		"https://example.org/post?utm_source=feed&q=hello%20world",
		"https://example.org/post?q=%zz",
		"https://example.org/post?a=1?b=2",
		"https://example.org/post#section-1",
		"https://example.org/post?a=1#section-1",
		"https://example.org/post#%20",
		"https://example.org/post#%zz",
		"https://example.org/post#frag?a=%zz",
		"https://example.org?foo=bar/baz",
		"https://example.org#foo/bar",
		"https://example.org?",
		"https://example.org#",
		"https://example.org:/path",
		"https://example.org:",
		"https://:8080/path",
		"https://example.org:80:80/path",
		"https://example.org:notaport/path",
		"HTTP://example.org/path",
		"HTTPS://Example.Org/Path",
		"ftp://example.org/path",
		"javascript://example.org/path",
		"file:///etc/passwd",
		"data:text/plain,hello",
		"https://user@example.org/path",
		"https://user:pass@example.org/path",
		"https://@example.org/path",
		"https://example.org@evil.com/path",
		"http://[::1]:8080/path",
		"http://[2001:db8::1]/",
		"http://[::1",
		"https://example%2eorg/path",
		"https://%zz/path",
		"https://example.org/foo%20bar",
		"https://example.org/foo%2fbar",
		"https://example.org/foo%zz",
		`https://example.org\evil`,
		`https://example.org/a\b`,
		"https://example.org/a;b/c",
		"https://example.org/a:b@c",
		"https://example.org/a\nb",
		"https://example.org/a\x00b",
		"https://example.org/a\x7fb",
		"https://example.org/\t",
		"https://example.org/a b",
		"https:// example.org/",
		"https://example.org/a#\n",
		"https://example.org/café",
		"https://café.example.org/path",
		"https://example.org/\xff",
	}

	for _, raw := range cases {
		if fastHost, fastPath, fastOK := parseHTTPReferer(raw); fastOK {
			u, err := url.Parse(raw)
			if err != nil {
				t.Errorf("parseHTTPReferer(%q) accepted URL that url.Parse rejected: %v", raw, err)
				continue
			}
			if (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Host == "" {
				t.Errorf("parseHTTPReferer(%q) accepted invalid http/https URL: scheme=%q user=%v host=%q", raw, u.Scheme, u.User, u.Host)
			}
			if u.Host != fastHost || u.Path != fastPath {
				t.Errorf("parseHTTPReferer(%q) = (%q, %q), url.Parse = (%q, %q)", raw, fastHost, fastPath, u.Host, u.Path)
			}
		}

		gotHost, gotPath, gotOK := resolveWithFastPath(raw)
		wantHost, wantPath, wantOK := resolveReference(raw)
		if gotOK != wantOK || gotHost != wantHost || gotPath != wantPath {
			t.Errorf("resolve(%q) = (%q, %q, %v), want (%q, %q, %v)", raw, gotHost, gotPath, gotOK, wantHost, wantPath, wantOK)
		}
	}
}
