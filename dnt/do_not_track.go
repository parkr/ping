package dnt

import (
	"net/http"
	"strings"
)

const (
	DoNotTrackHeaderName  = "DNT"
	DoNotTrackHeaderValue = "1"
	canonicalDNTHeaderKey = "Dnt"
)

func RequestsDoNotTrack(r *http.Request) bool {
	if r == nil {
		return false
	}
	for _, value := range r.Header[canonicalDNTHeaderKey] {
		if value == DoNotTrackHeaderValue {
			return true
		}
		for rem := value; rem != ""; {
			var part string
			part, rem, _ = strings.Cut(rem, ",")
			if strings.TrimSpace(part) == DoNotTrackHeaderValue {
				return true
			}
		}
	}
	return false
}

func SetDoNotTrack(w http.ResponseWriter) {
	w.Header()[canonicalDNTHeaderKey] = []string{DoNotTrackHeaderValue}
}

func NewMiddleware(nextHandler http.Handler) http.Handler {
	return dntMiddleware{nextHandler: nextHandler}
}

type dntMiddleware struct {
	nextHandler http.Handler
}

func (d dntMiddleware) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h["Vary"] = append(h["Vary"], DoNotTrackHeaderName)
	if cc := h["Cache-Control"]; len(cc) != 1 || cc[0] != "no-store" {
		h["Cache-Control"] = []string{"no-store"}
	}
	if RequestsDoNotTrack(r) {
		SetDoNotTrack(w)
		// Note: All w.Header() modifications must be made BEFORE this call.
		w.WriteHeader(http.StatusNoContent)
		return
	}
	d.nextHandler.ServeHTTP(w, r)
}
