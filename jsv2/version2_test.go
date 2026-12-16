package jsv2

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

type headerOrderRecorder struct {
	*httptest.ResponseRecorder
	wroteHeader bool
	wroteBody   bool
	headerFirst bool
}

func newHeaderOrderRecorder() *headerOrderRecorder {
	return &headerOrderRecorder{ResponseRecorder: httptest.NewRecorder()}
}

func (r *headerOrderRecorder) WriteHeader(code int) {
	if !r.wroteBody {
		r.headerFirst = true
	}
	r.wroteHeader = true
	r.ResponseRecorder.WriteHeader(code)
}

func (r *headerOrderRecorder) Write(b []byte) (int, error) {
	r.wroteBody = true
	return r.ResponseRecorder.Write(b)
}

func (r *headerOrderRecorder) WriteString(s string) (int, error) {
	r.wroteBody = true
	return r.ResponseRecorder.WriteString(s)
}

func assertValidJSResponseHeaders(t *testing.T, recorder *httptest.ResponseRecorder, wantCode int) {
	t.Helper()

	if recorder.Code != wantCode {
		t.Fatalf("status code = %d, want %d", recorder.Code, wantCode)
	}

	if got := recorder.Header().Get("Content-Type"); got != "application/javascript" {
		t.Errorf("Content-Type = %q, want %q", got, "application/javascript")
	}

	body := recorder.Body.String()
	wantLen := strconv.Itoa(len(body))
	if got := recorder.Header().Get("Content-Length"); got != wantLen {
		t.Errorf("Content-Length = %q, want %q (len(body)=%d)", got, wantLen, len(body))
	}
}

func extractVisitURLArg(t *testing.T, body string) string {
	t.Helper()

	const marker = "const visitURL = new URL("
	start := strings.Index(body, marker)
	if start == -1 {
		t.Fatalf("body does not contain %q:\n%s", marker, body)
	}
	rest := body[start+len(marker):]
	end := strings.Index(rest, ")\n")
	if end == -1 {
		t.Fatalf("could not find end of new URL(...) call in:\n%s", rest)
	}
	return rest[:end]
}

func TestWrite_ConfiguredBaseURL(t *testing.T) {
	tests := []struct {
		name        string
		pingBaseURL string
		wantURL     string
	}{
		{
			name:        "without trailing slash",
			pingBaseURL: "https://analytics.example.net",
			wantURL:     "https://analytics.example.net/submit.js",
		},
		{
			name:        "with single trailing slash",
			pingBaseURL: "https://analytics.example.net/",
			wantURL:     "https://analytics.example.net/submit.js",
		},
		{
			name:        "with path prefix and multiple trailing slashes",
			pingBaseURL: "https://analytics.example.net/ping///",
			wantURL:     "https://analytics.example.net/ping/submit.js",
		},
		{
			name:        "with surrounding whitespace",
			pingBaseURL: "  https://analytics.example.net/  ",
			wantURL:     "https://analytics.example.net/submit.js",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			Write(recorder, http.StatusOK, tc.pingBaseURL)

			assertValidJSResponseHeaders(t, recorder, http.StatusOK)

			body := recorder.Body.String()
			if strings.Contains(body, "ping.parkermoo.re") {
				t.Errorf("body unexpectedly contains hardcoded ping.parkermoo.re:\n%s", body)
			}

			wantExpr := `new URL("` + tc.wantURL + `")`
			if !strings.Contains(body, wantExpr) {
				t.Errorf("body does not contain %s:\n%s", wantExpr, body)
			}

			if !strings.Contains(body, "if (document.readyState === 'complete') {\n\t\tlogVisit(document)\n\t} else {") {
				t.Errorf("body does not run logVisit immediately when document.readyState === 'complete':\n%s", body)
			}
			if !strings.Contains(body, "document.addEventListener('readystatechange'") {
				t.Errorf("body missing readystatechange listener in else branch:\n%s", body)
			}
		})
	}
}

func TestWrite_EmptyBaseURLFallback(t *testing.T) {
	for _, baseURL := range []string{"", "   \t\n ", "/"} {
		recorder := httptest.NewRecorder()
		Write(recorder, http.StatusOK, baseURL)

		assertValidJSResponseHeaders(t, recorder, http.StatusOK)

		body := recorder.Body.String()
		if strings.Contains(body, "ping.parkermoo.re") {
			t.Errorf("baseURL %q: body unexpectedly contains hardcoded ping.parkermoo.re:\n%s", baseURL, body)
		}

		wantExpr := "new URL('/submit.js', window.location.origin)"
		if !strings.Contains(body, wantExpr) {
			t.Errorf("baseURL %q: body does not contain %q:\n%s", baseURL, wantExpr, body)
		}
	}
}

func TestWrite_SpecialCharsEscapedSafely(t *testing.T) {
	tests := []struct {
		name           string
		pingBaseURL    string
		wantURL        string
		mustContain    []string
		mustNotContain []string
	}{
		{
			name:        "single and double quotes",
			pingBaseURL: `https://analytics.example.net/a'b"c`,
			wantURL:     `https://analytics.example.net/a'b"c/submit.js`,
			mustContain: []string{`\u0027`, `\"`},
		},
		{
			name:        "single quote injection payload",
			pingBaseURL: `https://analytics.example.net/');alert(1);//x`,
			wantURL:     `https://analytics.example.net/');alert(1);//x/submit.js`,
		},
		{
			name:        "double quote injection payload",
			pingBaseURL: `https://analytics.example.net/");alert(1);//x`,
			wantURL:     `https://analytics.example.net/");alert(1);//x/submit.js`,
			mustContain: []string{`\");alert(1);//x/submit.js`},
		},
		{
			name:           "html script tags",
			pingBaseURL:    `https://analytics.example.net/</script><script>alert(1)`,
			wantURL:        `https://analytics.example.net/</script><script>alert(1)/submit.js`,
			mustContain:    []string{`\u003c/script\u003e`},
			mustNotContain: []string{`</script>`},
		},
		{
			name:           "percent sequences not treated as format verbs",
			pingBaseURL:    `https://analytics.example.net/%20path%s`,
			wantURL:        `https://analytics.example.net/%20path%s/submit.js`,
			mustContain:    []string{`%20path%s/submit.js`},
			mustNotContain: []string{`%!`},
		},
		{
			name:        "multibyte utf8 content-length uses byte length",
			pingBaseURL: `https://analytics.example.net/café`,
			wantURL:     `https://analytics.example.net/café/submit.js`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			Write(recorder, http.StatusOK, tc.pingBaseURL)

			assertValidJSResponseHeaders(t, recorder, http.StatusOK)

			body := recorder.Body.String()
			if strings.Contains(body, "ping.parkermoo.re") {
				t.Errorf("body unexpectedly contains hardcoded ping.parkermoo.re:\n%s", body)
			}

			arg := extractVisitURLArg(t, body)
			if !strings.HasPrefix(arg, `"`) || !strings.HasSuffix(arg, `"`) {
				t.Fatalf("new URL argument %q is not a double-quoted JSON string", arg)
			}
			if strings.Contains(arg, `'`) {
				t.Errorf("new URL argument %q contains unescaped single quote", arg)
			}

			var decoded string
			if err := json.Unmarshal([]byte(arg), &decoded); err != nil {
				t.Fatalf("new URL argument %q is not valid JSON string: %v", arg, err)
			}
			if decoded != tc.wantURL {
				t.Errorf("decoded URL = %q, want %q", decoded, tc.wantURL)
			}

			for _, sub := range tc.mustContain {
				if !strings.Contains(body, sub) {
					t.Errorf("body missing %q:\n%s", sub, body)
				}
			}
			for _, sub := range tc.mustNotContain {
				if strings.Contains(body, sub) {
					t.Errorf("body unexpectedly contains %q:\n%s", sub, body)
				}
			}
		})
	}
}

func TestWrite_CustomStatusCode(t *testing.T) {
	recorder := httptest.NewRecorder()
	Write(recorder, http.StatusCreated, "https://analytics.example.net")
	assertValidJSResponseHeaders(t, recorder, http.StatusCreated)
}

func TestScriptMatchesWrite(t *testing.T) {
	tests := []struct {
		name        string
		pingBaseURL string
		code        int
	}{
		{
			name:        "empty base url",
			pingBaseURL: "",
			code:        http.StatusOK,
		},
		{
			name:        "whitespace base url",
			pingBaseURL: "   \t\n ",
			code:        http.StatusOK,
		},
		{
			name:        "slash only base url",
			pingBaseURL: "/",
			code:        http.StatusOK,
		},
		{
			name:        "standard base url",
			pingBaseURL: "https://ping.example.org",
			code:        http.StatusOK,
		},
		{
			name:        "path prefix and trailing slashes with custom status",
			pingBaseURL: "https://analytics.example.net/ping///",
			code:        http.StatusCreated,
		},
		{
			name:        "single and double quotes",
			pingBaseURL: `https://analytics.example.net/a'b"c`,
			code:        http.StatusOK,
		},
		{
			name:        "adversarial xss script tag quotes and line separators",
			pingBaseURL: "https://evil.example.com/</script>'\"\u2028\u2029",
			code:        http.StatusOK,
		},
		{
			name:        "percent sequences and multibyte utf8",
			pingBaseURL: "https://analytics.example.net/café/%20path%s",
			code:        http.StatusOK,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			recLegacy := newHeaderOrderRecorder()
			Write(recLegacy, tc.code, tc.pingBaseURL)
			if !recLegacy.wroteHeader || !recLegacy.headerFirst {
				t.Fatalf("Write did not write headers before body (wroteHeader=%v, headerFirst=%v)", recLegacy.wroteHeader, recLegacy.headerFirst)
			}
			assertValidJSResponseHeaders(t, recLegacy.ResponseRecorder, tc.code)

			script := NewScript(tc.pingBaseURL)
			for attempt := 0; attempt < 2; attempt++ {
				recScript := newHeaderOrderRecorder()
				script.Write(recScript, tc.code)
				if !recScript.wroteHeader || !recScript.headerFirst {
					t.Fatalf("attempt %d: Script.Write did not write headers before body (wroteHeader=%v, headerFirst=%v)", attempt, recScript.wroteHeader, recScript.headerFirst)
				}
				assertValidJSResponseHeaders(t, recScript.ResponseRecorder, tc.code)

				if !bytes.Equal(recScript.Body.Bytes(), recLegacy.Body.Bytes()) {
					t.Errorf("attempt %d: Script.Write body differs from Write:\ngot:\n%s\nwant:\n%s", attempt, recScript.Body.String(), recLegacy.Body.String())
				}
				if !reflect.DeepEqual(recScript.Result().Header, recLegacy.Result().Header) {
					t.Errorf("attempt %d: Script.Write headers = %v, want %v", attempt, recScript.Result().Header, recLegacy.Result().Header)
				}
				for _, forbidden := range []string{"</script>", "\u2028", "\u2029"} {
					if strings.Contains(recScript.Body.String(), forbidden) {
						t.Errorf("attempt %d: body unexpectedly contains %q", attempt, forbidden)
					}
				}
			}
		})
	}
}
