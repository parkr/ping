package ping

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"
)

func writeJsonResponse(w http.ResponseWriter, input interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	data, err := json.Marshal(input)
	if err != nil {
		log.Printf("error marshaling json response: %v", err)
		jsonError(w, http.StatusInternalServerError, "unable to serialize response")
		return
	}
	if _, err := w.Write(data); err != nil {
		log.Printf("error writing json response: %v", err)
	}
}

func jsonError(w http.ResponseWriter, statusCode int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	// Note: All w.Header() modifications must be made BEFORE this call.
	w.WriteHeader(statusCode)
	if err := json.NewEncoder(w).Encode(map[string]string{"error": message}); err != nil {
		log.Printf("error encoding json error response: %v", err)
	}
}

func sanitizeUserInput(input string) string {
	for i := 0; i < len(input); i++ {
		if uint8(input[i]-0x20) >= 0x5f {
			return sanitizeUserInputSlow(input, i)
		}
	}
	// Guaranteed free of control characters; ReplaceAll is a zero-alloc no-op
	// that makes newline sanitization statically visible to CodeQL.
	input = strings.ReplaceAll(input, "\n", "")
	return strings.ReplaceAll(input, "\r", "")
}

func sanitizeUserInputSlow(input string, first int) string {
	var b strings.Builder
	b.Grow(len(input))
	start := 0
	for i := first; i < len(input); {
		c := input[i]
		if uint8(c-0x20) < 0x5f {
			i++
			continue
		}
		if c < 0x80 {
			if i > start {
				b.WriteString(input[start:i])
			}
			i++
			start = i
			continue
		}
		r, size := utf8.DecodeRuneInString(input[i:])
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			if i > start {
				b.WriteString(input[start:i])
			}
			i += size
			start = i
		} else if r == utf8.RuneError && size == 1 {
			if i > start {
				b.WriteString(input[start:i])
			}
			b.WriteRune(utf8.RuneError)
			i++
			start = i
		} else {
			i += size
		}
	}
	if start < len(input) {
		b.WriteString(input[start:])
	}
	out := b.String()
	out = strings.ReplaceAll(out, "\n", "")
	return strings.ReplaceAll(out, "\r", "")
}
