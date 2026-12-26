package notify

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/episode"
)

func post(t *testing.T, format, text string, status int) (map[string]any, error) {
	t.Helper()
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(data, &body); err != nil {
			t.Error(err)
		}
		w.WriteHeader(status)
	}))
	defer server.Close()
	t.Setenv("HOOK", server.URL)
	n, err := New(config.Notify{WebhookEnv: "HOOK", Format: format}, func(error) {})
	if err != nil {
		t.Fatal(err)
	}
	err = n.Send(t.Context(), episode.Alert{Project: "app", Event: episode.Opened, Check: "jobs/q", Level: check.Critical, Text: text})
	return body, err
}

func TestFormats(t *testing.T) {
	for _, tc := range []struct{ format, field, text, want string }{
		{"json", "text", "a < b", "a < b"},
		{"slack", "text", "<!channel> & co", "&lt;!channel&gt; &amp; co"},
		{"discord", "content", strings.Repeat("é", 3000), "…"},
	} {
		body, err := post(t, tc.format, tc.text, 204)
		if err != nil {
			t.Errorf("%s: %v", tc.format, err)
		}
		got, _ := body[tc.field].(string)
		if !strings.Contains(got, tc.want) || utf8.RuneCountInString(got) > 2000 {
			t.Errorf("%s: %.80q", tc.format, got)
		}
	}
	if _, err := post(t, "json", "x", 500); err == nil {
		t.Error("a refused alert counted as delivered")
	}
}

func TestErrorsHideTheWebhook(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	t.Setenv("HOOK", server.URL+"/s3cret")
	n, err := New(config.Notify{WebhookEnv: "HOOK", Format: "json"}, func(error) {})
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Send(t.Context(), episode.Alert{}); err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("error = %v", err)
	}
}
