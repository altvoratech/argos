package setup

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const CIPath = ".github/workflows/argos.yml"

//go:embed ci.yml
var workflow []byte

// PlanCI only creates a workflow. Even a file with a familiar name may contain
// project-specific jobs, permissions or triggers that setup must not replace.
func PlanCI(plan *Plan, root string, needsSouei bool) (bool, error) {
	if root != plan.root {
		return false, errors.New("plan the workflow at the project root")
	}
	old, err := plan.ReadLimit(CIPath, 1<<20)
	if err != nil {
		return false, err
	}
	if old != nil && !bytes.Equal(old, workflow) {
		return false, errors.New(CIPath + " already exists and differs; keep it or merge the Argos checks manually")
	}
	if err := checkCITools(plan, needsSouei); err != nil {
		return false, err
	}
	if old != nil {
		return false, nil
	}
	return true, plan.Put(CIPath, workflow)
}

var npmVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)

// The manifest can request a range; npm ci uses the concrete version in the
// lock. Leave full dependency resolution to npm, without running it at setup.
func checkCITools(plan *Plan, needsSouei bool) error {
	names := []string{"@altvoratech/argos"}
	if needsSouei {
		names = append(names, "@altvoratech/souei")
	}
	raw, err := plan.Read("package.json")
	if err != nil {
		return err
	}
	var manifest struct{ DevDependencies map[string]string }
	if raw != nil && json.Unmarshal(raw, &manifest) != nil {
		return errors.New("cannot read devDependencies from package.json")
	}
	for _, name := range names {
		spec := manifest.DevDependencies[name]
		if strings.TrimSpace(spec) == "" || strings.ContainsAny(spec, ":/") {
			return fmt.Errorf("GitHub Actions needs %s as an npm devDependency. Run: npm install --save-dev %s", name, name)
		}
	}

	// npm gives shrinkwrap precedence, even when package-lock.json exists.
	file := "npm-shrinkwrap.json"
	raw, err = plan.Read(file)
	if err != nil {
		return err
	}
	if raw == nil {
		file = "package-lock.json"
		raw, err = plan.Read(file)
		if err != nil {
			return err
		}
	}
	var lock struct {
		LockfileVersion int
		Packages        map[string]struct {
			DevDependencies map[string]string
			Name, Version   string
			Integrity       string
			Link            bool
		}
	}
	if json.Unmarshal(raw, &lock) != nil || lock.LockfileVersion < 2 || lock.LockfileVersion > 3 {
		return fmt.Errorf("GitHub Actions needs a valid npm %s (lockfileVersion 2 or 3). Run: npm install --package-lock-only --ignore-scripts", file)
	}
	for _, name := range names {
		pkg := lock.Packages["node_modules/"+name]
		if lock.Packages[""].DevDependencies[name] != manifest.DevDependencies[name] ||
			pkg.Link || pkg.Name != "" && pkg.Name != name || !npmVersion.MatchString(pkg.Version) || pkg.Integrity == "" {
			return fmt.Errorf("%s must lock the %s devDependency with a version and integrity hash. Run: npm install --save-dev %s", file, name, name)
		}
	}
	return nil
}
