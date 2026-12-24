package cmd

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"google.golang.org/api/gmail/v1"

	"github.com/openclaw/gogcli/internal/app"
	"github.com/openclaw/gogcli/internal/authclient"
	api "github.com/openclaw/gogcli/internal/googleapi"
	"github.com/openclaw/gogcli/internal/googleauth"
)

func TestMCPRuntimeAbandonedNativeExportRetriesForLiveWaiter(t *testing.T) {
	want := []byte{0, 255, 13, 10, 128}
	started := make(chan struct{})
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			close(started)
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "m1", "threadId": "t1", "raw": base64.RawURLEncoding.EncodeToString(want)})
	}))
	defer srv.Close()
	ctx, err := api.WithAPIBaseURL(t.Context(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ctx = app.WithRuntime(ctx, &app.Runtime{Services: app.Services{GmailHTTP: func(ctx context.Context, account string) (*http.Client, error) {
		return api.NewHTTPClient(ctx, googleauth.ServiceGmail, account)
	}}})
	ctx = authclient.WithClientResolver(ctx, func(string, string) (string, error) { return "default", nil })
	rt, err := newMCPToolRuntime(ctx, "unused", &McpCmd{TimeoutSeconds: 30, MaxOutputBytes: 4096}, &RootFlags{Account: "fixture@example.invalid"})
	if err != nil || rt.store == nil {
		t.Fatal(err)
	}
	firstCtx, cancel := context.WithCancel(t.Context())
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFetch := func() { releaseOnce.Do(func() { close(release) }) }
	defer func() { cancel(); releaseFetch(); _ = rt.store.Close() }()
	stopped := make(chan error, 1)
	var fetches atomic.Int32
	fetch := func(ctx context.Context) ([]byte, gmailExportMetadata, error) {
		first := fetches.Add(1) == 1
		data, info, fetchErr := rt.fetchExport(ctx, gmailExportKey{Kind: "raw", MessageID: "m1"})
		if first {
			stopped <- fetchErr
			<-release
		}
		return data, info, fetchErr
	}
	key := mcpSnapshotKey{Partition: rt.partition, Object: "raw:m1:"}
	first := make(chan error, 1)
	go func() {
		lease, e := rt.store.Acquire(firstCtx, key, gmailExportMaxBytes, fetch)
		if lease != nil {
			lease.Release()
		}
		first <- e
	}()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("native export did not start")
	}
	cancel()
	if err = <-first; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err = <-stopped; !errors.Is(err, context.Canceled) {
		t.Fatal("fixture did not exercise HTTP cancellation", err)
	}
	second := make(chan error, 1)
	go func() {
		lease, e := rt.store.Acquire(t.Context(), key, gmailExportMaxBytes, fetch)
		if lease != nil {
			defer lease.Release()
			data := make([]byte, len(want))
			if _, e = lease.ReadAt(data, 0); e == nil && (!bytes.Equal(data, want) || lease.Info.Metadata.MessageID != "m1") {
				e = errors.New("fresh native export integrity mismatch")
			}
		}
		second <- e
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		rt.store.mu.Lock()
		joined := rt.store.pending[key] != nil && rt.store.pending[key].waiters == 1
		rt.store.mu.Unlock()
		if joined || time.Now().After(deadline) {
			releaseFetch()
			if !joined {
				t.Fatal("live waiter did not join abandoned native export")
			}
			break
		}
		runtime.Gosched()
	}
	if err = <-second; err != nil || fetches.Load() != 2 || requests.Load() != 2 {
		t.Fatal("live waiter inherited previous cancellation", err, fetches.Load(), requests.Load())
	}
}

func TestMCPRuntimeThreadIDsDirect(t *testing.T) {
	for _, mismatch := range []bool{false, true} {
		t.Run(map[bool]string{false: "native", true: "identity_mismatch"}[mismatch], func(t *testing.T) {
			svc, stop := newGoogleTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("format") != "metadata" || strings.Contains(r.URL.Query().Get("fields"), "body") {
					t.Error("not a metadata-only request", r.URL)
				}
				id := "t1"
				if mismatch {
					id = "other"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "messages": []map[string]any{{"id": "m1", "threadId": "t1"}}})
			}), gmail.NewService)
			defer stop()
			ctx := app.WithRuntime(t.Context(), &app.Runtime{Services: app.Services{Gmail: func(context.Context, string) (*gmail.Service, error) { return svc, nil }}})
			ctx = authclient.WithClientResolver(ctx, func(string, string) (string, error) { return "default", nil })
			rt, err := newMCPToolRuntime(ctx, "unused", &McpCmd{TimeoutSeconds: 30, MaxOutputBytes: 4096}, &RootFlags{Account: "fixture@example.invalid"})
			if err != nil || rt.store == nil {
				t.Fatal(err)
			}
			defer rt.store.Close()
			req := mcp.CallToolRequest{}
			req.Params.Name = "gmail_thread_message_ids"
			req.Params.Arguments = map[string]any{"thread_id": "t1"}
			result := rt.runSpecial(t.Context(), mcpGmailThreadIDsTool(), req)
			if mismatch {
				if !result.IsError || len(rt.store.entries) != 0 {
					t.Fatal("mismatched provider thread published", result)
				}
			} else {
				if result.IsError {
					t.Fatal(result)
				}
				page := result.StructuredContent.(mcpCommandResult).Stdout.(mcpThreadIDsPage)
				if page.ThreadID != "t1" || len(page.Messages) != 1 || page.Messages[0].ID != "m1" || !page.Complete {
					t.Fatal("native metadata fetch failed", page)
				}
			}
		})
	}
}
