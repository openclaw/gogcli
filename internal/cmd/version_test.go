package cmd

import (
	"bytes"
	"io"
	"runtime/debug"
	"testing"
)

func setTestVersion(t *testing.T, v, revision, built string) {
	t.Helper()
	savedVersion, savedCommit, savedDate := version, commit, date
	t.Cleanup(func() { version, commit, date = savedVersion, savedCommit, savedDate })
	version, commit, date = v, revision, built
}

func TestVersionStringVariants(t *testing.T) {
	for _, tc := range []struct{ name, revision, built, want string }{
		{"bare", "", "", "v1"},
		{"revision", "abc", "", "v1 (abc)"},
		{"date", "", "2025-01-01", "v1 (2025-01-01)"},
		{"both", "abc", "2025-01-01", "v1 (abc 2025-01-01)"},
		{"whitespace", " abc ", " 2025-01-01 ", "v1 (abc 2025-01-01)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setTestVersion(t, "v1", tc.revision, tc.built)
			if got := VersionString(); got != tc.want {
				t.Errorf("VersionString()=%q, want %q", got, tc.want)
			}
			var out bytes.Buffer
			if err := (&VersionCmd{}).Run(newCmdRuntimeOutputContext(t, &out, io.Discard)); err != nil {
				t.Fatal(err)
			}
			if got := out.String(); got != tc.want+"\n" {
				t.Errorf("version output = %q, want %q", got, tc.want+"\n")
			}
		})
	}
}

func TestVersionPrecedence(t *testing.T) {
	savedInfo, savedEmbedded := readBuildInfo, embeddedVersion
	t.Cleanup(func() { readBuildInfo, embeddedVersion = savedInfo, savedEmbedded })
	for _, tc := range []struct{ name, injected, module, embedded, want string }{
		{"module", sentinelDev, "v1.2.3", "v0.17.0-dev", "v1.2.3"},
		{"injected", "v9.9.9", "v1.2.3", "", "v9.9.9"},
		{"embedded", sentinelDev, "(devel)", "v0.17.0-dev\n", "v0.17.0-dev"},
		{"injected dev", "v0.18.0-dev", "(devel)", "v0.17.0-dev\n", "v0.18.0-dev"},
		{"no build info", sentinelDev, "", "", sentinelDev},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setTestVersion(t, tc.injected, "", "")
			embeddedVersion = tc.embedded
			readBuildInfo = func() (*debug.BuildInfo, bool) {
				if tc.module == "" {
					return nil, false
				}
				return &debug.BuildInfo{Main: debug.Module{Version: tc.module}}, true
			}
			if got := VersionString(); got != tc.want {
				t.Fatalf("VersionString()=%q, want %q", got, tc.want)
			}
		})
	}
}
