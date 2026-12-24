package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

func TestSearchConsoleRequestSendsOnlyCanonicalType(t *testing.T) {
	cases := []struct {
		name      string
		fields    string
		wantType  string
		wantScope string
	}{
		{name: "default", wantType: "WEB"},
		{name: "canonical", fields: `,"type":"web"`, wantType: "WEB"},
		{name: "legacy", fields: `,"searchType":"image"`, wantType: "IMAGE"},
		{name: "canonical wins", fields: `,"type":"web","searchType":"image"`, wantType: "WEB"},
		{name: "scope", fields: `,"scope":"GENERATIVE_AI"`, wantType: "WEB", wantScope: "GENERATIVE_AI"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := newSearchConsoleTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if _, exists := body["searchType"]; exists {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = fmt.Fprint(w, `{"error":{"code":400,"message":"type and searchType fields cannot be used together"}}`)
					return
				}
				if body["type"] != tc.wantType {
					t.Errorf("type = %v, want %s", body["type"], tc.wantType)
				}
				if tc.wantScope != "" && body["scope"] != tc.wantScope {
					t.Errorf("scope = %v, want %s", body["scope"], tc.wantScope)
				}
				_, _ = fmt.Fprint(w, `{"rows":[]}`)
			}))
			spec := `{"startDate":"2026-11-18","endDate":"2026-12-10"` + tc.fields + `}`
			result := executeWithSearchConsoleTestService(t, []string{"--json", "--account", "test@example.com", "searchconsole", "query", "sc-domain:example.com", "--request", spec}, svc)
			if result.err != nil {
				t.Fatalf("query failed: %v", result.err)
			}
		})
	}
}
