package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

type McpCmd struct {
	supplied                 func(string) bool
	AllowCalendarNotify      bool     `name:"allow-calendar-notify" help:"Permit guest notifications and RSVP on explicitly selected Calendar tools"`
	AllowCalendarDelete      bool     `name:"allow-calendar-delete" help:"Permit calendar_cancel_event with --force and explicit tool selection"`
	AllowGmailSettingsDelete bool     `name:"allow-gmail-settings-delete" help:"Permit explicitly selected label or filter deletion with --force"`
	AllowTool                []string `name:"allow-tool" aliases:"tool" sep:"none" help:"Tool or service allowlist (default: standard reads, name additional tools explicitly). Examples: gmail.*,docs_get,sheets"`
	AllowWrite               bool     `name:"allow-write" help:"Expose write tools. Write tools must also match --allow-tool when that flag is set."`
	AllowGmailSend           bool     `name:"allow-gmail-send" help:"Allow Gmail sending in addition to write authorization and tool selection"`
	AllowGmailDelete         bool     `name:"allow-gmail-delete" help:"Allow permanent Gmail deletion in addition to write authorization and tool selection; execution also requires --force"`
	ListTools                bool     `name:"list-tools" help:"Print enabled MCP tools as JSON and exit"`
	TimeoutSeconds           int      `name:"timeout-seconds" help:"Per-tool subprocess timeout" default:"60"`
	MaxOutputBytes           int      `name:"max-output-bytes" help:"Max stdout/stderr bytes captured per tool call" default:"102400"`
}

type mcpToolRisk string

type mcpToolCapability string

const (
	mcpCapabilityCalendarNotify      mcpToolCapability = "calendar_notify"
	mcpCapabilityCalendarDelete      mcpToolCapability = "calendar_delete"
	mcpCapabilityGmailSettingsDelete mcpToolCapability = "gmail_settings_delete"
	mcpRiskRead                      mcpToolRisk       = "read"
	mcpRiskWrite                     mcpToolRisk       = "write"
	mcpCapabilityGmailSend           mcpToolCapability = "gmail_send"
	mcpCapabilityGmailDelete         mcpToolCapability = "gmail_delete"
)

type mcpToolSpec struct {
	Handle                 func(context.Context, mcp.CallToolRequest, *mcpToolRuntime) *mcp.CallToolResult
	CommandPath            []string
	NeedsSnapshot, Bounded bool
	NamedAction, CanNotify bool
	Name                   string
	Service                string
	Risk                   mcpToolRisk
	Capability             mcpToolCapability
	Description            string
	Options                []mcp.ToolOption
	BuildArgs              func(mcp.CallToolRequest) ([]string, error)
}

type mcpCommandResult struct {
	Tool       string `json:"tool"`
	Service    string `json:"service"`
	Risk       string `json:"risk"`
	Capability string `json:"capability,omitempty"`
	ExitCode   int    `json:"exit_code"`
	Stdout     any    `json:"stdout,omitempty"`
	Stderr     string `json:"stderr,omitempty"`
}

func (c *McpCmd) Run(ctx context.Context, flags *RootFlags) error {
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable: %w", err)
	}
	if c.TimeoutSeconds <= 0 {
		return usage("--timeout-seconds must be greater than zero")
	}
	if c.MaxOutputBytes <= 0 {
		return usage("--max-output-bytes must be greater than zero")
	}

	tools, resolvedAccount, err := mcpEnabledToolsForRun(ctx, *c, flags)
	if err != nil {
		return err
	}
	if resolvedAccount != "" && flags != nil {
		flags.Account = resolvedAccount
	}
	if len(tools) == 0 {
		return usage("no MCP tools enabled")
	}
	bounded := slices.ContainsFunc(tools, func(t mcpToolSpec) bool { return t.Bounded })
	if bounded && c.MaxOutputBytes < mcpMinimumOutputBytes {
		return usage("bounded tools require --max-output-bytes of at least 4096")
	}
	if c.ListTools {
		return mcpPrintTools(stdoutWriter(ctx), tools)
	}

	var rt *mcpToolRuntime
	if bounded {
		rt, err = newMCPToolRuntime(ctx, self, c, flags)
		if err != nil {
			return err
		}
		if rt.store != nil {
			defer rt.store.Close()
		}
	}
	artifacts := &mcpArtifactStore{}
	defer artifacts.close()
	for _, tool := range tools {
		if tool.Name == "drive_download" && flags != nil && (flags.ResultsOnly || strings.TrimSpace(flags.Select) != "") {
			return usage("drive_download requires the complete JSON receipt; omit --results-only and --select")
		}
	}
	baseArgs := mcpParentRootArgs(flags)
	safetySuffix := mcpParentSafetyArgs(flags)
	timeout := time.Duration(c.TimeoutSeconds) * time.Second
	maxOutputBytes := c.MaxOutputBytes

	s := newMCPServer()
	for _, spec := range tools {
		tool := spec
		s.AddTool(newMCPTool(tool), func(reqCtx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			if tool.Bounded {
				return rt.runSpecial(reqCtx, tool, req), nil
			}
			childCommandArgs, buildErr := tool.BuildArgs(req)
			if buildErr != nil {
				result := mcp.NewToolResultError(buildErr.Error())
				result.IsError = true
				return result, nil
			}
			return mcpRunGogTool(reqCtx, mcpRunOptions{
				self:           self,
				artifacts:      artifacts,
				tool:           tool,
				baseArgs:       baseArgs,
				commandArgs:    childCommandArgs,
				safetySuffix:   safetySuffix,
				timeout:        timeout,
				maxOutputBytes: maxOutputBytes,
				accessToken:    directAccessToken(flags),
				force:          flags != nil && flags.Force,
			}), nil
		})
	}
	return server.ServeStdio(s)
}

func newMCPServer() *server.MCPServer {
	return server.NewMCPServer(
		"gog",
		VersionString(),
		server.WithToolCapabilities(false),
		server.WithInputSchemaValidation(),
	)
}

func newMCPTool(tool mcpToolSpec) mcp.Tool {
	opts := append([]mcp.ToolOption{
		mcp.WithDescription(tool.Description),
		mcp.WithReadOnlyHintAnnotation(tool.Risk == mcpRiskRead),
		mcp.WithDestructiveHintAnnotation(tool.Risk == mcpRiskWrite),
		mcp.WithIdempotentHintAnnotation(tool.Risk == mcpRiskRead),
		mcp.WithOpenWorldHintAnnotation(true),
		mcp.WithSchemaAdditionalProperties(false),
	}, tool.Options...)
	return mcp.NewTool(tool.Name, opts...)
}

type mcpRunOptions struct {
	artifacts      *mcpArtifactStore
	self           string
	tool           mcpToolSpec
	baseArgs       []string
	commandArgs    []string
	safetySuffix   []string
	timeout        time.Duration
	maxOutputBytes int
	accessToken    string
	force          bool
}

func mcpRunGogTool(reqCtx context.Context, opts mcpRunOptions) *mcp.CallToolResult {
	if opts.tool.Name == "drive_download" && opts.artifacts != nil {
		return mcpRunDownloadTool(reqCtx, opts)
	}
	ctx, cancel := context.WithTimeout(reqCtx, opts.timeout)
	defer cancel()

	args := make([]string, 0, len(opts.baseArgs)+len(opts.commandArgs)+len(opts.safetySuffix))
	args = append(args, opts.baseArgs...)
	args = append(args, opts.safetySuffix...)
	// Only the server operator can authorize non-interactive deletion.
	if opts.force && opts.tool.Capability == mcpCapabilityGmailDelete {
		args = append(args, "--force")
	}
	args = append(args, opts.commandArgs...)

	//nolint:gosec // argv comes from typed tool schemas, not model-supplied shell text.
	cmd := exec.CommandContext(ctx, opts.self, args...)
	if strings.TrimSpace(opts.accessToken) != "" {
		cmd.Env = append(os.Environ(), "GOG_ACCESS_TOKEN="+opts.accessToken)
	}
	stdoutBuf := newMCPLimitedBuffer(opts.maxOutputBytes)
	stderrBuf := newMCPLimitedBuffer(opts.maxOutputBytes)
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	runErr := cmd.Run()
	exitCode := 0
	if runErr != nil {
		exitCode = 1
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
	}
	if ctx.Err() == context.DeadlineExceeded {
		exitCode = 124
	}

	result := mcpCommandResult{
		Tool:       opts.tool.Name,
		Service:    opts.tool.Service,
		Risk:       string(opts.tool.Risk),
		Capability: string(opts.tool.Capability),
		ExitCode:   exitCode,
		Stdout:     parseMCPStdout(stdoutBuf.String()),
		Stderr:     stderrBuf.String(),
	}
	callResult := mcp.NewToolResultStructuredOnly(result)
	if exitCode != 0 {
		callResult.IsError = true
	}
	return callResult
}

func parseMCPStdout(s string) any {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return nil
	}
	var v any
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&v); err == nil {
		return v
	}
	return s
}

func mcpParentRootArgs(flags *RootFlags) []string {
	args := []string{"--json", "--wrap-untrusted", "--no-input", "--color=never"}
	if flags == nil {
		return args
	}
	if s := strings.TrimSpace(flags.Home); s != "" {
		args = append(args, "--home", s)
	}
	if s := strings.TrimSpace(flags.Account); s != "" {
		args = append(args, "--account", s)
	}
	if s := strings.TrimSpace(flags.Client); s != "" {
		args = append(args, "--client", s)
	}
	if s := strings.TrimSpace(flags.QuotaProject); s != "" {
		args = append(args, "--quota-project", s)
	}
	if flags.ResultsOnly {
		args = append(args, "--results-only")
	}
	if s := strings.TrimSpace(flags.Select); s != "" {
		args = append(args, "--select", s)
	}
	if flags.DryRun {
		args = append(args, "--dry-run")
	}
	return args
}

func mcpParentSafetyArgs(flags *RootFlags) []string {
	if flags == nil {
		return nil
	}
	var out []string
	if flags.GmailNoSend {
		out = append(out, "--gmail-no-send")
	}
	if flags.ReadOnly {
		out = append(out, "--readonly")
	}
	if s := strings.TrimSpace(flags.EnableCommands); s != "" {
		out = append(out, "--enable-commands="+s)
	}
	if s := strings.TrimSpace(flags.EnableCommandsExact); s != "" {
		out = append(out, "--enable-commands-exact="+s)
	}
	if s := strings.TrimSpace(flags.DisableCommands); s != "" {
		out = append(out, "--disable-commands="+s)
	}
	return out
}

func splitCommaValues(values []string) []string {
	var out []string
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

func mcpToolAllowed(tool mcpToolSpec, allow []string) bool {
	for _, pattern := range allow {
		switch pattern {
		case "*", literalAll, string(tool.Risk), tool.Name, tool.Service:
			return true
		}
		if strings.HasSuffix(pattern, ".*") && strings.TrimSuffix(pattern, ".*") == tool.Service {
			return true
		}
	}
	return false
}

func mcpPrintTools(output io.Writer, tools []mcpToolSpec) error {
	items := make([]map[string]string, 0, len(tools))
	for _, tool := range tools {
		item := map[string]string{
			"name":        tool.Name,
			"service":     tool.Service,
			"risk":        string(tool.Risk),
			"description": tool.Description,
		}
		if tool.Capability != "" {
			item["capability"] = string(tool.Capability)
		}
		items = append(items, item)
	}
	enc := json.NewEncoder(output)
	enc.SetIndent("", "  ")
	return enc.Encode(map[string]any{"tools": items})
}

func requireMCPString(req mcp.CallToolRequest, key string) (string, error) {
	value, err := req.RequireString(key)
	if err != nil {
		return "", err
	}
	if value = strings.TrimSpace(value); value == "" {
		return "", fmt.Errorf("empty %s", key)
	}
	return value, nil
}

func clampMCPInt(value, minValue, maxValue int) int {
	if value < minValue {
		return minValue
	}
	if maxValue > 0 && value > maxValue {
		return maxValue
	}
	return value
}

type mcpLimitedBuffer struct {
	buf       bytes.Buffer
	maxBytes  int
	truncated bool
}

func newMCPLimitedBuffer(maxBytes int) mcpLimitedBuffer {
	return mcpLimitedBuffer{maxBytes: maxBytes}
}

func (b *mcpLimitedBuffer) Write(p []byte) (int, error) {
	if b.maxBytes <= 0 {
		b.truncated = true
		return len(p), nil
	}
	remaining := b.maxBytes - b.buf.Len()
	if remaining <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		_, _ = b.buf.Write(p[:remaining])
		b.truncated = true
		return len(p), nil
	}
	_, _ = b.buf.Write(p)
	return len(p), nil
}

func (b *mcpLimitedBuffer) String() string {
	raw := b.buf.Bytes()
	for len(raw) > 0 && !utf8.Valid(raw) {
		raw = raw[:len(raw)-1]
	}
	out := string(raw)
	if !b.truncated {
		return out
	}
	return out + "\n... [output truncated]"
}
