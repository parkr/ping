package ping

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"unicode"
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
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return -1
		}
		return r
	}, input)
}
