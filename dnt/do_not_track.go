package dnt

import (
	"net/http"
	"strings"
)

const DoNotTrackHeaderName = "DNT"
const DoNotTrackHeaderValue = "1"

func RequestsDoNotTrack(r *http.Request) bool {
	if r == nil {
		return false
	}
	for _, value := range r.Header.Values(DoNotTrackHeaderName) {
		for _, part := range strings.Split(value, ",") {
			if strings.TrimSpace(part) == DoNotTrackHeaderValue {
				return true
			}
		}
	}
	return false
}

func SetDoNotTrack(w http.ResponseWriter) {
	w.Header().Set(DoNotTrackHeaderName, DoNotTrackHeaderValue)
}

func NewMiddleware(nextHandler http.Handler) http.Handler {
	return dntMiddleware{nextHandler: nextHandler}
}

type dntMiddleware struct {
	nextHandler http.Handler
}

func (d dntMiddleware) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", DoNotTrackHeaderName)
	w.Header().Set("Cache-Control", "no-store")
	if RequestsDoNotTrack(r) {
		SetDoNotTrack(w)
		// Note: All w.Header() modifications must be made BEFORE this call.
		w.WriteHeader(http.StatusNoContent)
		return
	}
	d.nextHandler.ServeHTTP(w, r)
}
