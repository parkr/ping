package jsv2

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

const returnedJavaScript = `
function logVisit(document) {
	var httpRequest = new XMLHttpRequest();
	httpRequest.onreadystatechange = () => {
		if (httpRequest.readyState === XMLHttpRequest.DONE) {
			if (httpRequest.status > 100 && httpRequest.status < 300) {
				console.log("visit log result:", httpRequest.responseText)
			} else {
				console.error('There was a problem with the request.')
				console.error(httpRequest.status, httpRequest.responseText, httpRequest)
			}
		}
	};
	const visitSearchParams = new URLSearchParams()
	visitSearchParams.append('host', document.location.hostname)
	visitSearchParams.append('path', document.location.pathname)
	const visitURL = %s
	visitURL.search = "?" + visitSearchParams.toString()
	httpRequest.open('POST', visitURL.toString(), true);
	httpRequest.send();
}
(function(){
	if (document.readyState === 'complete') {
		logVisit(document)
	} else {
		document.addEventListener('readystatechange', (event) => {
			if (document.readyState === 'complete') {
				logVisit(document)
			}
		});
	}
})()
`

func submitURLExpr(pingBaseURL string) string {
	trimmedBaseURL := strings.TrimSpace(pingBaseURL)
	if trimmedBaseURL != "" {
		base := strings.TrimRight(trimmedBaseURL, "/")
		if base != "" {
			encodedURL, err := json.Marshal(base + "/submit.js")
			if err == nil {
				return fmt.Sprintf("new URL(%s)", encodedURL)
			}
		}
	}
	return "new URL('/submit.js', window.location.origin)"
}

func Write(w http.ResponseWriter, code int, pingBaseURL string) {
	body := fmt.Sprintf(returnedJavaScript, submitURLExpr(pingBaseURL))
	w.Header().Set("Content-Type", "application/javascript")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	// Note: All w.Header() modifications must be made BEFORE this call.
	w.WriteHeader(code)
	io.WriteString(w, body)
}
