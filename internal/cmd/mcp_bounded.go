package cmd

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os/exec"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/openclaw/gogcli/internal/googleapi"
)

const mcpProviderLimitExit = 65

var (
	errMCPOutputBudget = errors.New("MCP output budget exceeded")
	errMCPCommandSize  = errors.New("MCP command line too long")
)

func (rt *mcpToolRuntime) runBoundedRead(ctx context.Context, tool mcpToolSpec, command []string) (mcpCommandResult, error) {
	result := mcpCommandResult{Tool: tool.Name, Service: tool.Service, Risk: string(tool.Risk)}
	args := append(mcpParentRootArgs(&rt.flags), mcpParentSafetyArgs(&rt.flags)...)
	args = append(args, "--mcp-bounded-read")
	args = append(args, command...)
	limit := rt.budget
	if tool.Name == "gmail_search_threads" {
		limit = mcpMaximumOutputBytes
	}
	stdout := newMCPLimitedBuffer(limit)
	if tool.Name == "calendar_search_events" {
		if err := rt.runCalendarSearch(ctx, args, &stdout); err != nil {
			return result, err
		}
	} else {
		if !mcpCommandFits(rt.self, args) {
			return result, errMCPCommandSize
		}
		child := exec.CommandContext(ctx, rt.self, args...) //nolint:gosec // fixed command and typed inputs
		child.Env = rt.env

		child.Stdout = &stdout
		child.Stderr = io.Discard
		if err := child.Run(); err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) && exit.ExitCode() == mcpProviderLimitExit {
				return result, googleapi.ErrResponseTooLarge
			}
			if stdout.truncated {
				return result, errMCPOutputBudget
			}
			var partial struct {
				Incomplete bool `json:"incomplete"`
			}
			if tool.Name != "calendar_freebusy" || exit == nil || exit.ExitCode() != 1 || json.Unmarshal(stdout.buf.Bytes(), &partial) != nil || !partial.Incomplete {
				return result, err
			}
			result.ExitCode = exit.ExitCode()
		}
	}
	if stdout.truncated {
		return result, errMCPOutputBudget
	}
	if !json.Valid(stdout.buf.Bytes()) {
		return result, errors.New("invalid provider result")
	}
	result.Stdout = parseMCPStdout(stdout.String())
	return result, nil
}

func mcpReadErrorCode(err error) string {
	switch {
	case errors.Is(err, googleapi.ErrResponseTooLarge):
		return "provider_response_too_large"
	case errors.Is(err, errMCPCommandSize):
		return "input_too_large"
	case errors.Is(err, errMCPOutputBudget):
		return "response_too_large"
	default:
		return "provider_error"
	}
}

func (rt *mcpToolRuntime) runTyped(ctx context.Context, tool mcpToolSpec, req mcp.CallToolRequest) *mcp.CallToolResult {
	if token, ok := req.GetArguments()["page"].(string); ok && token != "" {
		payload, _, found := strings.Cut(token, ".")
		if !found || len(token) > 4160 || !hmac.Equal([]byte(token), []byte(rt.signCursor(tool.Name, payload))) {
			return mcpBoundedError(tool, "invalid_cursor", rt.budget)
		}
		fields := maps.Clone(req.GetArguments())
		fields["page"] = payload
		req.Params.Arguments = fields
	}
	args, err := tool.BuildArgs(req)
	if err != nil {
		return mcpBoundedError(tool, "invalid_input", rt.budget)
	}
	result, err := rt.runChild(ctx, tool, args)
	if err != nil {
		return mcpBoundedError(tool, mcpReadErrorCode(err), rt.budget)
	}
	if payload, ok := result.Stdout.(map[string]any); ok {
		if token, ok := payload["nextPageToken"].(string); ok && token != "" {
			payload["nextPageToken"] = rt.signCursor(tool.Name, token)
		}
	}
	output, err := boundedMCPResult(result, rt.budget)
	if err != nil {
		return mcpBoundedError(tool, "response_too_large", rt.budget)
	}
	return output
}
