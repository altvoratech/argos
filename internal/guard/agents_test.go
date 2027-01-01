package guard

import (
	"encoding/json"
	"testing"
)

func TestAgentRegistry(t *testing.T) {
	agents := Agents()
	if len(agents) == 0 {
		t.Fatal("expected registered agents")
	}
	seen := make(map[string]bool, len(agents))
	for _, spec := range agents {
		if spec.ID == "" || spec.Name == "" || spec.CLI == "" {
			t.Fatalf("incomplete agent spec: %+v", spec)
		}
		if seen[spec.ID] {
			t.Fatalf("duplicate agent id %q", spec.ID)
		}
		seen[spec.ID] = true
		got, ok := LookupAgent(spec.ID)
		if !ok || got.ID != spec.ID {
			t.Fatalf("LookupAgent(%q) failed: %+v, %v", spec.ID, got, ok)
		}
		if ConnectionFile(spec.ID, false) != spec.File(false) {
			t.Fatalf("project ConnectionFile(%q) mismatch", spec.ID)
		}
		if ConnectionFile(spec.ID, true) != spec.File(true) {
			t.Fatalf("user ConnectionFile(%q) mismatch", spec.ID)
		}
	}
	if _, ok := LookupAgent("unknown"); ok {
		t.Fatal("expected unknown agent lookup to fail")
	}
	if ConnectionFile("unknown", false) != "" {
		t.Fatal("expected empty ConnectionFile for unknown agent")
	}
	// Mutating the slice returned by Agents must not change the registry.
	agents[0].ID = "mutated"
	if Agents()[0].ID == "mutated" {
		t.Fatal("Agents() must return a defensive copy")
	}
}

func TestInstallationTemplateCompatibility(t *testing.T) {
	// Legacy records without template must continue to decode cleanly.
	var legacy installation
	if err := json.Unmarshal([]byte(`{"launcher":"\"/usr/local/bin/argos\""}`), &legacy); err != nil {
		t.Fatalf("failed to unmarshal legacy installation: %v", err)
	}
	if legacy.Template != "" {
		t.Fatalf("expected empty template on legacy record, got %q", legacy.Template)
	}
	if got := templateDigest("pi", false); len(got) != 12 {
		t.Fatalf("expected 12-char template digest, got %q", got)
	}
	if got := templateDigest("pi", false); got != templateDigest("pi", false) {
		t.Fatal("expected deterministic template digest")
	}
}
