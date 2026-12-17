package ping

import (
	"fmt"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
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

func TestSanitizeUserInput_DifferentialAllRunesAndInvalidUTF8(t *testing.T) {
	referenceSanitize := func(input string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
				return -1
			}
			return r
		}, input)
	}

	var buf [16]byte
	buf[0] = 'a'
	for r := rune(0); r <= unicode.MaxRune; r++ {
		n := utf8.EncodeRune(buf[1:], r)
		buf[1+n] = 'b'
		wrapped := string(buf[:2+n])
		if got, want := sanitizeUserInput(wrapped), referenceSanitize(wrapped); got != want {
			t.Fatalf("rune U+%04X wrapped mismatch: got %q, want %q", r, got, want)
		}
		single := string(buf[1 : 1+n])
		if got, want := sanitizeUserInput(single), referenceSanitize(single); got != want {
			t.Fatalf("rune U+%04X single mismatch: got %q, want %q", r, got, want)
		}
	}

	var raw [3]byte
	raw[0], raw[2] = 'x', 'y'
	for b := 0; b <= 0xff; b++ {
		raw[1] = byte(b)
		wrapped := string(raw[:])
		if got, want := sanitizeUserInput(wrapped), referenceSanitize(wrapped); got != want {
			t.Fatalf("raw byte 0x%02x wrapped mismatch: got %q, want %q", b, got, want)
		}
		single := string(raw[1:2])
		if got, want := sanitizeUserInput(single), referenceSanitize(single); got != want {
			t.Fatalf("raw byte 0x%02x single mismatch: got %q, want %q", b, got, want)
		}
	}

	trickyInputs := []string{
		"",
		"plain-ascii-123",
		"\xc2",
		"\xc2\x20",
		"\xe0\xa0",
		"\xe0\x80\xaf",
		"\xed\xa0\x80",
		"\xf0\x90\x80",
		"\xf4\x90\x80\x80",
		"clean-prefix\xc3\x28\r\nmore\u2028and\u2029tail\x7f",
		"/café/\u2028日本語\x1b[0m\u2029\r\n",
	}
	for _, input := range trickyInputs {
		if got, want := sanitizeUserInput(input), referenceSanitize(input); got != want {
			t.Errorf("input %q: got %q, want %q", input, got, want)
		}
	}
}

func TestSanitizeUserInput_ZeroAllocsForCleanInputs(t *testing.T) {
	inputs := []string{
		"",
		"/2026/12/hello-world?utm_source=feed&q=go%20lang#section-1",
		"/café/日本語",
		strings.Repeat("/café/日本語/article-ümlaut", 8),
		"/valid/\ufffd/replacement-char",
	}
	for _, input := range inputs {
		allocs := testing.AllocsPerRun(100, func() {
			if got := sanitizeUserInput(input); got != input {
				t.Fatalf("sanitizeUserInput(%q) = %q, want %q", input, got, input)
			}
		})
		if allocs != 0 {
			t.Errorf("sanitizeUserInput(%q) allocated %v times, want 0", input, allocs)
		}
	}
}
