package jsv1

import (
	"bytes"
	"encoding/json"
	"io"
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

func assertJSResponse(t *testing.T, rec *headerOrderRecorder, expectedCode int) string {
	t.Helper()

	if !rec.wroteHeader || !rec.headerFirst {
		t.Fatalf("expected WriteHeader to be called before body write (wroteHeader=%v, headerFirst=%v)", rec.wroteHeader, rec.headerFirst)
	}

	resp := rec.Result()
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("failed reading response body: %v", err)
	}
	body := string(bodyBytes)

	if resp.StatusCode != expectedCode {
		t.Errorf("expected status code %d, got %d", expectedCode, resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/javascript; charset=utf-8" {
		t.Errorf("expected Content-Type %q, got %q", "application/javascript; charset=utf-8", ct)
	}
	if cl := resp.Header.Get("Content-Length"); cl != strconv.Itoa(len(body)) {
		t.Errorf("expected Content-Length %q, got %q", strconv.Itoa(len(body)), cl)
	}
	if !reflect.DeepEqual(resp.Header, rec.Header()) {
		t.Errorf("headers modified after WriteHeader/Write: snapshot=%v live=%v", resp.Header, rec.Header())
	}

	return body
}

func TestWrite(t *testing.T) {
	rec := newHeaderOrderRecorder()
	Write(rec, http.StatusCreated)

	body := assertJSResponse(t, rec, http.StatusCreated)
	expected := "(function(){})();"
	if body != expected {
		t.Errorf("expected body %q, got %q", expected, body)
	}
}

func TestError(t *testing.T) {
	tests := []struct {
		name         string
		code         int
		errMsg       string
		expectedBody string
	}{
		{
			name:         "plain error",
			code:         http.StatusBadRequest,
			errMsg:       "empty referrer",
			expectedBody: `(function(){console.error("empty referrer")})();`,
		},
		{
			name:         "injection and format string payload",
			code:         http.StatusBadRequest,
			errMsg:       `"; alert(1);//%5C%s%%</script>`,
			expectedBody: `(function(){console.error("\"; alert(1);//%5C%s%%\u003c/script\u003e")})();`,
		},
		{
			name:         "control chars and html delimiters",
			code:         http.StatusInternalServerError,
			errMsg:       "bad\\host\n\r\t<&>\"'",
			expectedBody: `(function(){console.error("bad\\host\n\r\t\u003c\u0026\u003e\"'")})();`,
		},
		{
			name:         "unicode line and paragraph separators",
			code:         http.StatusBadRequest,
			errMsg:       "line\u2028sep\u2029",
			expectedBody: `(function(){console.error("line\u2028sep\u2029")})();`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := newHeaderOrderRecorder()
			Error(rec, tc.code, tc.errMsg)

			body := assertJSResponse(t, rec, tc.code)
			if body != tc.expectedBody {
				t.Errorf("expected body %q, got %q", tc.expectedBody, body)
			}

			for _, forbidden := range []string{"%!C(MISSING)", "%!s", "MISSING", "</script>"} {
				if strings.Contains(body, forbidden) {
					t.Errorf("body unexpectedly contains %q: %s", forbidden, body)
				}
			}

			const prefix = "(function(){console.error("
			const suffix = ")})();"
			if !strings.HasPrefix(body, prefix) || !strings.HasSuffix(body, suffix) {
				t.Fatalf("unexpected wrapper format: %s", body)
			}
			jsonArg := strings.TrimSuffix(strings.TrimPrefix(body, prefix), suffix)
			var decoded string
			if err := json.Unmarshal([]byte(jsonArg), &decoded); err != nil {
				t.Fatalf("console.error argument is not valid JSON string (%s): %v", jsonArg, err)
			}
			if decoded != tc.errMsg {
				t.Errorf("decoded JSON error %q does not match original %q", decoded, tc.errMsg)
			}
		})
	}
}

func TestWriteStats(t *testing.T) {
	tests := []struct {
		name             string
		pingBaseURL      string
		expectedCountURL string
	}{
		{
			name:             "standard base url",
			pingBaseURL:      "https://ping.example.com",
			expectedCountURL: "https://ping.example.com/counts",
		},
		{
			name:             "trailing slash trimmed",
			pingBaseURL:      "https://ping.example.com/",
			expectedCountURL: "https://ping.example.com/counts",
		},
		{
			name:             "base url with single quote and percent encoding",
			pingBaseURL:      "https://ping.example.com/it's%20here",
			expectedCountURL: "https://ping.example.com/it's%20here/counts",
		},
		{
			name:             "base url injection attempt",
			pingBaseURL:      `https://evil.example.com/'; alert(1);//%20"</script>\`,
			expectedCountURL: `https://evil.example.com/'; alert(1);//%20"</script>\/counts`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := newHeaderOrderRecorder()
			WriteStats(rec, tc.pingBaseURL)

			body := assertJSResponse(t, rec, http.StatusOK)

			for _, forbidden := range []string{"//counts", "%!", "MISSING", "</script>"} {
				if strings.Contains(body, forbidden) {
					t.Errorf("body unexpectedly contains %q", forbidden)
				}
			}

			for _, required := range []string{
				"try {",
				"} catch (e) {",
				"console.error(e);",
				"if (typeof callback === 'function')",
				"if (document.readyState === 'complete')",
				"document.addEventListener('readystatechange'",
			} {
				if !strings.Contains(body, required) {
					t.Errorf("expected body to contain %q", required)
				}
			}

			const marker = "const countsURL = new URL("
			idx := strings.Index(body, marker)
			if idx == -1 {
				t.Fatalf("missing %q in stats output", marker)
			}
			rest := body[idx+len(marker):]
			lineEnd := strings.IndexByte(rest, '\n')
			if lineEnd == -1 {
				t.Fatalf("unterminated line after new URL( in stats output: %s", rest)
			}
			line := strings.TrimSpace(rest[:lineEnd])
			if !strings.HasSuffix(line, ")") {
				t.Fatalf("expected closing ) on new URL line, got %q", line)
			}
			urlJSONArg := strings.TrimSuffix(line, ")")
			if strings.Contains(urlJSONArg, "'") {
				t.Errorf("new URL argument contains unescaped single quote: %s", urlJSONArg)
			}
			var decodedURL string
			if err := json.Unmarshal([]byte(urlJSONArg), &decodedURL); err != nil {
				t.Fatalf("new URL argument is not valid JSON string (%s): %v", urlJSONArg, err)
			}
			if decodedURL != tc.expectedCountURL {
				t.Errorf("expected decoded counts URL %q, got %q", tc.expectedCountURL, decodedURL)
			}
		})
	}
}

func TestStatsScriptMatchesWriteStats(t *testing.T) {
	tests := []struct {
		name        string
		pingBaseURL string
	}{
		{
			name:        "empty base url",
			pingBaseURL: "",
		},
		{
			name:        "whitespace base url",
			pingBaseURL: "   ",
		},
		{
			name:        "standard base url",
			pingBaseURL: "https://ping.example.com",
		},
		{
			name:        "trailing slashes trimmed",
			pingBaseURL: "https://ping.example.com///",
		},
		{
			name:        "single quote and percent encoding",
			pingBaseURL: "https://ping.example.com/it's%20here",
		},
		{
			name:        "adversarial xss script tag quotes and line separators",
			pingBaseURL: "https://evil.example.com/</script>'\"\u2028\u2029",
		},
		{
			name:        "adversarial xss injection with backslash",
			pingBaseURL: `https://evil.example.com/'; alert(1);//%20"</script>\`,
		},
		{
			name:        "multibyte utf8 url",
			pingBaseURL: "https://analytics.example.net/café?a=1&b=2",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			recLegacy := newHeaderOrderRecorder()
			WriteStats(recLegacy, tc.pingBaseURL)
			bodyLegacy := assertJSResponse(t, recLegacy, http.StatusOK)

			script := NewStatsScript(tc.pingBaseURL)
			for attempt := 0; attempt < 2; attempt++ {
				recScript := newHeaderOrderRecorder()
				script.Write(recScript)
				bodyScript := assertJSResponse(t, recScript, http.StatusOK)

				if !bytes.Equal([]byte(bodyScript), []byte(bodyLegacy)) {
					t.Errorf("attempt %d: StatsScript.Write body differs from WriteStats:\ngot:\n%s\nwant:\n%s", attempt, bodyScript, bodyLegacy)
				}
				if !reflect.DeepEqual(recScript.Result().Header, recLegacy.Result().Header) {
					t.Errorf("attempt %d: StatsScript.Write headers = %v, want %v", attempt, recScript.Result().Header, recLegacy.Result().Header)
				}
				for _, forbidden := range []string{"</script>", "\u2028", "\u2029"} {
					if strings.Contains(bodyScript, forbidden) {
						t.Errorf("attempt %d: body unexpectedly contains %q", attempt, forbidden)
					}
				}
			}
		})
	}
}
