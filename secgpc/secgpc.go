package secgpc

import (
	"net/http"
	"strings"
)

const (
	SecGPCHeaderName         = "Sec-GPC"
	SecGPCHeaderValue        = "1"
	canonicalSecGPCHeaderKey = "Sec-Gpc"
)

func RequestsGlobalPrivacyControl(r *http.Request) bool {
	if r == nil {
		return false
	}
	for _, value := range r.Header[canonicalSecGPCHeaderKey] {
		if value == SecGPCHeaderValue {
			return true
		}
		for rem := value; rem != ""; {
			var part string
			part, rem, _ = strings.Cut(rem, ",")
			if strings.TrimSpace(part) == SecGPCHeaderValue {
				return true
			}
		}
	}
	return false
}

func SetGlobalPrivacyControl(w http.ResponseWriter) {
	w.Header()[canonicalSecGPCHeaderKey] = []string{SecGPCHeaderValue}
}

func NewMiddleware(nextHandler http.Handler) http.Handler {
	return secgpcMiddleware{nextHandler: nextHandler}
}

type secgpcMiddleware struct {
	nextHandler http.Handler
}

func (d secgpcMiddleware) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h["Vary"] = append(h["Vary"], SecGPCHeaderName)
	if cc := h["Cache-Control"]; len(cc) != 1 || cc[0] != "no-store" {
		h["Cache-Control"] = []string{"no-store"}
	}
	if RequestsGlobalPrivacyControl(r) {
		SetGlobalPrivacyControl(w)
		// Note: All w.Header() modifications must be made BEFORE this call.
		w.WriteHeader(http.StatusNoContent)
		return
	}
	d.nextHandler.ServeHTTP(w, r)
}
