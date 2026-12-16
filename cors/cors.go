package cors

import (
	"log"
	"net/http"
	"net/url"
	"strings"
)

const (
	CorsAccessControlAllowMethodsHeaderName = "Access-Control-Allow-Methods"
	CorsAccessControlAllowOriginHeaderName  = "Access-Control-Allow-Origin"
)

func NewMiddleware(allowedHosts []string, nextHandler http.Handler) corsHandler {
	allowedHostsMap := make(map[string]bool, len(allowedHosts))
	for _, allowedHost := range allowedHosts {
		host := strings.ToLower(strings.TrimSpace(allowedHost))
		if host == "" {
			continue
		}
		allowedHostsMap[host] = true
	}

	return corsHandler{
		allowedHosts: allowedHostsMap,
		next:         nextHandler,
	}
}

type corsHandler struct {
	allowedHosts map[string]bool
	next         http.Handler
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
	log.Printf("cors: adding headers for %q", r.URL.Path)
	w.Header().Add("Vary", "Origin")

	if len(r.Header.Values("Origin")) > 1 {
		return true, false
	}

	origin := r.Header.Get("Origin")
	if origin == "" {
		return false, false
	}

	if sanitizedOrigin, ok := c.allowCORSOrigin(origin); ok {
		log.Printf("cors: sanitized origin %q", sanitizedOrigin)
		w.Header().Set(CorsAccessControlAllowOriginHeaderName, sanitizedOrigin)
		w.Header().Set(CorsAccessControlAllowMethodsHeaderName, "GET, POST")
		return true, true
	}
	return true, false
}

func (c corsHandler) allowCORSOrigin(origin string) (string, bool) {
	if origin == "" {
		return "", false
	}

	u, err := url.Parse(origin)
	if err != nil {
		log.Printf("cors: unable to parse origin %q: %v", origin, err)
		return "", false
	}

	if u.Scheme != "http" && u.Scheme != "https" {
		return "", false
	}
	if u.User != nil || u.Host == "" {
		return "", false
	}
	if u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || u.Opaque != "" || strings.Contains(origin, "#") {
		return "", false
	}

	host := strings.ToLower(u.Host)
	if !c.allowedHosts[host] {
		return "", false
	}
	return u.Scheme + "://" + host, true
}
