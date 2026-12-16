package jsv2

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

const jsContentType = "application/javascript"

const returnedJavaScriptPrefix = `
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
	const visitURL = `

const returnedJavaScriptSuffix = `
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

var (
	returnedJavaScriptPrefixBytes = []byte(returnedJavaScriptPrefix)
	returnedJavaScriptSuffixBytes = []byte(returnedJavaScriptSuffix)
	defaultSubmitURLExprBytes     = []byte("new URL('/submit.js', window.location.origin)")
	singleQuoteBytes              = []byte("'")
	escapedSingleQuoteBytes       = []byte(`\u0027`)
)

func submitURLExpr(pingBaseURL string) []byte {
	trimmedBaseURL := strings.TrimSpace(pingBaseURL)
	if trimmedBaseURL != "" {
		base := strings.TrimRight(trimmedBaseURL, "/")
		if base != "" {
			encodedURL, err := json.Marshal(base + "/submit.js")
			if err == nil {
				escapedURL := encodedURL
				if bytes.IndexByte(encodedURL, '\'') >= 0 {
					escapedURL = bytes.ReplaceAll(encodedURL, singleQuoteBytes, escapedSingleQuoteBytes)
				}
				expr := make([]byte, 0, len("new URL(")+len(escapedURL)+1)
				expr = append(expr, "new URL("...)
				expr = append(expr, escapedURL...)
				expr = append(expr, ')')
				return expr
			}
		}
	}
	return defaultSubmitURLExprBytes
}

// Script holds a pre-rendered v2 tracking script response for a fixed ping base URL.
type Script struct {
	body          []byte
	contentLength string
}

// NewScript pre-renders the v2 tracking script body and Content-Length for pingBaseURL.
func NewScript(pingBaseURL string) *Script {
	visitURL := submitURLExpr(pingBaseURL)
	body := make([]byte, 0, len(returnedJavaScriptPrefixBytes)+len(visitURL)+len(returnedJavaScriptSuffixBytes))
	body = append(body, returnedJavaScriptPrefixBytes...)
	body = append(body, visitURL...)
	body = append(body, returnedJavaScriptSuffixBytes...)
	return &Script{
		body:          body,
		contentLength: strconv.Itoa(len(body)),
	}
}

// Write writes the pre-rendered v2 tracking script response headers and body to w.
func (s *Script) Write(w http.ResponseWriter, code int) {
	h := w.Header()
	h["Content-Type"] = []string{jsContentType}
	h["Content-Length"] = []string{s.contentLength}
	// Note: All w.Header() modifications must be made BEFORE this call.
	w.WriteHeader(code)
	w.Write(s.body)
}

func Write(w http.ResponseWriter, code int, pingBaseURL string) {
	visitURL := submitURLExpr(pingBaseURL)
	contentLength := len(returnedJavaScriptPrefixBytes) + len(visitURL) + len(returnedJavaScriptSuffixBytes)
	h := w.Header()
	h["Content-Type"] = []string{jsContentType}
	h["Content-Length"] = []string{strconv.Itoa(contentLength)}
	// Note: All w.Header() modifications must be made BEFORE this call.
	w.WriteHeader(code)
	w.Write(returnedJavaScriptPrefixBytes)
	w.Write(visitURL)
	w.Write(returnedJavaScriptSuffixBytes)
}
