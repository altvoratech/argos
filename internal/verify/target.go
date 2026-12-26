package verify

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/altvoratech/argos/internal/config"
)

// driver is the suffix that SQLAlchemy adds to the scheme, as in postgresql+psycopg://.
var driver = regexp.MustCompile(`^([a-z0-9]+)\+[a-z0-9]+(://)`)

// target refuses an address outside of the allowed hosts. Messages show the host and never
// the rest of the address.
func target(r config.Target) error {
	address, err := config.Env(r.Env)
	if err != nil {
		return err
	}
	hosts, err := hostsOf(driver.ReplaceAllString(address, "$1$2"))
	if err != nil {
		return fmt.Errorf("%s: %w", r.Env, err)
	}
	for _, host := range hosts {
		if strings.HasPrefix(host, "/") && slices.Contains(r.Hosts, "localhost") {
			continue // A Unix socket never leaves the machine.
		}
		if !slices.Contains(r.Hosts, strings.ToLower(host)) {
			return fmt.Errorf("%s points to %s. Only %s may be used here", r.Env, host, strings.Join(r.Hosts, ", "))
		}
	}
	return nil
}

// hostsOf lists every host that the address may reach. For Postgres it asks the driver,
// because the parameters of the address can replace the host that comes before them.
func hostsOf(address string) ([]string, error) {
	if !strings.HasPrefix(address, "postgres") && strings.Contains(address, "://") {
		u, err := url.Parse(address)
		if err != nil || u.Hostname() == "" {
			return nil, errors.New("cannot read the host of the address")
		}
		return []string{u.Hostname()}, nil
	}
	c, err := pgx.ParseConfig(address)
	if err != nil {
		return nil, errors.New("cannot read the host of the address")
	}
	if _, ok := c.RuntimeParams["hostaddr"]; ok {
		return nil, errors.New("the address uses hostaddr, which replaces the host in some programs")
	}
	hosts := []string{c.Host}
	for _, f := range c.Fallbacks {
		hosts = append(hosts, f.Host)
	}
	return hosts, nil
}
