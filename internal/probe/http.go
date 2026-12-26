package probe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
)

const retryDelay = 2 * time.Second

type httpSensor struct {
	config.HTTP
	client *http.Client
	delay  time.Duration
}

func newHTTP(h config.HTTP) (*httpSensor, error) {
	if h.URLEnv != "" {
		url, err := config.Env(h.URLEnv)
		if err != nil {
			return nil, err
		}
		if err := config.CheckURL(url); err != nil {
			return nil, fmt.Errorf("%s: %w", h.URLEnv, err)
		}
		h.URL = url
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// A reused connection could hide that the service no longer accepts new ones.
	transport.DisableKeepAlives = true
	return &httpSensor{h, &http.Client{
		Transport: transport,
		Timeout:   h.Timeout.Duration,
		// Following a redirect would accept a login page as a healthy answer.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, retryDelay}, nil
}

func (h *httpSensor) Name() string { return "http/" + h.HTTP.Name }

func (h *httpSensor) Check(ctx context.Context) check.Result {
	r := check.New(h.Name())
	var err error
	for attempt := 1; attempt <= h.Attempts; attempt++ {
		if attempt > 1 && wait(ctx, h.delay) != nil {
			break
		}
		var elapsed time.Duration
		if elapsed, err = h.once(ctx); err != nil {
			continue
		}
		r.Metrics["response_ms"] = float64(elapsed.Milliseconds())
		if h.Slow.Duration > 0 && elapsed > h.Slow.Duration {
			r.Report(check.Warning, "slow: answered in %s", check.Duration(elapsed))
			return r
		}
		r.Message = "answered in " + check.Duration(elapsed)
		if attempt > 1 {
			r.Message += fmt.Sprintf(", on attempt %d", attempt)
		}
		return r
	}
	if ctx.Err() != nil {
		r.Report(check.Unknown, "check interrupted")
		return r
	}
	r.Report(check.Critical, "%v (%d attempts)", err, h.Attempts)
	return r
}

func (h *httpSensor) once(ctx context.Context) (time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.URL, nil)
	if err != nil {
		return 0, errors.New("invalid address")
	}
	req.Header.Set("User-Agent", "argos")
	started := time.Now()
	resp, err := h.client.Do(req)
	if err != nil {
		return 0, cause(err)
	}
	resp.Body.Close()
	ok := resp.StatusCode >= 200 && resp.StatusCode < 300
	if h.Status != 0 {
		ok = resp.StatusCode == h.Status
	}
	if !ok {
		return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return time.Since(started), nil
}

// cause reduces a network error to its reason. The full text repeats addresses, which may
// carry tokens, and alerts leave the machine.
func cause(err error) error {
	var timeout net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout() {
		return errors.New("timed out")
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return errors.New("host not found")
	}
	var op *net.OpError
	if errors.As(err, &op) {
		return op.Err
	}
	for {
		next := errors.Unwrap(err)
		if next == nil {
			return err
		}
		err = next
	}
}
