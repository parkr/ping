package secgpc

import (
	"net/http"
	"strings"
)

const SecGPCHeaderName = "Sec-GPC"
const SecGPCHeaderValue = "1"

func RequestsGlobalPrivacyControl(r *http.Request) bool {
	if r == nil {
		return false
	}
	for _, value := range r.Header.Values(SecGPCHeaderName) {
		for _, part := range strings.Split(value, ",") {
			if strings.TrimSpace(part) == SecGPCHeaderValue {
				return true
			}
		}
	}
	return false
}

func SetGlobalPrivacyControl(w http.ResponseWriter) {
	w.Header().Set(SecGPCHeaderName, SecGPCHeaderValue)
}

func NewMiddleware(nextHandler http.Handler) http.Handler {
	return secgpcMiddleware{nextHandler: nextHandler}
}

type secgpcMiddleware struct {
	nextHandler http.Handler
}

func (d secgpcMiddleware) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", SecGPCHeaderName)
	w.Header().Set("Cache-Control", "no-store")
	if RequestsGlobalPrivacyControl(r) {
		SetGlobalPrivacyControl(w)
		// Note: All w.Header() modifications must be made BEFORE this call.
		w.WriteHeader(http.StatusNoContent)
		return
	}
	d.nextHandler.ServeHTTP(w, r)
}
