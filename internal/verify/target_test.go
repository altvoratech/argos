package verify

import (
	"strings"
	"testing"

	"github.com/altvoratech/argos/internal/config"
)

func TestTarget(t *testing.T) {
	local := config.Target{Env: "DB", Hosts: []string{"localhost", "127.0.0.1", "::1"}}
	for address, ok := range map[string]bool{
		"postgres://u:secret@localhost:5432/db":                    true,
		"postgresql+psycopg://u:secret@127.0.0.1/db":               true,
		"postgres://u:secret@[::1]/db":                             true,
		"postgres:///db?host=/var/run/postgresql":                  true,
		"redis://LOCALHOST:6379":                                   true,
		"postgres://u:secret@db.prod.com/db":                       false,
		"postgresql+psycopg://u:secret@db.prod.com/db":             false,
		"postgres://u:secret@localhost/db?host=db.prod.com":        false,
		"postgres://u:secret@localhost,db.prod.com/db":             false,
		"postgres://u:secret@localhost/db?hostaddr=10.0.0.1":       false,
		"postgres://u:secret@localhost.prod.com/db":                false,
		"postgres://localhost:secret@db.prod.com/db":               false,
		"host=db.prod.com user=u password=secret dbname=localhost": false,
		"mysql://u:secret@db.prod.com/localhost":                   false,
		"secret":                                                   false,
		"":                                                         false,
	} {
		t.Setenv("DB", address)
		err := target(local)
		if (err == nil) != ok {
			t.Errorf("%q: %v", address, err)
		}
		if err != nil && strings.Contains(err.Error(), "secret") {
			t.Errorf("the message shows the address: %v", err)
		}
	}
}
