package jsv1

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
)

const returnedJavaScript = "(function(){})();"
const lengthOfJavaScript = "17"

func Write(w http.ResponseWriter, code int) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Content-Length", lengthOfJavaScript)
	// Note: All w.Header() modifications must be made BEFORE this call.
	w.WriteHeader(code)
	io.WriteString(w, returnedJavaScript)
}

func Error(w http.ResponseWriter, code int, err string) {
	encoded, marshalErr := json.Marshal(err)
	if marshalErr != nil {
		encoded = []byte(`"internal error"`)
	}
	content := fmt.Sprintf("(function(){console.error(%s)})();", encoded)
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(content)))
	// Note: All w.Header() modifications must be made BEFORE this call.
	w.WriteHeader(code)
	io.WriteString(w, content)
}
