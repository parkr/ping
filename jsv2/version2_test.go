package jsv2

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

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
