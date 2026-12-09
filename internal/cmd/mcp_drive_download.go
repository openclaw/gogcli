package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
)

const (
	mcpArtifactMaxBytes = 20 * 1024 * 1024
	mcpArtifactTTL      = 15 * time.Minute
	mcpArtifactSlots    = 5
)

type mcpArtifactStore struct {
	mu     sync.Mutex
	dirs   map[string]*time.Timer
	closed bool
}

func (s *mcpArtifactStore) reserve() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || len(s.dirs) >= mcpArtifactSlots {
		return "", fmt.Errorf("MCP artifact capacity reached (5 files); wait for expiry")
	}
	dir, err := os.MkdirTemp("", "gog-mcp-artifact-")
	if err != nil {
		return "", err
	}
	if s.dirs == nil {
		s.dirs = make(map[string]*time.Timer)
	}
	s.dirs[dir] = nil
	return dir, nil
}

func (s *mcpArtifactStore) remove(dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if timer, ok := s.dirs[dir]; ok {
		if timer != nil {
			timer.Stop()
		}
		_ = os.RemoveAll(dir)
		delete(s.dirs, dir)
	}
}

func (s *mcpArtifactStore) expire(dir string) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	expires := time.Now().Add(mcpArtifactTTL)
	if !s.closed {
		s.dirs[dir] = time.AfterFunc(mcpArtifactTTL, func() { s.remove(dir) })
	}
	return expires
}

func (s *mcpArtifactStore) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for dir, timer := range s.dirs {
		if timer != nil {
			timer.Stop()
		}
		_ = os.RemoveAll(dir)
		delete(s.dirs, dir)
	}
}

func mcpDriveDownloadTool() mcpToolSpec {
	return mcpToolSpec{
		Name: "drive_download", Service: "drive", Risk: mcpRiskRead,
		Description: "Download a Drive file or export a Google document to a server-owned local artifact. Up to 20 MiB, 5 retained files per server, expires after 15 minutes or server shutdown. Local clients must copy the artifact before expiry. Requires explicit drive_download selection.",
		Options: []mcp.ToolOption{
			mcp.WithIdempotentHintAnnotation(false),
			mcp.WithString("file_id", mcp.Required(), mcp.Description("Drive file ID")),
			mcp.WithString("format", mcp.Description("Optional Google-native export: pdf|csv|xlsx|pptx|txt|png|docx|md|html")),
			mcp.WithInteger("max_bytes", mcp.DefaultNumber(mcpArtifactMaxBytes), mcp.Min(1), mcp.Max(mcpArtifactMaxBytes)),
		},
		BuildArgs: func(req mcp.CallToolRequest) ([]string, error) {
			id, err := requireMCPString(req, "file_id")
			if err != nil {
				return nil, err
			}
			maxBytes := req.GetInt("max_bytes", mcpArtifactMaxBytes)
			if maxBytes < 1 || maxBytes > mcpArtifactMaxBytes {
				return nil, fmt.Errorf("max_bytes must be between 1 and %d", mcpArtifactMaxBytes)
			}
			args := []string{"drive", "download", "--max-bytes", strconv.Itoa(maxBytes)}
			format := strings.TrimSpace(req.GetString("format", ""))
			if err := validateDriveDownloadFormatFlag(format); err != nil {
				return nil, err
			}
			if format != "" {
				args = append(args, "--format", format)
			}
			return append(args, "--", id), nil
		},
	}
}

func mcpRunDownloadTool(ctx context.Context, opts mcpRunOptions) *mcp.CallToolResult {
	store := opts.artifacts
	dir, err := store.reserve()
	if err != nil {
		return mcp.NewToolResultError(err.Error())
	}
	success := false
	defer func() {
		if !success {
			store.remove(dir)
		}
	}()
	args := append([]string(nil), opts.commandArgs...)
	separator := -1
	for i, arg := range args {
		if arg == "--" {
			separator = i
			break
		}
	}
	if separator < 0 {
		return mcp.NewToolResultError("invalid download arguments")
	}
	args = append(args[:separator], append([]string{"--out", filepath.Join(dir, "download")}, args[separator:]...)...)
	opts.commandArgs = args
	opts.artifacts = nil
	result := mcpRunGogTool(ctx, opts)
	if result.IsError {
		return result
	}
	for _, arg := range opts.baseArgs {
		if arg == "--dry-run" {
			return result
		}
	}
	encoded, err := json.Marshal(result.StructuredContent)
	if err != nil {
		return mcp.NewToolResultError("invalid download receipt")
	}
	var payload struct {
		Stdout struct {
			Path string `json:"path"`
			Size int64  `json:"size"`
		} `json:"stdout"`
	}
	if err = json.Unmarshal(encoded, &payload); err != nil {
		return mcp.NewToolResultError("invalid download receipt")
	}
	path := payload.Stdout.Path
	if filepath.Dir(path) != dir {
		return mcp.NewToolResultError("download returned a path outside its artifact directory")
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > mcpArtifactMaxBytes || info.Size() != payload.Stdout.Size {
		return mcp.NewToolResultError("invalid downloaded artifact")
	}
	file, err := os.Open(path) //nolint:gosec // regular file verified inside the server-owned private artifact directory
	if err != nil {
		return mcp.NewToolResultError("cannot read downloaded artifact")
	}
	hash := sha256.New()
	_, err = io.Copy(hash, file)
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		return mcp.NewToolResultError("cannot hash downloaded artifact")
	}
	expires := store.expire(dir)
	success = true
	return mcp.NewToolResultStructuredOnly(mcpCommandResult{Tool: opts.tool.Name, Service: opts.tool.Service, Risk: string(opts.tool.Risk), Stdout: map[string]any{
		"artifact_id": filepath.Base(dir), "path": path, "size": info.Size(), "sha256": hex.EncodeToString(hash.Sum(nil)), "expires_at": expires.UTC().Format(time.RFC3339),
	}})
}
