package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/alecthomas/kong"

	"github.com/openclaw/gogcli/internal/config"
	"github.com/openclaw/gogcli/internal/secrets"
)

func argumentFlagNames(flag *kong.Flag) []string {
	names := []string{"--" + flag.Name}
	for _, alias := range flag.Aliases {
		if len(alias) == 1 {
			names = append(names, "-"+alias)
		} else {
			names = append(names, "--"+alias)
		}
	}
	if flag.Short != 0 {
		names = append(names, "-"+string(flag.Short))
	}
	if negated := negatedFlagName(flag); negated != "" {
		names = append(names, negated)
	}
	return names
}

func TestArgumentRegistry(t *testing.T) {
	root := desirePathModel(t).Node
	var nodes, flags, values, targets, cases int
	check := func(node *kong.Node, args []string, help, reject bool) []string {
		t.Helper()
		cases++
		got := scanArguments(root, args)
		if got.help != help || got.node != node || (got.err != nil) != reject {
			t.Fatalf("%q: node=%s help=%t err=%v, want %s help=%t reject=%t", args, got.node.Path(), got.help, got.err, node.Path(), help, reject)
		}
		if !help && reject && ExitCode(got.err) != 2 {
			t.Fatalf("%q: expected usage error, got %v", args, got.err)
		}
		return got.args
	}
	var walk func(*kong.Node)
	walk = func(node *kong.Node) {
		nodes++
		path := commandNodePath(node)
		allowed := emptyFlagValues[strings.Join(path, " ")]
		command := slices.Clone(path)
		for _, arg := range node.Positional {
			if arg.Required {
				command = append(command, "fixture")
			}
		}
		reserved := []string{"--unknown-flag"}
		for parent := node; parent != nil; parent = parent.Parent {
			for _, flag := range parent.Flags {
				reserved = append(reserved, argumentFlagNames(flag)...)
			}
		}
		for _, flag := range node.Flags {
			flags++
			takesValue := !flag.IsBool() && !flag.IsCounter()
			if takesValue {
				values++
			}
			for _, name := range argumentFlagNames(flag) {
				prefix := append(slices.Clone(command), name)
				for _, help := range []string{"--help", "-h"} {
					check(node, append(prefix, help), true, false)
					check(node, append(slices.Clone(command), name+"=", help), true, false)
				}
				if !takesValue {
					continue
				}
				check(node, prefix, false, true)
				for _, next := range reserved {
					if next != "--help" && next != "-h" {
						check(node, append(prefix, next), false, true)
					}
					check(node, append(prefix, next+"=value"), false, true)
				}
				for _, value := range []string{"-1.5", "-1001234567", "- first item"} {
					args := append(slices.Clone(prefix), value)
					got := check(node, args, false, false)
					want := name + value
					if strings.HasPrefix(name, "--") {
						want = name + "=" + value
					}
					if len(got) != len(prefix) || got[len(got)-1] != want {
						t.Fatalf("%q: lost value, got %q", args, got)
					}
				}
				if !strings.HasPrefix(name, "--") {
					check(node, append(slices.Clone(command), name+"--json"), false, true)
				} else {
					check(node, append(slices.Clone(command), name+"=--help"), false, false)
				}
				for _, blank := range []string{"", " \t\u2003"} {
					reject := !slices.Contains(allowed, flag.Name)
					check(node, append(prefix, blank), false, reject)
					check(node, append(slices.Clone(command), name+"="+blank), false, reject)
				}
			}
		}
		for _, arg := range node.Positional {
			targets++
			if arg.Required && !arg.HasDefault {
				check(node, path, false, true)
			}
			for _, blank := range []string{"", " \t"} {
				check(node, append(slices.Clone(path), blank), false, node.Name != "__complete")
				check(node, append(slices.Clone(path), "--", blank), false, node.Name != "__complete")
			}
			path = append(path, "fixture")
			check(node, append(slices.Clone(path), "--help"), true, false)
		}
		for _, child := range node.Children {
			walk(child)
		}
	}
	walk(root)
	for path, names := range emptyFlagValues {
		node := scanArguments(root, strings.Fields(path)).node
		for _, name := range names {
			if strings.Join(commandNodePath(node), " ") != path || !nodeHasLocalFlag(node, name) {
				t.Errorf("stale empty value exception: %s --%s", path, name)
			}
		}
	}
	t.Logf("%d nodes, %d flag declarations (%d value flags), %d positionals, %d cases", nodes, flags, values, targets, cases)
}

func TestArgumentSafetyBeforeDispatch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GOG_HOME", home)
	t.Setenv("GOG_CONFIG_DIR", "")
	t.Setenv("GOG_ACCOUNT", "")
	t.Setenv("GOG_ACCESS_TOKEN", "")
	t.Setenv("GOG_AUTH_MODE", "")
	configFile := filepath.Join(home, "config", "config.json")
	if err := os.Mkdir(filepath.Dir(configFile), 0o700); err != nil {
		t.Fatal(err)
	}
	const sentinel = `{"timezone":"Europe/Vienna"}`
	if err := os.WriteFile(configFile, []byte(sentinel), 0o600); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		_, _ = io.WriteString(w, "{}")
	}))
	defer server.Close()
	t.Setenv("GOG_GOOGLE_API_BASE_URL", server.URL)
	store := newMemSecretsStore()
	if err := store.SetDefaultAccount(config.DefaultClientName, "default@example.invalid"); err != nil {
		t.Fatal(err)
	}
	runtime := newDefaultRuntime()
	runtime.Auth.OpenSecretsStore = func() (secrets.Store, error) {
		t.Error("attempted account lookup")
		return store, nil
	}
	for _, tc := range []struct {
		want string
		args []string
	}{
		{"--account", []string{"--account", "", "drive", "delete", "fixture", "--permanent", "--force"}},
		{"--acct", []string{"drive", "delete", "fixture", "--acct= ", "--permanent", "--force"}},
		{"-a", []string{"-ja", "", "drive", "delete", "fixture", "--permanent", "--force"}},
		{"--account=VALUE", []string{"-a--json", "version"}},
		{"--account=VALUE", []string{"-ja--help", "version"}},
		{"--home", []string{"--home", "", "config", "set", "timezone", "UTC"}},
		{"--home", []string{"--home=", "config", "set", "timezone", "UTC"}},
		{"--parent", []string{"drive", "ls", "--parent", ""}},
		{"--account", []string{"drive", "ls", "--parent=", "--account", " "}},
		{"--fields", []string{"gmail", "search", "needle", "--fields="}},
		{"--parent", []string{"drive", "mkdir", "fixture", "--parent", ""}},
		{"--drive", []string{"drive", "search", "test", "--drive", "", "--parent", "  "}},
		{"--parent", []string{"drive", "search", "test", "--parent", "  "}},
		{"--page", []string{"gmail", "search", "needle", "--page", "", "--from-contact", ""}},
		{"--from-contact", []string{"gmail", "search", "needle", "--from-contact="}},
		{"fileId", []string{"drive", "delete", "--permanent", "--force", "--", " "}},
		{"<presentationId>", []string{"slides", "add-slide", "--notes-file", "missing.txt"}},
		{"--account", []string{"docs", "create", "fixture", "--file", "missing.md", "--account="}},
		{"--parent", []string{"drive", "ls", "--parent=", "--parent", "valid"}},
		{"--content=VALUE", []string{"docs", "cell-update", "doc1", "--content", "--jsn"}},
		{"--parent", []string{"drive", "ls", "--parent", "--no-all-drives"}},
		{"--parent", []string{"drive", "ls", "--parent", "--jsn=1"}},
		{"--parent", []string{"drive", "ls", "--parent", "-a=other"}},
		{"--title", []string{"forms", "add-question", "fixture", "--title", "-o"}},
		{"--account", []string{"forms", "add-question", "fixture", "--account", "-o", "First"}},
		{"--parent", []string{"drive", "ls", "--parent", "--", "--help"}},
	} {
		result := executeWithTestRuntime(t, tc.args, runtime)
		if ExitCode(result.err) != 2 || !strings.Contains(result.stderr, tc.want) {
			t.Errorf("%q: want usage mentioning %q, got %v (%s)", tc.args, tc.want, result.err, result.stderr)
		}
	}
	if data, err := os.ReadFile(configFile); err != nil || string(data) != sentinel || requests.Load() != 0 {
		t.Fatalf("config or remote changed: err=%v requests=%d", err, requests.Load())
	}
}

func TestArgumentHelpWins(t *testing.T) {
	t.Setenv("GOG_HOME", t.TempDir())
	for _, tc := range []struct {
		want string
		args []string
	}{
		{"drive (drv) delete", []string{"--account", "--help", "drive", "delete", "fixture", "--force"}},
		{"drive (drv) delete", []string{"help", "drive", "delete", "--", "fixture"}},
		{"drive (drv) ls", []string{"--help", "drv", "ls", "--parent", ""}},
		{"drive (drv) ls", []string{"drive", "ls", "--parent", "-h"}},
		{"drive (drv) ls", []string{"--color", "never", "help", "drive", "ls"}},
		{"gmail (mail,email) thread (threads,read) get", []string{"gmail", "thread", "id", "-h"}},
		{"config", []string{"config", "--home", "relative", "--help"}},
		{"drafts (draft) update", []string{"gmail", "--help", "drafts", "update", "fixture", "--unknown"}},
		{"add-slide", []string{"slides", "add-slide", "fixture", "missing.png", "--help"}},
		{"<command>", []string{"--version", "--home=", "-h"}},
	} {
		got := executeWithTestRuntime(t, tc.args, nil)
		if got.err != nil || !strings.HasPrefix(got.stdout, "Usage: gog ") || !strings.Contains(strings.SplitN(got.stdout, "\n", 2)[0], tc.want) {
			t.Errorf("%q: err=%v, got %.120s", tc.args, got.err, got.stdout)
		}
	}
	for _, args := range [][]string{
		{"--account", "help", "version"},
		{"--dry-run", "drive", "delete", "--", "--help"},
		{"--dry-run", "drive", "ls", "--parent=--help", "--max=0"},
	} {
		got := executeWithTestRuntime(t, args, nil)
		if strings.Contains(got.stdout, "Usage:") {
			t.Errorf("literal treated as help: %q", args)
		}
	}
}

func TestArgumentDashValues(t *testing.T) {
	t.Setenv("GOG_HOME", t.TempDir())
	for _, value := range []string{"-33.8", "-1001234567", "- first item", "-foo bar", "-5d", "-o", "--two words", "- first\n- second"} {
		got := executeWithTestRuntime(t, []string{"--json", "--dry-run", "drive", "mkdir", "folder", "--parent", value}, nil)
		var result struct {
			Request struct{ Parent string }
		}
		if got.err != nil || json.Unmarshal([]byte(got.stdout), &result) != nil || result.Request.Parent != value {
			t.Errorf("parent %q: %v, output: %s", value, got.err, got.stdout)
		}
	}
}
