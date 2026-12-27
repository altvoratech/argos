package policy

import (
	"path/filepath"
	"regexp"
	"strings"
)

// Names that are never a model of a file: keys, credentials and the folders of access.
var secretName = regexp.MustCompile(`(?i)(?:^|/)(?:\.?credentials(?:\.json)?|auth\.json|\.(?:npmrc|netrc|pgpass|git-credentials)|id_(?:rsa|dsa|ecdsa|ed25519)|[^/]+\.(?:pem|key|p12|pfx))$|(?:^|/)\.(?:ssh|aws|gnupg|kube)(?:/|$)`)

// secretPath accepts .env and .env.anything, except for the models of them.
func secretPath(path string) bool {
	path = filepath.ToSlash(path)
	name := strings.ToLower(path[strings.LastIndex(path, "/")+1:])
	switch {
	case name == ".env", name == ".envrc", strings.HasSuffix(name, ".argos-backup"):
		return true
	case strings.HasPrefix(name, ".env."):
		return !envTemplate.MatchString(name)
	}
	return secretName.MatchString(path)
}
