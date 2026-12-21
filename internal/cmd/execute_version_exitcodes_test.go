package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestExecute_VersionFlag(t *testing.T) {
	setTestVersion(t, "1.2.3", "abc123", "")
	if out := captureCLIStdout(t, "--version"); !strings.Contains(out, "1.2.3 (abc123)") {
		t.Fatalf("unexpected version output %q", out)
	}
}

func TestExecute_VersionCommand_JSON(t *testing.T) {
	setTestVersion(t, "1.2.3", "abc123", "2025-12-26T00:00:00Z")
	out := captureCLIStdout(t, "--json", "version")
	var parsed map[string]string
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("json parse: %v\nout=%q", err, out)
	}
	if parsed["version"] != "1.2.3" || parsed["commit"] != "abc123" || parsed["date"] != "2025-12-26T00:00:00Z" {
		t.Fatalf("unexpected json: %#v", parsed)
	}
}

func TestExecute_ExitCodes(t *testing.T) {
	for _, args := range [][]string{{"--nope"}, {"drive", "get"}} {
		if err := Execute(args); ExitCode(err) != 2 {
			t.Errorf("Execute(%q) = %v, want usage exit", args, err)
		}
	}
}
