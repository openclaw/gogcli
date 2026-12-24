package cmd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/openclaw/gogcli/internal/authclient"
	api "github.com/openclaw/gogcli/internal/googleapi"
)

type mcpToolRuntime struct {
	ctx   context.Context //nolint:containedctx // server lifetime context retains its frozen auth/runtime dependencies
	flags RootFlags

	self           string
	env            []string
	timeout        time.Duration
	budget         int
	partition      string
	identityErr    error
	store          *mcpSnapshotStore
	storeErr       error
	calls          chan struct{}
	fetchExport    func(context.Context, gmailExportKey) ([]byte, gmailExportMetadata, error)
	fetchThreadIDs func(context.Context, string) ([]byte, gmailExportMetadata, error)
	runChild       func(context.Context, mcpToolSpec, []string) (mcpCommandResult, error)
}

func newMCPToolRuntime(ctx context.Context, self string, cmd *McpCmd, flags *RootFlags) (*mcpToolRuntime, error) {
	store, err := newMCPSnapshotStore(mcpSnapshotLimits{Bytes: 256 << 20, Entries: 128, Fetches: 2})
	rt := &mcpToolRuntime{storeErr: err, ctx: ctx, self: self, env: os.Environ(), timeout: time.Duration(cmd.TimeoutSeconds) * time.Second, budget: min(cmd.MaxOutputBytes, mcpMaximumOutputBytes), store: store, calls: make(chan struct{}, 8)}
	if flags != nil {
		rt.flags = *flags
	}
	rt.flags.Account, rt.identityErr = requireAccount(&rt.flags)
	if rt.identityErr == nil {
		rt.flags.Client, rt.identityErr = authclient.ResolveClient(ctx, rt.flags.Account)
	}
	var partition [16]byte
	if _, err = rand.Read(partition[:]); err != nil {
		if store != nil {
			_ = store.Close()
		}
		return nil, err
	}
	rt.partition = hex.EncodeToString(partition[:])
	if token := directAccessToken(&rt.flags); token != "" {
		rt.env = append(rt.env, "GOG_ACCESS_TOKEN="+token)
	}
	rt.fetchExport = rt.fetchExportDirect
	rt.fetchThreadIDs = rt.fetchThreadIDsDirect
	rt.runChild = rt.runBoundedRead

	return rt, nil
}

func (rt *mcpToolRuntime) readContext(reqCtx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(rt.ctx)
	stop := context.AfterFunc(reqCtx, cancel)
	ctx = authclient.WithClient(ctx, rt.flags.Client)
	ctx = api.WithResponseByteLimit(ctx, 12<<20)
	return ctx, func() { stop(); cancel() }
}

func (rt *mcpToolRuntime) fetchThreadIDsDirect(reqCtx context.Context, id string) ([]byte, gmailExportMetadata, error) {
	ctx, cancel := rt.readContext(reqCtx)
	defer cancel()
	svc, err := gmailService(ctx, rt.flags.Account)
	if err != nil {
		return nil, gmailExportMetadata{}, err
	}
	snapshot, err := fetchGmailThreadIDs(ctx, svc, id)
	if err != nil {
		return nil, gmailExportMetadata{}, err
	}
	data, err := json.Marshal(snapshot)
	return data, gmailExportMetadata{ThreadID: id}, err
}

func (rt *mcpToolRuntime) runSpecial(ctx context.Context, tool mcpToolSpec, req mcp.CallToolRequest) *mcp.CallToolResult {
	if err := ctx.Err(); err != nil {
		return mcpBoundedError(tool, mcpSnapshotErrorCode(err), rt.budget)
	}
	if (tool.Risk != mcpRiskRead && !tool.NamedAction) || len(tool.CommandPath) == 0 {
		return mcpBoundedError(tool, "command_denied", rt.budget)
	}
	if rt.flags.ResultsOnly || strings.TrimSpace(rt.flags.Select) != "" {
		return mcpBoundedError(tool, "unsupported_output_transform", rt.budget)
	}
	if err := checkCommandPathPolicy(&rt.flags, tool.CommandPath); err != nil {
		return mcpBoundedError(tool, "command_denied", rt.budget)
	}
	if err := mcpCheckKnownArguments(req, tool); err != nil {
		return mcpBoundedError(tool, "invalid_input", rt.budget)
	}
	encoded, err := json.Marshal(req.GetArguments())
	if err != nil || len(encoded) > 1<<20 {
		return mcpBoundedError(tool, "input_too_large", rt.budget)
	}
	if tool.NeedsSnapshot && (rt.storeErr != nil || rt.store == nil) {
		return mcpBoundedError(tool, "snapshot_unavailable", rt.budget)
	}
	if rt.identityErr != nil {
		return mcpBoundedError(tool, "auth_required", rt.budget)
	}
	select {
	case rt.calls <- struct{}{}:
		defer func() { <-rt.calls }()
	default:
		return mcpBoundedError(tool, "resource_exhausted", rt.budget)
	}
	if rt.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, rt.timeout)
		defer cancel()
	}
	if tool.NamedAction && tool.Risk == mcpRiskWrite {
		return rt.runMutation(ctx, tool, req)
	}
	if tool.Handle != nil {
		return tool.Handle(ctx, req, rt)
	}
	return rt.runTyped(ctx, tool, req)
}

func (rt *mcpToolRuntime) fetchExportDirect(reqCtx context.Context, key gmailExportKey) ([]byte, gmailExportMetadata, error) {
	ctx, cancel := rt.readContext(reqCtx)
	defer cancel()
	ctx = api.WithResponseByteLimit(ctx, gmailExportResponseBytes)
	client, err := gmailHTTPClient(ctx, rt.flags.Account)
	if err != nil {
		return nil, gmailExportMetadata{}, err
	}
	return fetchGmailExport(ctx, client, key, gmailExportMaxBytes)
}
