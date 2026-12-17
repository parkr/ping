package cors

import (
	"math"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"
)

const (
	CorsAccessControlAllowMethodsHeaderName = "Access-Control-Allow-Methods"
	CorsAccessControlAllowOriginHeaderName  = "Access-Control-Allow-Origin"
)

func NewMiddleware(allowedHosts []string, nextHandler http.Handler) corsHandler {
	allowedOrigins := make(map[string]string, len(allowedHosts)*2)
	maxOriginLen := 0
	maxOriginRunes := 0
	hasNonASCII := false

	for _, allowedHost := range allowedHosts {
		host := strings.ToLower(strings.TrimSpace(allowedHost))
		if host == "" {
			continue
		}
		for _, scheme := range [2]string{"http", "https"} {
			candidate := scheme + "://" + host
			u, err := url.Parse(candidate)
			if err != nil ||
				u.Scheme != scheme ||
				u.User != nil ||
				u.Host == "" ||
				u.Path != "" ||
				u.RawQuery != "" ||
				u.Fragment != "" ||
				u.ForceQuery ||
				u.Opaque != "" ||
				strings.Contains(candidate, "#") ||
				strings.ToLower(u.Host) != host {
				continue
			}
			allowedOrigins[candidate] = candidate
			if len(candidate) > maxOriginLen {
				maxOriginLen = len(candidate)
			}
			candidateRunes := len(candidate)
			for i := 0; i < len(candidate); i++ {
				if candidate[i] >= utf8.RuneSelf {
					hasNonASCII = true
					candidateRunes = utf8.RuneCountInString(candidate)
					break
				}
			}
			if candidateRunes > maxOriginRunes {
				maxOriginRunes = candidateRunes
			}
		}
	}

	maxOriginInputLen := maxOriginLen
	if hasNonASCII {
		// Accommodate Unicode case-conversion shrinkage: each rune in strings.ToLower(origin)
		// consumes at most utf8.UTFMax bytes of the input Origin header.
		if maxOriginRunes > math.MaxInt/utf8.UTFMax {
			maxOriginInputLen = math.MaxInt
		} else {
			maxOriginInputLen = maxOriginRunes * utf8.UTFMax
		}
	}

	return corsHandler{
		allowedOrigins:    allowedOrigins,
		maxOriginLen:      maxOriginLen,
		maxOriginInputLen: maxOriginInputLen,
		hasNonASCII:       hasNonASCII,
		next:              nextHandler,
	}
}

type corsHandler struct {
	allowedOrigins    map[string]string
	maxOriginLen      int
	maxOriginInputLen int
	hasNonASCII       bool
	next              http.Handler
}

// ServeHTTP adds CORS headers.
func (c corsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	originPresent, originAllowed := c.addCORSHeaders(w, r)
	if r.Method == http.MethodOptions {
		// According to the documentation for ResponseWriter.WriteHeader and
		// ResponseWriter.Header, modifications to the Header must happen BEFORE
		// any call to WriteHeader. That means it should be, in order:
		// 1. Write all your Headers
		// 2. Call WriteHeader to set your status
		// 3. Write to the body
		if originPresent && !originAllowed {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	c.next.ServeHTTP(w, r)
}

func (c corsHandler) addCORSHeaders(w http.ResponseWriter, r *http.Request) (bool, bool) {
	h := w.Header()
	h["Vary"] = append(h["Vary"], "Origin")

	origins := r.Header["Origin"]
	if len(origins) > 1 {
		return true, false
	}
	if len(origins) == 0 || origins[0] == "" {
		return false, false
	}

	if sanitizedOrigin, ok := c.allowCORSOrigin(origins[0]); ok {
		h[CorsAccessControlAllowOriginHeaderName] = []string{sanitizedOrigin}
		h[CorsAccessControlAllowMethodsHeaderName] = []string{"GET, POST"}
		return true, true
	}
	return true, false
}

func (c corsHandler) allowCORSOrigin(origin string) (string, bool) {
	if origin == "" || len(origin) > c.maxOriginInputLen {
		return "", false
	}

	if len(origin) <= c.maxOriginLen {
		if canonical, ok := c.allowedOrigins[origin]; ok {
			return canonical, true
		}
	}

	hasUpper := false
	for i := 0; i < len(origin); i++ {
		b := origin[i]
		if b >= utf8.RuneSelf {
			if !c.hasNonASCII {
				return "", false
			}
			canonical, ok := c.allowedOrigins[strings.ToLower(origin)]
			return canonical, ok
		}
		if b >= 'A' && b <= 'Z' {
			hasUpper = true
		}
	}
	if !hasUpper || len(origin) > c.maxOriginLen {
		return "", false
	}

	var buf [256]byte
	if len(origin) <= len(buf) {
		for i := 0; i < len(origin); i++ {
			b := origin[i]
			if b >= 'A' && b <= 'Z' {
				b += 'a' - 'A'
			}
			buf[i] = b
		}
		canonical, ok := c.allowedOrigins[string(buf[:len(origin)])]
		return canonical, ok
	}

	canonical, ok := c.allowedOrigins[strings.ToLower(origin)]
	return canonical, ok
}
