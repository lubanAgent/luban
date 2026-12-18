package web

import (
	"net/http"
	"net/http/httptest"

	"testing"
)

func TestWorkbenchIdentity(t *testing.T) {
	p := Platform{LocalToken: "local-test"}
	for _, tc := range []struct {
		name, remote, host, key, value, want string
	}{
		{"local", "127.0.0.1:9000", "127.0.0.1:8080", "Sec-Fetch-Site", "same-origin", "local-test"},
		{"external peer", "192.0.2.2:9000", "localhost:8080", "", "", ""},
		{"untrusted host", "127.0.0.1:9000", "site.example", "", "", ""},
		{"proxy", "127.0.0.1:9000", "localhost:8080", "X-Forwarded-For", "192.0.2.2", ""},
		{"cross origin", "127.0.0.1:9000", "localhost:8080", "Origin", "http://site.example", ""},
		{"plain API request", "127.0.0.1:9000", "localhost:8080", "X-Luban-Workbench", "", ""},
		{"explicit member", "127.0.0.1:9000", "localhost:8080", "Authorization", "Bearer other-member", "other-member"},
		{"invalid authorization", "127.0.0.1:9000", "localhost:8080", "Authorization", "Basic invalid", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr, r.Host = tc.remote, tc.host
			r.Header.Set("X-Luban-Workbench", "1")
			if tc.key != "" {
				r.Header.Set(tc.key, tc.value)
			}
			if got := p.requestToken(r); got != tc.want {
				t.Fatalf("identity %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHostedRoutes(t *testing.T) {
	h := Handler()
	for _, test := range []struct {
		method string
		path   string
		status int
	}{
		{http.MethodGet, "/ready", http.StatusOK},
		{http.MethodPost, "/ready", http.StatusMethodNotAllowed},
		{http.MethodPost, "/luban/ai/agent/summary", http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(test.method, test.path, nil))
		if rec.Code != test.status {
			t.Errorf("%s %s: got %d, want %d", test.method, test.path, rec.Code, test.status)
		}
	}
}
