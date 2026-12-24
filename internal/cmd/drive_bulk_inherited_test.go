package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestDriveBulkInheritedPermissions(t *testing.T) {
	const inherited = `{"id":"inherited","type":"anyone","role":"reader","permissionDetails":[{"inherited":true}]}`
	const direct = `{"id":"direct","type":"anyone","role":"reader","permissionDetails":[{"inherited":false}]}`
	for _, tc := range []struct {
		name, method, action, role string
		args                       []string
	}{
		{"remove-public", http.MethodDelete, "remove", "", nil},
		{"update-role", http.MethodPatch, "updateRole", "writer", []string{"--from", "reader", "--to", "writer"}},
	} {
		for _, mixed := range []bool{false, true} {
			name, permissions := tc.name+"/inherited", inherited
			if mixed {
				name, permissions = tc.name+"/mixed", inherited+","+direct
			}
			t.Run(name, func(t *testing.T) {
				var changes atomic.Int32
				svc, closeDrive := newDriveTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					switch {
					case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/files/file1"):
						_, _ = io.WriteString(w, `{"id":"file1","name":"Shared notes"}`)
					case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/files/file1/permissions"):
						if !strings.Contains(r.URL.Query().Get("fields"), "inherited") {
							t.Error("permission listing must request inheritance details")
						}
						_, _ = io.WriteString(w, `{"permissions":[`+permissions+`]}`)
					case r.Method == tc.method && strings.HasSuffix(r.URL.Path, "/files/file1/permissions/direct"):
						changes.Add(1)
						if r.Method == http.MethodDelete {
							w.WriteHeader(http.StatusNoContent)
							return
						}
						_, _ = io.WriteString(w, `{"id":"direct","role":"writer"}`)
					default:
						t.Errorf("unexpected request: %s %s", r.Method, r.URL)
						http.NotFound(w, r)
					}
				}))
				defer closeDrive()

				args := append([]string{"--account", "test@example.invalid", "--no-input", "drive", "bulk", tc.name, "--file", "file1"}, tc.args...)
				preview := executeWithDriveTestService(t, append(args, "--plain"), svc)
				if mixed {
					if preview.err == nil || !strings.Contains(preview.err.Error(), "without --force") {
						t.Fatalf("expected confirmation, got %v", preview.err)
					}
					if tc.role != "" && !strings.Contains(preview.err.Error(), "update 1 Drive permission") {
						t.Fatalf("confirmation should count only direct changes: %v", preview.err)
					}
					args = append(args, "--force")
				} else if preview.err != nil || !strings.Contains(preview.stdout, "skipped") {
					t.Fatalf("expected skipped without confirmation, got %v and %q", preview.err, preview.stdout)
				}
				if changes.Load() != 0 {
					t.Fatal("changed permissions without confirmation")
				}

				res := executeWithDriveTestService(t, append(args, "--json"), svc)
				if res.err != nil {
					t.Fatal(res.err)
				}
				var got struct {
					Items     []driveBulkPermissionPlan `json:"items"`
					Count     int                       `json:"count"`
					Truncated *bool                     `json:"truncated"`
				}
				decoder := json.NewDecoder(strings.NewReader(res.stdout))
				decoder.DisallowUnknownFields()
				if err := decoder.Decode(&got); err != nil || got.Count != len(got.Items) || got.Truncated == nil || *got.Truncated {
					t.Fatalf("unexpected result: %v, %s", err, res.stdout)
				}
				if mixed {
					if got.Count != 2 || changes.Load() != 1 || got.Items[1].Action != tc.action || got.Items[1].NewRole != tc.role {
						t.Fatalf("expected one direct change and one skipped row: %s", res.stdout)
					}
				} else if got.Count != 1 || changes.Load() != 0 {
					t.Fatalf("expected only a skipped row: %s", res.stdout)
				}
				if row := got.Items[0]; !row.Inherited || row.Action != "skipped" || row.NewRole != "" {
					t.Fatalf("unexpected inherited row: %+v", row)
				}
			})
		}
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
		Count int `json:"count"`
		Items []struct {
			FileID       string `json:"fileId"`
			Path         string `json:"path"`
			PermissionID string `json:"permissionId"`
			Action       string `json:"action"`
		} `json:"items"`
	}
	if unmarshalErr := json.Unmarshal([]byte(stdout.String()), &got); unmarshalErr != nil {
		t.Fatalf("json: %v\nout=%s", unmarshalErr, stdout.String())
	}
	if got.Count != 2 || len(got.Items) != 2 {
		t.Fatalf("count=%d items=%d, want both paths and one applied write\nout=%s", got.Count, len(got.Items), stdout.String())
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
