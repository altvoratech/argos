package probe

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
)

func httpCheck(t *testing.T, url string, change func(*config.HTTP)) check.Result {
	t.Helper()
	h := config.HTTP{Name: "api", URL: url, Attempts: 2, Timeout: config.Duration{Duration: 200 * time.Millisecond}}
	if change != nil {
		change(&h)
	}
	s, err := newHTTP(h)
	if err != nil {
		t.Fatal(err)
	}
	s.delay = time.Millisecond
	return s.Check(t.Context())
}

func TestHTTP(t *testing.T) {
	var calls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/flaky", func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
		}
	})
	mux.HandleFunc("/down", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	mux.HandleFunc("/login", func(http.ResponseWriter, *http.Request) {})
	mux.Handle("/private", http.RedirectHandler("/login", http.StatusFound))
	mux.HandleFunc("/hangs", func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	for _, tc := range []struct {
		path  string
		level check.Level
		want  string
	}{
		{"/flaky", check.OK, "attempt 2"},
		{"/down", check.Critical, "HTTP 502"},
		{"/private", check.Critical, "HTTP 302"},
		{"/hangs", check.Critical, "timed out"},
	} {
		if r := httpCheck(t, server.URL+tc.path, nil); r.Level != tc.level || !strings.Contains(r.Message, tc.want) {
			t.Errorf("%s = %s %q, want %s %q", tc.path, r.Level, r.Message, tc.level, tc.want)
		}
	}
	if r := httpCheck(t, server.URL+"/private", func(h *config.HTTP) { h.Status = 302 }); r.Level != check.OK {
		t.Errorf("expected status refused: %+v", r)
	}
}

func TestHTTPErrorsHideTheAddress(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	for _, url := range []string{server.URL + "/?token=s3cret", "http://user:s3cret@host.invalid/s3cret"} {
		r := httpCheck(t, url, nil)
		if r.Level != check.Critical || strings.Contains(r.Message, "s3cret") {
			t.Errorf("%s %q", r.Level, r.Message)
		}
	}
}
