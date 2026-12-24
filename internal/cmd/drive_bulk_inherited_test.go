package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/openclaw/gogcli/internal/outfmt"
)

func TestDriveBulkRemovePublicReportsInheritedAsSkipped(t *testing.T) {
	var mu sync.Mutex
	deleted := make([]string, 0)
	svc, closeDrive := newDriveTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/files/file1"):
			_, _ = io.WriteString(w, `{"id":"file1","name":"Shared notes","mimeType":"application/vnd.google-apps.document"}`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/files/file1/permissions"):
			_, _ = io.WriteString(w, `{
				"permissions": [
					{"id":"anyone-direct","type":"anyone","role":"reader","permissionDetails":[{"permissionType":"anyone","role":"reader","inherited":false}]},
					{"id":"anyone-inherited","type":"anyone","role":"reader","permissionDetails":[{"permissionType":"anyone","role":"reader","inherited":true,"inheritedFrom":"folder1"}]}
				]
			}`)
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/permissions/"):
			id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
			mu.Lock()
			deleted = append(deleted, id)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer closeDrive()

	var stdout, stderr strings.Builder
	ctx := withDriveTestService(newCmdRuntimeJSONOutputContext(t, &stdout, &stderr), svc)
	err := runKong(t, &DriveBulkRemovePublicCmd{}, []string{"--file", "file1"}, ctx, &RootFlags{Account: "a@b.com", Force: true, NoInput: true})
	if err != nil {
		t.Fatalf("remove-public: %v\nstderr: %s", err, stderr.String())
	}

	var got struct {
		Count        int `json:"count"`
		AppliedCount int `json:"appliedCount"`
		Items        []struct {
			PermissionID string `json:"permissionId"`
			Action       string `json:"action"`
			Inherited    bool   `json:"inherited"`
		} `json:"items"`
	}
	if unmarshalErr := json.Unmarshal([]byte(stdout.String()), &got); unmarshalErr != nil {
		t.Fatalf("json: %v\nout=%s", unmarshalErr, stdout.String())
	}
	if got.Count != len(got.Items) || got.AppliedCount != 1 {
		t.Fatalf("count = %d appliedCount = %d, want count equal to rows and 1 applied\nout=%s", got.Count, got.AppliedCount, stdout.String())
	}
	if len(got.Items) != 2 {
		t.Fatalf("items = %d, want both the applied and skipped rows\nout=%s", len(got.Items), stdout.String())
	}
	actions := map[string]string{}
	for _, item := range got.Items {
		actions[item.PermissionID] = item.Action
		if item.PermissionID == "anyone-inherited" && !item.Inherited {
			t.Fatalf("inherited permission lost its inherited flag: %+v", item)
		}
	}
	if actions["anyone-direct"] != "remove" || actions["anyone-inherited"] != "skipped" {
		t.Fatalf("actions = %#v, want direct remove and inherited skipped", actions)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(deleted) != 1 || deleted[0] != "anyone-direct" {
		t.Fatalf("deleted = %#v, want only anyone-direct", deleted)
	}
}

func TestDriveBulkUpdateRoleConfirmCountsDirectPermissionsOnly(t *testing.T) {
	var mutations int
	svc, closeDrive := newDriveTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/files/file1"):
			_, _ = io.WriteString(w, `{"id":"file1","name":"Shared notes","mimeType":"application/vnd.google-apps.document"}`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/files/file1/permissions"):
			_, _ = io.WriteString(w, `{
				"permissions": [
					{"id":"user-direct","type":"user","role":"reader","emailAddress":"a@example.com","permissionDetails":[{"inherited":false}]},
					{"id":"user-inherited","type":"user","role":"reader","emailAddress":"b@example.com","permissionDetails":[{"inherited":true,"inheritedFrom":"folder1"}]}
				]
			}`)
		default:
			if r.Method != http.MethodGet {
				mutations++
			}
			http.NotFound(w, r)
		}
	}))
	defer closeDrive()

	ctx := withDriveTestService(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), svc)
	err := runKong(t, &DriveBulkUpdateRoleCmd{}, []string{"--file", "file1", "--from", "reader", "--to", "writer"}, ctx, &RootFlags{Account: "a@b.com", NoInput: true})
	if err == nil {
		t.Fatal("expected non-interactive refusal")
	}
	const want = "refusing to update 1 Drive permission roles from reader to writer without --force (non-interactive)"
	if err.Error() != want {
		t.Fatalf("confirm count = %q, want %q", err.Error(), want)
	}
	if mutations != 0 {
		t.Fatalf("mutations = %d, want 0 before confirmation", mutations)
	}
}

func TestDriveBulkRemovePublicAllInheritedSkipsConfirmation(t *testing.T) {
	var deleted int
	svc, closeDrive := newDriveTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/files/file1"):
			_, _ = io.WriteString(w, `{"id":"file1","name":"Shared notes"}`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/files/file1/permissions"):
			_, _ = io.WriteString(w, `{"permissions":[{"id":"anyone-inherited","type":"anyone","role":"reader","permissionDetails":[{"inherited":true}]}]}`)
		case r.Method == http.MethodDelete:
			deleted++
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer closeDrive()

	var stdout strings.Builder
	ctx := withDriveTestService(newCmdRuntimeOutputContext(t, &stdout, io.Discard), svc)
	err := runKong(t, &DriveBulkRemovePublicCmd{}, []string{"--file", "file1"}, ctx, &RootFlags{Account: "a@b.com", NoInput: true})
	if err != nil {
		t.Fatalf("all-inherited remove-public: %v", err)
	}
	if deleted != 0 {
		t.Fatalf("deleted = %d, want 0", deleted)
	}
	if !strings.Contains(stdout.String(), "skipped") {
		t.Fatalf("text output = %q, want skipped", stdout.String())
	}

	var jsonOut strings.Builder
	jsonCtx := withDriveTestService(newCmdRuntimeJSONOutputContext(t, &jsonOut, io.Discard), svc)
	if err := runKong(t, &DriveBulkRemovePublicCmd{}, []string{"--file", "file1"}, jsonCtx, &RootFlags{Account: "a@b.com", NoInput: true}); err != nil {
		t.Fatalf("all-inherited json: %v\nout=%s", err, jsonOut.String())
	}
	var got struct {
		Count        int `json:"count"`
		AppliedCount int `json:"appliedCount"`
		Items        []struct {
			Action string `json:"action"`
		} `json:"items"`
	}
	if unmarshalErr := json.Unmarshal([]byte(jsonOut.String()), &got); unmarshalErr != nil {
		t.Fatalf("json: %v\nout=%s", unmarshalErr, jsonOut.String())
	}
	if got.Count != 1 || got.AppliedCount != 0 || len(got.Items) != 1 || got.Items[0].Action != "skipped" {
		t.Fatalf("inherited-only json = %+v, want one skipped row, count 1, appliedCount 0\nout=%s", got, jsonOut.String())
	}
	if deleted != 0 {
		t.Fatalf("deleted = %d, want 0", deleted)
	}
}

func TestDriveBulkRemovePublicTextLabelsInheritedSkipped(t *testing.T) {
	svc, closeDrive := newDriveTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/files/file1"):
			_, _ = io.WriteString(w, `{"id":"file1","name":"Shared notes"}`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/files/file1/permissions"):
			_, _ = io.WriteString(w, `{"permissions":[{"id":"anyone-inherited","type":"anyone","role":"reader","permissionDetails":[{"inherited":true}]}]}`)
		case r.Method == http.MethodDelete:
			t.Errorf("deleted inherited permission: %s", r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer closeDrive()

	var stdout strings.Builder
	ctx := outfmt.WithMode(withDriveTestService(newCmdRuntimeOutputContext(t, &stdout, io.Discard), svc), outfmt.Mode{})
	err := runKong(t, &DriveBulkRemovePublicCmd{}, []string{"--file", "file1"}, ctx, &RootFlags{Account: "a@b.com", Force: true, NoInput: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "anyone-inherited") || !strings.Contains(stdout.String(), "skipped") {
		t.Fatalf("text output = %q, want skipped inherited row", stdout.String())
	}
	if strings.Contains(stdout.String(), "remove") {
		t.Fatalf("text output reported a removal: %q", stdout.String())
	}
}

func TestDriveBulkUpdateRoleSkipsInheritedWithoutNewRole(t *testing.T) {
	var mu sync.Mutex
	updated := make([]string, 0)
	svc, closeDrive := newDriveTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/files/file1"):
			_, _ = io.WriteString(w, `{"id":"file1","name":"Shared notes"}`)
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/files/file1/permissions"):
			_, _ = io.WriteString(w, `{
				"permissions": [
					{"id":"user-direct","type":"user","role":"reader","emailAddress":"a@example.com","permissionDetails":[{"inherited":false}]},
					{"id":"user-inherited","type":"user","role":"reader","emailAddress":"b@example.com","permissionDetails":[{"inherited":true,"inheritedFrom":"folder1"}]}
				]
			}`)
		case r.Method == http.MethodPatch || r.Method == http.MethodPut:
			id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
			mu.Lock()
			updated = append(updated, id)
			mu.Unlock()
			_, _ = io.WriteString(w, `{"id":"`+id+`","role":"writer"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer closeDrive()

	var stdout strings.Builder
	ctx := withDriveTestService(newCmdRuntimeJSONOutputContext(t, &stdout, io.Discard), svc)
	err := runKong(t, &DriveBulkUpdateRoleCmd{}, []string{"--file", "file1", "--from", "reader", "--to", "writer"}, ctx, &RootFlags{Account: "a@b.com", Force: true, NoInput: true})
	if err != nil {
		t.Fatalf("update-role: %v\nout=%s", err, stdout.String())
	}

	var got struct {
		Count        int `json:"count"`
		AppliedCount int `json:"appliedCount"`
		Items        []struct {
			PermissionID string `json:"permissionId"`
			Action       string `json:"action"`
			NewRole      string `json:"newRole"`
		} `json:"items"`
	}
	if unmarshalErr := json.Unmarshal([]byte(stdout.String()), &got); unmarshalErr != nil {
		t.Fatalf("json: %v\nout=%s", unmarshalErr, stdout.String())
	}
	if got.Count != 2 || got.AppliedCount != 1 || len(got.Items) != 2 {
		t.Fatalf("count=%d appliedCount=%d items=%d, want 2 rows and 1 applied\nout=%s", got.Count, got.AppliedCount, len(got.Items), stdout.String())
	}
	for _, item := range got.Items {
		if item.PermissionID == "user-inherited" && (item.Action != "skipped" || item.NewRole != "") {
			t.Fatalf("inherited row = %+v, want skipped with empty newRole", item)
		}
		if item.PermissionID == "user-direct" && (item.Action != "updateRole" || item.NewRole != "writer") {
			t.Fatalf("direct row = %+v, want updateRole writer", item)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(updated) != 1 || updated[0] != "user-direct" {
		t.Fatalf("updated = %#v, want only user-direct", updated)
	}
}

func TestDriveBulkRemovePublicCountsRepeatedPlacementOnce(t *testing.T) {
	var mu sync.Mutex
	deleted := make([]string, 0)
	svc, closeDrive := newDriveTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/permissions") {
			if strings.Contains(r.URL.Path, "/files/shared-file/permissions") {
				_, _ = io.WriteString(w, `{"permissions":[{"id":"anyone-direct","type":"anyone","role":"reader","permissionDetails":[{"inherited":false}]}]}`)
				return
			}
			_, _ = io.WriteString(w, `{"permissions":[]}`)
			return
		}
		if r.Method == http.MethodDelete {
			id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
			mu.Lock()
			deleted = append(deleted, id)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodGet || !strings.Contains(r.URL.Path, "/files") {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query().Get("q")
		switch {
		case strings.Contains(q, "'root' in parents"):
			_, _ = io.WriteString(w, `{"files":[{"id":"a","name":"A","mimeType":"application/vnd.google-apps.folder"},{"id":"b","name":"B","mimeType":"application/vnd.google-apps.folder"}]}`)
		case strings.Contains(q, "'a' in parents"), strings.Contains(q, "'b' in parents"):
			_, _ = io.WriteString(w, `{"files":[{"id":"shared-folder","name":"Shared","mimeType":"application/vnd.google-apps.folder"}]}`)
		case strings.Contains(q, "'shared-folder' in parents"):
			_, _ = io.WriteString(w, `{"files":[{"id":"shared-file","name":"data.bin","mimeType":"application/octet-stream"}]}`)
		default:
			_, _ = io.WriteString(w, `{"files":[]}`)
		}
	}))
	defer closeDrive()

	var stdout strings.Builder
	ctx := withDriveTestService(newCmdRuntimeJSONOutputContext(t, &stdout, io.Discard), svc)
	err := runKong(t, &DriveBulkRemovePublicCmd{}, []string{"--parent", "root", "--depth", "3"}, ctx, &RootFlags{Account: "a@b.com", Force: true, NoInput: true})
	if err != nil {
		t.Fatalf("remove-public: %v\nout=%s", err, stdout.String())
	}
	var got struct {
		Count        int `json:"count"`
		AppliedCount int `json:"appliedCount"`
		Items        []struct {
			FileID       string `json:"fileId"`
			Path         string `json:"path"`
			PermissionID string `json:"permissionId"`
			Action       string `json:"action"`
		} `json:"items"`
	}
	if unmarshalErr := json.Unmarshal([]byte(stdout.String()), &got); unmarshalErr != nil {
		t.Fatalf("json: %v\nout=%s", unmarshalErr, stdout.String())
	}
	if got.Count != 2 || got.AppliedCount != 1 || len(got.Items) != 2 {
		t.Fatalf("count=%d appliedCount=%d items=%d, want both paths and one applied write\nout=%s", got.Count, got.AppliedCount, len(got.Items), stdout.String())
	}
	paths := map[string]string{}
	for _, item := range got.Items {
		if item.FileID != "shared-file" || item.PermissionID != "anyone-direct" || item.Action != "remove" {
			t.Fatalf("row = %+v, want shared-file anyone-direct remove", item)
		}
		paths[item.Path] = item.Action
	}
	if paths["A/Shared/data.bin"] != "remove" || paths["B/Shared/data.bin"] != "remove" {
		t.Fatalf("paths = %#v, want both placements", paths)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(deleted) != 1 || deleted[0] != "anyone-direct" {
		t.Fatalf("deleted = %#v, want one anyone-direct delete", deleted)
	}
}
