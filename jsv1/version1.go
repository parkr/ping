package jsv1

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
)

const (
	returnedJavaScript = "(function(){})();"
	lengthOfJavaScript = "17"
	jsContentType      = "application/javascript; charset=utf-8"
	errorPrefix        = "(function(){console.error("
	errorSuffix        = ")})();"
)

var (
	returnedJavaScriptBytes = []byte(returnedJavaScript)
	errorPrefixBytes        = []byte(errorPrefix)
	errorSuffixBytes        = []byte(errorSuffix)
	errorFallbackEncoded    = []byte(`"internal error"`)
)

func Write(w http.ResponseWriter, code int) {
	h := w.Header()
	h["Content-Type"] = []string{jsContentType}
	h["Content-Length"] = []string{lengthOfJavaScript}
	// Note: All w.Header() modifications must be made BEFORE this call.
	w.WriteHeader(code)
	w.Write(returnedJavaScriptBytes)
}

func Error(w http.ResponseWriter, code int, err string) {
	encoded, marshalErr := json.Marshal(err)
	if marshalErr != nil {
		encoded = errorFallbackEncoded
	}
	content := slices.Concat(errorPrefixBytes, encoded, errorSuffixBytes)

	h := w.Header()
	h["Content-Type"] = []string{jsContentType}
	h["Content-Length"] = []string{strconv.Itoa(len(content))}
	// Note: All w.Header() modifications must be made BEFORE this call.
	w.WriteHeader(code)
	w.Write(content)
}
