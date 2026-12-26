// Package notify delivers alerts to the desktop and to a webhook.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"time"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/episode"
)

const timeout = 10 * time.Second

// Notifier sends alerts to the channels of a project.
type Notifier struct {
	desktop bool
	webhook string
	format  string
	client  *http.Client
	// Warn reports a channel that failed while another one delivered.
	Warn func(error)
}

// New reads the channels of a configuration.
func New(c config.Notify, warn func(error)) (*Notifier, error) {
	n := &Notifier{desktop: c.Desktop, format: c.Format, client: &http.Client{Timeout: timeout}, Warn: warn}
	if c.Desktop {
		if _, err := exec.LookPath("notify-send"); err != nil {
			return nil, errors.New("notify.desktop needs the notify-send command")
		}
	}
	if c.WebhookEnv != "" {
		address, err := config.Env(c.WebhookEnv)
		if err != nil {
			return nil, err
		}
		if err := config.CheckURL(address); err != nil {
			return nil, fmt.Errorf("%s: %w", c.WebhookEnv, err)
		}
		n.webhook = address
	}
	return n, nil
}

// Channels tells whether there is anywhere to send an alert.
func (n *Notifier) Channels() bool { return n.desktop || n.webhook != "" }

// Send succeeds when at least one channel got the alert. Failing because of one of them
// would repeat it on the others until all of them worked.
func (n *Notifier) Send(ctx context.Context, a episode.Alert) error {
	if !n.Channels() {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var failed []error
	delivered := false
	try := func(err error) {
		if err != nil {
			failed = append(failed, err)
		} else {
			delivered = true
		}
	}
	if n.desktop {
		try(desktop(ctx, a))
	}
	if n.webhook != "" {
		try(n.post(ctx, a))
	}
	err := errors.Join(failed...)
	if delivered && err != nil {
		n.Warn(err)
		return nil
	}
	return err
}

// Title is the first line of an alert.
func Title(a episode.Alert) string {
	state := strings.ToUpper(string(a.Level))
	if a.Event == episode.Recovered {
		state = "RECOVERED"
	}
	return fmt.Sprintf("%s: %s %s", a.Project, state, a.Check)
}

func desktop(ctx context.Context, a episode.Alert) error {
	urgency := "normal"
	if a.Level == check.Critical {
		urgency = "critical"
	}
	out, err := exec.CommandContext(ctx, "notify-send", "--app-name=Argos", "--urgency="+urgency, "--", Title(a), markup(a.Text)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("notify-send: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func markup(text string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text)
}

func (n *Notifier) post(ctx context.Context, a episode.Alert) error {
	var body any = a
	switch n.format {
	case "slack":
		body = map[string]string{"text": "*" + markup(Title(a)) + "*\n" + markup(a.Text)}
	case "discord":
		text := []rune("**" + Title(a) + "**\n" + a.Text)
		if len(text) > 2000 { // Discord refuses longer messages.
			text = append(text[:1999], '…')
		}
		body = map[string]any{"content": string(text), "allowed_mentions": map[string]any{"parse": []string{}}}
	}
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.webhook, bytes.NewReader(data))
	if err != nil {
		return errors.New("webhook: invalid address")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := n.client.Do(req)
	if err != nil {
		// The address is the credential of the webhook, and url.Error repeats it.
		var wrapped *url.Error
		if errors.As(err, &wrapped) {
			err = wrapped.Err
		}
		return fmt.Errorf("webhook: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("webhook: HTTP %d", resp.StatusCode)
	}
	return nil
}
