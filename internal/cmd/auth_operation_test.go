package cmd

import (
	"bytes"
	"io"
	"strings"
	"testing"

	"github.com/openclaw/gogcli/internal/app"
	"github.com/openclaw/gogcli/internal/secrets"
)

func TestAuthOperationPolicyAndScopeAlternatives(t *testing.T) {
	for _, test := range []struct {
		flags   RootFlags
		allowed bool
	}{
		{RootFlags{}, true},
		{RootFlags{EnableCommands: "sheets"}, true},
		{RootFlags{EnableCommandsExact: "sheets.update"}, true},
		{RootFlags{EnableCommands: "auth"}, false},
		{RootFlags{EnableCommands: "*", DisableCommands: "sheets.update"}, false},
	} {
		if (checkCommandPathPolicy(&test.flags, []string{"sheets", "update"}) == nil) != test.allowed {
			t.Fatalf("%+v", test)
		}
	}
	spec, ok := authOperationSpecification("sheets.datasource.refresh")
	if !ok || !spec.write || !strings.HasSuffix(spec.extraScope, "bigquery.readonly") {
		t.Fatalf("%+v", spec)
	}
	if !authOperationHasScope([]string{"https://www.googleapis.com/auth/spreadsheets"}, spec.scopes) || authOperationHasScope([]string{"https://www.googleapis.com/auth/drive"}, spec.scopes) || authOperationHasScope([]string{"https://www.googleapis.com/auth/spreadsheets.readonly"}, spec.scopes) {
		t.Fatal("invalid write-scope alternatives")
	}
}

func TestAuthOperationRecordedScopesAndDirectTokens(t *testing.T) {
	setTestConfigHome(t)
	for _, direct := range []bool{false, true} {
		var out bytes.Buffer
		ctx := newCmdRuntimeJSONOutputContext(t, &out, io.Discard)
		runtime, _ := app.FromContext(ctx)
		store := &noMigrateExportStore{memStore: newMemStore()}
		if err := store.SetToken("default", "test@example.com", secrets.Token{Scopes: []string{"https://www.googleapis.com/auth/spreadsheets"}, RefreshToken: "fixture-secret-must-not-appear"}); err != nil {
			t.Fatal(err)
		}
		runtime.Auth.OpenSecretsStore = func() (secrets.Store, error) {
			if direct {
				t.Fatal("direct-token diagnostics must not open the keyring")
			}
			return store, nil
		}
		parser, _, err := newParserWithWriters("test", &out, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		kctx, err := parser.Parse([]string{"auth", "check-operation", "sheets.update"})
		if err != nil {
			t.Fatal(err)
		}
		flags := &RootFlags{Account: "test@example.com", Client: "default"}
		if direct {
			flags.AccessToken = "fixture-direct-token"
		}
		if err := (&AuthCheckOperationCmd{Operation: "sheets.update"}).Run(ctx, kctx, flags); err != nil {
			t.Fatal(err)
		}
		if store.getTokenCalls != 0 || (!direct && store.noMigrateCalls != 1) {
			t.Fatalf("read calls=%d migrating calls=%d", store.noMigrateCalls, store.getTokenCalls)
		}
		if strings.Contains(out.String(), "fixture-") {
			t.Fatal("diagnostic leaked a token")
		}
		if strings.Contains(out.String(), "recorded_present") == direct {
			t.Fatalf("incorrect token metadata: %s", &out)
		}
		if !strings.Contains(out.String(), `"name": "execution"`) || !strings.Contains(out.String(), `"not_checked"`) {
			t.Fatal(out.String())
		}
	}
}

func TestAuthOperationDriveReadonlyForReadsOnly(t *testing.T) {
	for _, op := range []string{"docs.cat", "sheets.get", "docs.write", "sheets.update", "sheets.datasource.refresh"} {
		spec, ok := authOperationSpecification(op)
		if !ok || authOperationHasScope([]string{"https://www.googleapis.com/auth/drive.readonly"}, spec.scopes) == spec.write {
			t.Errorf("incorrect read-only grant for %s", op)
		}
	}
}

func TestAuthOperationLocalOnly(t *testing.T) {
	setTestConfigHome(t)
	for _, tc := range []struct{ op, flag, want string }{
		{"sheets.read", "--readonly", "sheets.get"},
		{"sheets.update", "--readonly", "blocked"},
		{"docs.write", "--disable-commands=docs", "blocked"},
		{"drive.get", "--enable-commands-exact=auth.check-operation", "blocked"},
		{"sheets.datasource.refresh", "--dry-run", "bigquery.readonly"},
		{"gmail.send", "--gmail-no-send", "no check"},
	} {
		t.Run(tc.op, func(t *testing.T) {
			result := executeWithTestRuntime(t, []string{"--json", "--no-input", "--account=test@example.invalid", "--access-token=synthetic", tc.flag, "auth", "check-operation", tc.op}, nil)
			if tc.op == "gmail.send" {
				if result.err == nil || ExitCode(result.err) != 2 || !strings.Contains(result.err.Error(), tc.want) {
					t.Fatal(result.err)
				}
				return
			}
			if result.err != nil || !strings.Contains(result.stdout, tc.want) || !strings.Contains(result.stdout, "not_checked") || strings.Contains(result.stdout, "synthetic") || !strings.Contains(result.stdout, "unknown") {
				t.Fatalf("%v %s", result.err, result.stdout)
			}
		})
	}
}

func TestAuthOperationDoesNotInferFromStoredTokens(t *testing.T) {
	setTestConfigHome(t)
	t.Setenv("GOG_ACCOUNT", "")
	t.Setenv("GOG_AUTH_MODE", "")
	t.Setenv("GOG_ACCESS_TOKEN", "")
	t.Setenv("GOG_GOOGLE_API_BASE_URL", "")
	for _, args := range [][]string{nil, {"--account=auto"}} {
		opened := false
		rt := &app.Runtime{}
		rt.Auth.OpenSecretsStore = func() (secrets.Store, error) {
			opened = true
			return newMemStore(), nil
		}
		result := executeWithTestRuntime(t, append([]string{"--json", "--no-input", "auth", "check-operation", "docs.write"}, args...), rt)
		if result.err != nil || opened || !strings.Contains(result.stdout, "unknown") {
			t.Fatalf("args %v: opened=%t err=%v", args, opened, result.err)
		}
	}
}
