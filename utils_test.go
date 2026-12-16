package ping

import (
	"fmt"
	"strings"
	"testing"
)

func TestSanitizeUserInput(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "empty string",
			input: "",
			want:  "",
		},
		{
			name:  "strips LF",
			input: "line1\nline2",
			want:  "line1line2",
		},
		{
			name:  "strips CR",
			input: "line1\rline2",
			want:  "line1line2",
		},
		{
			name:  "strips CRLF log injection",
			input: "/index.html\r\n2026/12/16 00:00:00 forged log entry",
			want:  "/index.html2026/12/16 00:00:00 forged log entry",
		},
		{
			name:  "strips tab",
			input: "col1\tcol2",
			want:  "col1col2",
		},
		{
			name:  "strips NUL byte",
			input: "before\x00after",
			want:  "beforeafter",
		},
		{
			name:  "strips ANSI ESC sequence",
			input: "\x1b[31mred\x1b[0m",
			want:  "[31mred[0m",
		},
		{
			name:  "strips DEL",
			input: "abc\x7fdef",
			want:  "abcdef",
		},
		{
			name:  "strips Unicode C1 CSI",
			input: "abc\u009b[31mdef",
			want:  "abc[31mdef",
		},
		{
			name:  "strips Unicode C1 NEL",
			input: "abc\u0085def",
			want:  "abcdef",
		},
		{
			name:  "strips Unicode line and paragraph separators",
			input: "line1\u2028line2\u2029line3",
			want:  "line1line2line3",
		},
		{
			name:  "preserves normal URL path",
			input: "/2026/12/hello-world?utm_source=feed&q=go%20lang#section-1",
			want:  "/2026/12/hello-world?utm_source=feed&q=go%20lang#section-1",
		},
		{
			name:  "preserves normal User-Agent",
			input: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
			want:  "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36",
		},
		{
			name:  "preserves printable UTF-8 characters",
			input: "/café/日本語",
			want:  "/café/日本語",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := sanitizeUserInput(tc.input); got != tc.want {
				t.Errorf("sanitizeUserInput(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestSanitizeUserInput_AllC0AndC1Controls(t *testing.T) {
	var controls []rune
	for r := rune(0x00); r <= 0x1F; r++ {
		controls = append(controls, r)
	}
	controls = append(controls, 0x7F)
	for r := rune(0x80); r <= 0x9F; r++ {
		controls = append(controls, r)
	}

	for _, r := range controls {
		t.Run(fmt.Sprintf("U+%04X", r), func(t *testing.T) {
			got := sanitizeUserInput("a" + string(r) + "b")
			if got != "ab" {
				t.Errorf("sanitizeUserInput for U+%04X = %q, want %q", r, got, "ab")
			}
		})
	}
}

func TestSanitizeUserInput_RawCSIByte(t *testing.T) {
	got := sanitizeUserInput("abc\x9b[31mdef")
	if strings.Contains(got, "\x9b") {
		t.Fatalf("expected raw 0x9b byte to be eliminated, got %q", got)
	}
	if got != "abc\ufffd[31mdef" {
		t.Errorf("sanitizeUserInput raw 0x9b = %q, want %q", got, "abc\ufffd[31mdef")
	}
}
