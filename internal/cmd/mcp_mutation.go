package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/openclaw/gogcli/internal/app"
	"github.com/openclaw/gogcli/internal/googleapi"
)

type mcpMutationReceipt struct {
	Outcome         string   `json:"outcome"`
	KnownSteps      int      `json:"known_steps"`
	AttemptedSteps  int      `json:"attempted_steps"`
	IDs             []string `json:"ids,omitempty"`
	RetrySafe       bool     `json:"retry_safe"`
	AttemptsUnknown bool     `json:"attempts_unknown,omitempty"`
	MetadataOmitted bool     `json:"metadata_omitted"`
	DryRun          bool     `json:"dry_run,omitempty"`
}

type mcpMutationRecorder struct {
	attempt googleapi.SingleMutation
	dryRun  bool
	id      string
}

type mcpMutationKey struct{}

func mcpExecutionContext(recorder *mcpMutationRecorder, flags *RootFlags) context.Context {
	ctx := context.Background()
	if recorder == nil {
		return ctx
	}
	recorder.dryRun = flags.DryRun
	ctx = context.WithValue(ctx, mcpMutationKey{}, recorder)
	ctx = googleapi.WithSingleMutation(ctx, &recorder.attempt)
	return googleapi.WithResponseByteLimit(ctx, 12<<20)
}

func mcpMutationFromContext(ctx context.Context) *mcpMutationRecorder {
	recorder, _ := ctx.Value(mcpMutationKey{}).(*mcpMutationRecorder)
	return recorder
}

func recordMCPMutationID(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("missing mutation ID")
	}
	mcpMutationFromContext(ctx).id = id
	return nil
}

func (r *mcpMutationRecorder) receipt(err error) mcpMutationReceipt {
	receipt := mcpMutationReceipt{DryRun: r.dryRun, Outcome: "not_attempted"}
	attempted, code := r.attempt.Result()
	if !attempted {
		return receipt
	}
	receipt.AttemptedSteps = 1
	// Only definitive rejections are failures. A timeout or cancellation
	// (including a relay's 499) may arrive after the provider committed.
	switch code {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusConflict, http.StatusGone, http.StatusPreconditionFailed, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity, http.StatusTooManyRequests:
		receipt.Outcome = "failed"
	case http.StatusOK, http.StatusCreated, http.StatusNoContent:
		if err != nil || r.dryRun {
			receipt.Outcome = "outcome_unknown"
			return receipt
		}
		receipt.Outcome = "committed"
		receipt.KnownSteps = 1
		if len(r.id) > 256 || strings.ContainsAny(r.id, "\r\n\t <>") {
			receipt.MetadataOmitted = true
		} else if r.id != "" {
			receipt.IDs = []string{r.id}
		}
	default:
		receipt.Outcome = "outcome_unknown"
	}
	return receipt
}

// Keep the normal CLI parser, profile and dry-run checks. Only the receipt
// crosses stdout, even if parsing fails before a service is constructed.
func executeMCPMutation(args []string, runtime *app.Runtime) error {
	runtime = normalizedRuntime(runtime)
	output := runtime.IO.Out
	runtime.IO.Out = io.Discard
	var recorder mcpMutationRecorder
	err := executeCLI(args, runtime, &recorder)
	receipt := recorder.receipt(err)
	if encodeErr := json.NewEncoder(output).Encode(receipt); encodeErr != nil {
		return encodeErr
	}
	if err == nil && receipt.Outcome != "committed" && !(receipt.DryRun && receipt.Outcome == "not_attempted") {
		return errors.New("unconfirmed mutation")
	}
	return err
}

func (rt *mcpToolRuntime) runMutation(ctx context.Context, tool mcpToolSpec, req mcp.CallToolRequest) *mcp.CallToolResult {
	if tool.Service == "calendar" && !tool.CanNotify {
		mode, err := mcpCalendarNotificationMode(req)
		if err != nil || mode != "none" {
			return mcpBoundedError(tool, "notifications_denied", rt.budget)
		}
	}
	command, err := tool.BuildArgs(req)
	if err != nil {
		return mcpBoundedError(tool, "invalid_input", rt.budget)
	}
	args := append([]string{"--mcp-mutation"}, mcpParentRootArgs(&rt.flags)...)
	args = append(args, mcpParentSafetyArgs(&rt.flags)...)
	if tool.Capability == mcpCapabilityCalendarDelete || tool.Capability == mcpCapabilityGmailSettingsDelete {
		if !rt.flags.Force {
			return mcpBoundedError(tool, "force_required", rt.budget)
		}
		args = append(args, "--force")
	}
	args = append(args, command...)
	receipt, code := rt.dispatchMutation(ctx, args)
	if receipt.DryRun != rt.flags.DryRun && code == "" {
		code = "dry_run_mismatch"
	}
	result := mcpCommandResult{Tool: tool.Name, Service: tool.Service, Risk: string(tool.Risk), Capability: string(tool.Capability), Stdout: receipt}
	if code != "" {
		result.ExitCode = 1
		result.Stdout = map[string]any{"receipt": receipt, "error": map[string]string{"code": code}}
	}
	output, err := boundedMCPResult(result, rt.budget)
	if err != nil {
		return mcpBoundedError(tool, "response_too_large", rt.budget)
	}
	return output
}

func (rt *mcpToolRuntime) dispatchMutation(ctx context.Context, args []string) (mcpMutationReceipt, string) {
	before := mcpMutationReceipt{Outcome: "not_attempted", DryRun: rt.flags.DryRun}
	if !mcpCommandFits(rt.self, args) {
		return before, "input_too_large"
	}
	child := exec.CommandContext(ctx, rt.self, args...) //nolint:gosec // typed arguments for the running executable
	child.Env = rt.env
	stdout := newMCPLimitedBuffer(mcpMinimumOutputBytes)
	child.Stdout = &stdout
	child.Stderr = io.Discard
	if err := child.Start(); err != nil {
		return before, "launch_failed"
	}
	err := child.Wait()
	var receipt mcpMutationReceipt
	if stdout.truncated || json.Unmarshal(stdout.buf.Bytes(), &receipt) != nil || receipt.Outcome == "" {
		return mcpMutationReceipt{Outcome: "outcome_unknown", AttemptsUnknown: true}, "outcome_unknown"
	}
	if err != nil || receipt.Outcome != "committed" && !(receipt.DryRun && receipt.Outcome == "not_attempted") {
		return receipt, "mutation_failed"
	}
	return receipt, ""
}
