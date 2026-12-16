package jsv1

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

const statsJSPrefix = `
/**
 * Fetch ping stats and write in a site-customizable way.
 *
 * Caller must implement a function writePingStatsToHTML(document, data)
 * where document is the JS DOM document, and data is an object containing
 * the response from /counts, generally {views: Numeric, visitors: Numeric}.
 * More fields may be added to 'data' later.
 */

function fetchPingStats(document, callback) {
	var httpRequest = new XMLHttpRequest();
	httpRequest.onreadystatechange = () => {
		if (httpRequest.readyState === XMLHttpRequest.DONE) {
			if (httpRequest.status > 100 && httpRequest.status < 300) {
				let data;
				try {
					data = JSON.parse(httpRequest.responseText);
				} catch (e) {
					console.error(e);
					return;
				}
				if (typeof callback === 'function') {
					callback(document, data);
				}
			} else {
				console.error('There was a problem with the request.')
				console.error(httpRequest.status, httpRequest.responseText, httpRequest)
			}
		}
	};
	const countsURLSearchParams = new URLSearchParams()
	countsURLSearchParams.append('host', document.location.hostname)
	countsURLSearchParams.append('path', document.location.pathname)
	const countsURL = new URL(`

const statsJSSuffix = `)
	countsURL.search = "?" + countsURLSearchParams.toString()
	httpRequest.open('GET', countsURL.toString(), true);
	httpRequest.send();
}

(function(){
	const onReady = () => {
		if (typeof writePingStatsToHTML === 'function') {
			fetchPingStats(document, writePingStatsToHTML);
		}
	};
	if (document.readyState === 'complete') {
		onReady();
	} else {
		document.addEventListener('readystatechange', (event) => {
			if (document.readyState === 'complete') {
				onReady();
			}
		});
	}
})()
`

var (
	statsJSPrefixBytes      = []byte(statsJSPrefix)
	statsJSSuffixBytes      = []byte(statsJSSuffix)
	countsURLFallbackBytes  = []byte(`"/counts"`)
	singleQuoteBytes        = []byte("'")
	escapedSingleQuoteBytes = []byte(`\u0027`)
)

func marshalCountsURL(pingBaseURL string) []byte {
	countsURL, err := json.Marshal(strings.TrimRight(pingBaseURL, "/") + "/counts")
	if err != nil {
		return countsURLFallbackBytes
	}
	if bytes.IndexByte(countsURL, '\'') >= 0 {
		return bytes.ReplaceAll(countsURL, singleQuoteBytes, escapedSingleQuoteBytes)
	}
	return countsURL
}

// StatsScript holds a pre-rendered /stats.js response for a fixed ping base URL.
type StatsScript struct {
	body          []byte
	contentLength string
}

// NewStatsScript pre-renders the /stats.js response body and Content-Length for pingBaseURL.
func NewStatsScript(pingBaseURL string) *StatsScript {
	escapedCountsURL := marshalCountsURL(pingBaseURL)
	body := make([]byte, 0, len(statsJSPrefixBytes)+len(escapedCountsURL)+len(statsJSSuffixBytes))
	body = append(body, statsJSPrefixBytes...)
	body = append(body, escapedCountsURL...)
	body = append(body, statsJSSuffixBytes...)
	return &StatsScript{
		body:          body,
		contentLength: strconv.Itoa(len(body)),
	}
}

// Write writes the pre-rendered /stats.js response headers and body to w.
func (s *StatsScript) Write(w http.ResponseWriter) {
	h := w.Header()
	h["Content-Type"] = []string{jsContentType}
	h["Content-Length"] = []string{s.contentLength}
	// Note: All w.Header() modifications must be made BEFORE this call.
	w.WriteHeader(http.StatusOK)
	w.Write(s.body)
}

func WriteStats(w http.ResponseWriter, pingBaseURL string) {
	escapedCountsURL := marshalCountsURL(pingBaseURL)
	contentLength := len(statsJSPrefixBytes) + len(escapedCountsURL) + len(statsJSSuffixBytes)
	h := w.Header()
	h["Content-Type"] = []string{jsContentType}
	h["Content-Length"] = []string{strconv.Itoa(contentLength)}
	// Note: All w.Header() modifications must be made BEFORE this call.
	w.WriteHeader(http.StatusOK)
	w.Write(statsJSPrefixBytes)
	w.Write(escapedCountsURL)
	w.Write(statsJSSuffixBytes)
}
