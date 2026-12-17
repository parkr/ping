package ping

import (
	"log"
	"net/http"
	"net/url"
	"strings"

	"github.com/parkr/ping/v2/jsv1"
)

func NewHostAuthMiddleware(allowedHosts []string, nextHandler http.Handler) http.Handler {
	allowedHostsMap := make(map[string]bool, len(allowedHosts))
	for _, allowedHost := range allowedHosts {
		host := strings.ToLower(strings.TrimSpace(allowedHost))
		if host == "" {
			continue
		}
		allowedHostsMap[host] = true
	}

	return hostAuthMiddleware{
		allowedHosts: allowedHostsMap,
		next:         nextHandler,
	}
}

type hostAuthMiddleware struct {
	allowedHosts map[string]bool
	next         http.Handler
}

func (m hostAuthMiddleware) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	referrer := r.Referer()
	if referrer == "" {
		log.Println("empty referrer")
		jsv1.Error(w, http.StatusBadRequest, "empty referrer")
		return
	}

	host, _, ok := parseHTTPReferer(referrer)
	if !ok {
		u, err := url.Parse(referrer)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Host == "" {
			log.Println("invalid referrer:", sanitizeUserInput(referrer))
			jsv1.Error(w, http.StatusBadRequest, "invalid referrer")
			return
		}
		host = u.Host
	}

	if !m.allowedHost(host) && !m.allowedHost(strings.ToLower(host)) {
		log.Println("unauthorized host:", sanitizeUserInput(host))
		jsv1.Error(w, http.StatusUnauthorized, "unauthorized host")
		return
	}

	m.next.ServeHTTP(w, r)
}

func (m hostAuthMiddleware) allowedHost(hostname string) bool {
	_, ok := m.allowedHosts[hostname]
	return ok
}

func isValidHostLabelByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '.' || b == '-'
}

// parseHTTPReferer is a zero-allocation fast path equivalent to url.Parse for
// standard lowercase http/https URLs with ASCII hostname[:port] and plain ASCII
// paths. Non-matching inputs return ok=false so callers fall back to url.Parse.
func parseHTTPReferer(raw string) (host, path string, ok bool) {
	var i int
	switch {
	case strings.HasPrefix(raw, "https://"):
		i = len("https://")
	case strings.HasPrefix(raw, "http://"):
		i = len("http://")
	default:
		return "", "", false
	}

	hostStart := i
	colonIdx := -1
	for i < len(raw) {
		b := raw[i]
		if b == '/' || b == '?' || b == '#' {
			break
		}
		if colonIdx < 0 {
			if b == ':' {
				if i == hostStart {
					return "", "", false
				}
				colonIdx = i
			} else if !isValidHostLabelByte(b) {
				return "", "", false
			}
		} else if b < '0' || b > '9' {
			return "", "", false
		}
		i++
	}
	if i == hostStart || (colonIdx >= 0 && colonIdx == i-1) {
		return "", "", false
	}
	host = raw[hostStart:i]

	if i == len(raw) {
		return host, "", true
	}

	if raw[i] == '/' {
		pathStart := i
		for i < len(raw) {
			b := raw[i]
			if b == '?' || b == '#' {
				break
			}
			if b < 0x20 || b >= 0x7f || b == '%' || b == '\\' {
				return "", "", false
			}
			i++
		}
		path = raw[pathStart:i]
	}

	inFrag := false
	for i < len(raw) {
		b := raw[i]
		if b < 0x20 || b >= 0x7f {
			return "", "", false
		}
		if b == '#' {
			inFrag = true
		} else if inFrag && b == '%' {
			return "", "", false
		}
		i++
	}

	return host, path, true
}
