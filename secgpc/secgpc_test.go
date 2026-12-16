package secgpc

import (
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"reflect"
	"testing"
)

func TestRequestsGlobalPrivacyControl(t *testing.T) {
	// Header is set correctly. Do not track this request.
	req := &http.Request{Header: http.Header(map[string][]string{
		// We use Sec-Gpc here instead of Sec-GPC because of the way req.Header.Get
		// works. It converts the input with CanonicalMIMEHeaderKey and
		// checks the map for that value. When the request is built, the
		// map is made by converting keys using this same method so the
		// lookup is always seamless.
		"Sec-Gpc": {SecGPCHeaderValue},
	})}

	if !RequestsGlobalPrivacyControl(req) {
		t.Fatalf("expected Sec-GPC header to be respected, headers: %+v, %s header: %+v",
			req.Header,
			textproto.CanonicalMIMEHeaderKey(SecGPCHeaderName),
			req.Header.Get(SecGPCHeaderName))
	}

	// Header is not set. We can track this request.
	req = &http.Request{Header: map[string][]string{}}

	if RequestsGlobalPrivacyControl(req) {
		t.Fatalf("expected lack of Sec-GPC header to mean we can track")
	}

	// Header is not set correctly. We can track this request.
	req = &http.Request{Header: map[string][]string{
		"Sec-Gpc": {"!"},
	}}

	if RequestsGlobalPrivacyControl(req) {
		t.Fatalf("expected value of Sec-GPC header to mean we can track")
	}
}

func TestRequestsGlobalPrivacyControl_EdgeCases(t *testing.T) {
	tests := []struct {
		name   string
		req    *http.Request
		expect bool
	}{
		{
			name:   "nil request",
			req:    nil,
			expect: false,
		},
		{
			name:   "whitespace around 1",
			req:    &http.Request{Header: http.Header{"Sec-Gpc": {" 1 "}}},
			expect: true,
		},
		{
			name:   "tabs around 1",
			req:    &http.Request{Header: http.Header{"Sec-Gpc": {"\t1\t"}}},
			expect: true,
		},
		{
			name:   "comma-separated 0, 1",
			req:    &http.Request{Header: http.Header{"Sec-Gpc": {"0, 1"}}},
			expect: true,
		},
		{
			name:   "comma-separated 1, 1",
			req:    &http.Request{Header: http.Header{"Sec-Gpc": {"1, 1"}}},
			expect: true,
		},
		{
			name:   "multiple Sec-GPC header lines with 1 second",
			req:    &http.Request{Header: http.Header{"Sec-Gpc": {"0", "1"}}},
			expect: true,
		},
		{
			name:   "multiple Sec-GPC header lines with comma-separated 1",
			req:    &http.Request{Header: http.Header{"Sec-Gpc": {"0", "2, 1"}}},
			expect: true,
		},
		{
			name:   "explicit 0",
			req:    &http.Request{Header: http.Header{"Sec-Gpc": {"0"}}},
			expect: false,
		},
		{
			name:   "multi-value without 1",
			req:    &http.Request{Header: http.Header{"Sec-Gpc": {"0, 0"}}},
			expect: false,
		},
		{
			name:   "10 is not 1",
			req:    &http.Request{Header: http.Header{"Sec-Gpc": {"10"}}},
			expect: false,
		},
		{
			name:   "empty commas",
			req:    &http.Request{Header: http.Header{"Sec-Gpc": {", , "}}},
			expect: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := RequestsGlobalPrivacyControl(tc.req); got != tc.expect {
				t.Errorf("RequestsGlobalPrivacyControl() = %v, want %v", got, tc.expect)
			}
		})
	}
}

func TestMiddleware_HeadersAndOptOut(t *testing.T) {
	tests := []struct {
		name             string
		headerValues     []string
		preVary          string
		wantStatus       int
		wantNextCalled   bool
		wantSecGPCHeader string
		wantVary         []string
	}{
		{
			name:             "opted out with Sec-GPC 1",
			headerValues:     []string{"1"},
			wantStatus:       http.StatusNoContent,
			wantNextCalled:   false,
			wantSecGPCHeader: SecGPCHeaderValue,
			wantVary:         []string{SecGPCHeaderName},
		},
		{
			name:             "opted out with whitespace Sec-GPC",
			headerValues:     []string{" 1 "},
			wantStatus:       http.StatusNoContent,
			wantNextCalled:   false,
			wantSecGPCHeader: SecGPCHeaderValue,
			wantVary:         []string{SecGPCHeaderName},
		},
		{
			name:             "opted out with multi-value Sec-GPC 0, 1",
			headerValues:     []string{"0, 1"},
			wantStatus:       http.StatusNoContent,
			wantNextCalled:   false,
			wantSecGPCHeader: SecGPCHeaderValue,
			wantVary:         []string{SecGPCHeaderName},
		},
		{
			name:             "opted out with multi-value Sec-GPC 1, 1",
			headerValues:     []string{"1, 1"},
			wantStatus:       http.StatusNoContent,
			wantNextCalled:   false,
			wantSecGPCHeader: SecGPCHeaderValue,
			wantVary:         []string{SecGPCHeaderName},
		},
		{
			name:             "pass-through without Sec-GPC header",
			headerValues:     nil,
			wantStatus:       http.StatusOK,
			wantNextCalled:   true,
			wantSecGPCHeader: "",
			wantVary:         []string{SecGPCHeaderName},
		},
		{
			name:             "pass-through with Sec-GPC 0",
			headerValues:     []string{"0"},
			wantStatus:       http.StatusOK,
			wantNextCalled:   true,
			wantSecGPCHeader: "",
			wantVary:         []string{SecGPCHeaderName},
		},
		{
			name:             "preserves existing Vary header on pass-through",
			headerValues:     []string{"0"},
			preVary:          "Origin",
			wantStatus:       http.StatusOK,
			wantNextCalled:   true,
			wantSecGPCHeader: "",
			wantVary:         []string{"Origin", SecGPCHeaderName},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			nextCalled := false
			handler := NewMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				nextCalled = true
				w.WriteHeader(http.StatusOK)
			}))

			req := httptest.NewRequest(http.MethodGet, "/ping", nil)
			for _, v := range tc.headerValues {
				req.Header.Add(SecGPCHeaderName, v)
			}

			rec := httptest.NewRecorder()
			if tc.preVary != "" {
				rec.Header().Add("Vary", tc.preVary)
			}

			handler.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if nextCalled != tc.wantNextCalled {
				t.Errorf("nextCalled = %v, want %v", nextCalled, tc.wantNextCalled)
			}
			if gotSecGPC := rec.Header().Get(SecGPCHeaderName); gotSecGPC != tc.wantSecGPCHeader {
				t.Errorf("%s response header = %q, want %q", SecGPCHeaderName, gotSecGPC, tc.wantSecGPCHeader)
			}
			if gotCC := rec.Header().Get("Cache-Control"); gotCC != "no-store" {
				t.Errorf("Cache-Control = %q, want %q", gotCC, "no-store")
			}
			if gotVary := rec.Header().Values("Vary"); !reflect.DeepEqual(gotVary, tc.wantVary) {
				t.Errorf("Vary = %v, want %v", gotVary, tc.wantVary)
			}
		})
	}
}
