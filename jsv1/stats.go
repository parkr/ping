package jsv1

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
)

const statsJS = `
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
	const countsURL = new URL(__COUNTS_URL__)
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

func WriteStats(w http.ResponseWriter, pingBaseURL string) {
	countsURL, err := json.Marshal(strings.TrimRight(pingBaseURL, "/") + "/counts")
	if err != nil {
		countsURL = []byte(`"/counts"`)
	}
	escapedCountsURL := strings.ReplaceAll(string(countsURL), "'", `\u0027`)
	body := strings.Replace(statsJS, "__COUNTS_URL__", escapedCountsURL, 1)
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	// Note: All w.Header() modifications must be made BEFORE this call.
	w.WriteHeader(http.StatusOK)
	io.WriteString(w, body)
}
