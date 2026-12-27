package policy

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
)

// Review the local state, never contacting the remote. The upstream is a
// comparison point, not necessarily the destination specified by the command.
func (i *inspection) reviewGit(cwd, sub, reason string, rest, action []string) error {
	// Preserve the original refusal key for force pushes, even after an upgrade.
	original := action
	i.readOnly("This records or publishes changes.", "git "+sub)
	root, err := GitRoot(cwd)
	if err != nil {
		return err
	}
	detail := "git " + sub + " · " + cwd
	if root != "" {
		status, err := i.git(root, "status", "--porcelain=v2", "--branch", "-z", "--no-renames", "--untracked-files=no", "--ignore-submodules=dirty")
		if err != nil {
			return err
		}
		var branch, head, upstream, counts string
		staged := 0
		index := sha256.New()
		for row := range bytes.SplitSeq(status, []byte{0}) {
			if bytes.HasPrefix(row, []byte("# branch.")) {
				key, value, _ := strings.Cut(string(row[9:]), " ")
				switch key {
				case "head":
					branch = value
				case "oid":
					head = value
				case "upstream":
					upstream = value
				case "ab":
					counts = value
				}
			} else if sub == "commit" && len(row) > 2 && row[2] != '.' {
				staged++
				index.Write(row)
				index.Write([]byte{0})
			}
		}
		detail += fmt.Sprintf(" · %s @ %.12s", branch, head)
		action = append(action, branch, head)
		if sub == "commit" {
			detail += fmt.Sprintf(" · staged: %d", staged)
			action = append(action, fmt.Sprintf("%x", index.Sum(nil)))
		} else if upstream != "" {
			detail += " · upstream: " + upstream + " " + counts
		}
	}
	if sub == "commit" {
		i.add(Ask, "git-commit", reason, detail, action...)
	} else if flag(rest, "f", "--force") || slices.ContainsFunc(rest, func(a string) bool { return strings.HasPrefix(a, "+") }) {
		i.add(Deny, "force-push", "This can erase the commits of others. Use --force-with-lease.", detail, original...)
	} else {
		i.add(Ask, "git-push", "This publishes commits.", detail, action...)
	}
	return nil
}
