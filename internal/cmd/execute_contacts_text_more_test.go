package cmd

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestExecute_ContactsMoreCommands_Text(t *testing.T) {
	svc, closePeople := newPeopleService(t, func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.Contains(path, "people/c1") && r.Method == http.MethodGet && !strings.Contains(path, ":"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resourceName": "people/c1",
				"names":        []map[string]any{{"displayName": "Ada Lovelace"}},
				"emailAddresses": []map[string]any{
					{"value": "ada@example.com"},
				},
				"phoneNumbers": []map[string]any{{"value": "+1"}},
			})
			return
		case strings.Contains(path, "people:searchContacts") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{
						"person": map[string]any{
							"resourceName": "people/c1",
							"names":        []map[string]any{{"displayName": "Ada"}},
							"emailAddresses": []map[string]any{
								{"value": "ada@example.com"},
							},
							"phoneNumbers": []map[string]any{{"value": "+1"}},
						},
					},
				},
			})
			return
		case strings.Contains(path, "people/me/connections") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"connections": []map[string]any{
					{
						"resourceName": "people/c1",
						"names":        []map[string]any{{"displayName": "Ada"}},
						"emailAddresses": []map[string]any{
							{"value": "ada@example.com"},
						},
					},
				},
			})
			return
		case strings.Contains(path, "people:createContact") && r.Method == http.MethodPost:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resourceName": "people/c2",
				"names":        []map[string]any{{"displayName": "Grace"}},
			})
			return
		case strings.Contains(path, "people/c1") && strings.Contains(path, ":updateContact") && (r.Method == http.MethodPatch || r.Method == http.MethodPost):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resourceName": "people/c1",
				"names":        []map[string]any{{"displayName": "Ada Updated"}},
			})
			return
		case strings.Contains(path, "people/c1:deleteContact") && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
			return
		case strings.Contains(path, "people:searchDirectoryPeople") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"people": []map[string]any{{
					"resourceName": "people/d1",
					"names":        []map[string]any{{"displayName": "Dir"}},
					"emailAddresses": []map[string]any{
						{"value": "dir@example.com"},
					},
				}},
			})
			return
		case strings.Contains(path, "otherContacts:search") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{
						"person": map[string]any{
							"resourceName": "people/o1",
							"names":        []map[string]any{{"displayName": "Other"}},
							"emailAddresses": []map[string]any{
								{"value": "other@example.com"},
							},
						},
					},
				},
			})
			return
		case strings.Contains(path, "/otherContacts") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"otherContacts": []map[string]any{{
					"resourceName": "people/o1",
					"names":        []map[string]any{{"displayName": "Other"}},
					"emailAddresses": []map[string]any{
						{"value": "other@example.com"},
					},
				}},
			})
			return
		default:
			http.NotFound(w, r)
			return
		}
	})
	defer closePeople()

	var output strings.Builder
	run := func(name string, args ...string) {
		t.Helper()
		result := executeWithAllPeopleTestServices(t, args, svc)
		if result.err != nil {
			t.Fatalf("%s: %v", name, result.err)
		}
		output.WriteString(result.stdout)
	}
	run("search", "--account", "a@b.com", "contacts", "search", "Ada")
	run("list", "--account", "a@b.com", "contacts", "list", "--max", "1")
	run("get", "--account", "a@b.com", "contacts", "get", "people/c1")
	run("create", "--account", "a@b.com", "contacts", "create", "--given", "Grace")
	run("update", "--account", "a@b.com", "contacts", "update", "people/c1", "--given", "Ada")
	run("delete", "--force", "--account", "a@b.com", "contacts", "delete", "people/c1")
	run("dir search", "--account", "a@b.com", "contacts", "directory", "search", "Dir")
	run("other list", "--account", "a@b.com", "contacts", "other", "list")
	run("other search", "--account", "a@b.com", "contacts", "other", "search", "Other")
	out := output.String()
	if !strings.Contains(out, "RESOURCE") || !strings.Contains(out, "people/c1") || !strings.Contains(out, "people/d1") {
		t.Fatalf("unexpected output: %q", out)
	}
}
