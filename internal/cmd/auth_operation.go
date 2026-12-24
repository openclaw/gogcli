package cmd

import (
	"context"
	"slices"
	"strings"

	"github.com/alecthomas/kong"

	"github.com/openclaw/gogcli/internal/googleapi"
	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

type AuthCheckOperationCmd struct {
	Operation string `arg:"" name:"operation" help:"Command path with dots, e.g. docs.write or sheets.datasource.refresh"`
}

type authOperationSpec struct {
	scopes     []string
	write      bool
	extraScope string
}

func authOperationSpecification(operation string) (authOperationSpec, bool) {
	const scope = "https://www.googleapis.com/auth/"
	readDrive := []string{scope + "drive", scope + "drive.readonly", scope + "drive.metadata", scope + "drive.metadata.readonly", scope + "drive.file"}
	writeDrive := []string{scope + "drive", scope + "drive.file"}
	writeDocs := []string{scope + "documents", scope + "drive", scope + "drive.file"}
	writeSheets := []string{scope + "spreadsheets", scope + "drive", scope + "drive.file"}
	var spec authOperationSpec
	switch operation {
	case "docs.cat":
		spec = authOperationSpec{scopes: append([]string{scope + "documents.readonly", scope + "drive.readonly"}, writeDocs...)}
	case "docs.write":
		spec = authOperationSpec{scopes: writeDocs, write: true}
	case "sheets.get":
		spec = authOperationSpec{scopes: append([]string{scope + "spreadsheets.readonly", scope + "drive.readonly"}, writeSheets...)}
	case "sheets.update":
		spec = authOperationSpec{scopes: writeSheets, write: true}
	case "sheets.datasource.refresh":
		spec = authOperationSpec{scopes: []string{scope + "spreadsheets"}, write: true, extraScope: scope + "bigquery.readonly"}
	case "drive.get":
		spec = authOperationSpec{scopes: readDrive}
	case "drive.upload":
		spec = authOperationSpec{scopes: writeDrive, write: true}
	default:
		return spec, false
	}
	return spec, true
}

func (c *AuthCheckOperationCmd) Run(ctx context.Context, kctx *kong.Context, flags *RootFlags) error {
	node, err := findCommandNode(kctx.Model.Node, splitCommandPath([]string{strings.ReplaceAll(c.Operation, ".", " ")}))
	if err != nil {
		return err
	}
	path := commandNodePath(node)
	operation := strings.Join(path, ".")
	if operation == "upload" {
		operation = "drive.upload"
	}
	spec, ok := authOperationSpecification(operation)
	if !ok {
		return usagef("no check for %q; supported operations are docs.cat, docs.write, sheets.get, sheets.update, sheets.datasource.refresh, drive.get and drive.upload", operation)
	}
	checks := []authDoctorCheck{{Name: "command_rules", Status: "matched", Detail: "Checked command path " + strings.Join(path, ".") + " and --readonly."}}
	if err := checkCommandPathPolicy(flags, path); err != nil {
		checks[0] = authDoctorCheck{Name: "command_rules", Status: "blocked", Detail: err.Error()}
	} else if spec.write && flags.ReadOnly {
		checks[0] = authDoctorCheck{Name: "command_rules", Status: "blocked", Detail: "--readonly blocks writes"}
	}
	recorded := operationRecordedScopes(ctx, flags)
	addScopes := func(name string, alternatives []string) {
		status := "unknown"
		hint := "Select a stored OAuth account with --account or GOG_ACCOUNT. Automatic account discovery is skipped."
		if len(recorded) > 0 {
			hint = ""
			status = "recorded_missing"
			if authOperationHasScope(recorded, alternatives) {
				status = "recorded_present"
			}
		}
		checks = append(checks, authDoctorCheck{Name: name, Status: status, Detail: "Any of " + strings.Join(alternatives, ", "), Hint: hint})
	}
	addScopes("recorded_scopes", spec.scopes)
	if spec.extraScope != "" {
		addScopes("extra_scope", []string{spec.extraScope})
	}
	checks = append(checks, authDoctorCheck{Name: "execution", Status: "not_checked", Detail: "Offline only. No operation ran. Token validity, flags, resource access, enabled APIs and IAM were not tested."})
	return writeAuthOperationResult(ctx, operation, checks)
}

func operationRecordedScopes(ctx context.Context, flags *RootFlags) []string {
	if hasDirectAccessToken(flags) || isADCAuthMode(flags) || googleapi.APIBaseURLEnabled(ctx) {
		return nil
	}
	account, selected, err := configuredAccount(flags)
	if err != nil || !selected {
		return nil
	}
	accounts, err := commandServiceAccountStore(ctx)
	if err != nil {
		return nil
	}
	if _, found, lookupErr := accounts.Existing(normalizeEmail(account), false); lookupErr != nil || found {
		return nil
	}
	client, err := resolveClientForEmail(ctx, account, flags)
	if err != nil {
		return nil
	}
	store, err := openAuthSecretsStore(ctx)
	if err != nil {
		return nil
	}
	token, err := readTokenWithoutMigration(store, client, account)
	if err != nil {
		return nil
	}
	return token.Scopes
}

func authOperationHasScope(recorded, alternatives []string) bool {
	return slices.ContainsFunc(alternatives, func(scope string) bool { return slices.Contains(recorded, scope) })
}

func checkCommandPathPolicy(flags *RootFlags, path []string) error {
	profile, err := loadBakedSafetyProfile()
	if err != nil {
		return err
	}
	if !profile.allowsCommandPath(path) {
		return profile.commandPathError(path)
	}
	if err := checkEnabledPath(path, flags.EnableCommands, flags.EnableCommandsExact); err != nil {
		return err
	}
	return checkDisabledPath(path, flags.DisableCommands)
}

func writeAuthOperationResult(ctx context.Context, operation string, checks []authDoctorCheck) error {
	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{"operation": operation, "checks": checks})
	}
	for _, check := range checks {
		ui.FromContext(ctx).Out().Linef("%s\t%s\t%s\t%s", check.Name, check.Status, check.Detail, check.Hint)
	}
	return nil
}
