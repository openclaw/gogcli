package cmd

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestChatSpacesRecent(t *testing.T) {
	svc := useFakeChatService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("pageToken") {
		case "":
			_, _ = io.WriteString(w, `{"spaces":[{"name":"spaces/older","lastActiveTime":"2026-10-01T03:00:00+02:00"},null,{"name":"spaces/unknown"}],"nextPageToken":"more"}`)
		case "more":
			_, _ = io.WriteString(w, `{"spaces":[{"name":"spaces/newer","lastActiveTime":"2026-10-01T01:00:00.123Z"},{"name":"spaces/tie","lastActiveTime":"2026-10-01T01:00:00Z"},{"name":"spaces/bad","lastActiveTime":"invalid"}]}`)
		default:
			http.Error(w, "unexpected page token", http.StatusBadRequest)
		}
	})
	args := []string{"--account", "test@example.org", "chat", "spaces", "list"}
	recent := append(slices.Clone(args), "--all", "--sort", "recent")
	result := executeWithChatTestService(t, append(slices.Clone(recent), "--json"), svc)
	if result.err != nil {
		t.Fatal(result.err)
	}
	var got struct {
		Spaces []struct {
			Resource       string
			LastActiveTime string
		}
		NextPageToken string
	}
	if err := json.Unmarshal([]byte(result.stdout), &got); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(got.Spaces))
	for _, space := range got.Spaces {
		ids = append(ids, space.Resource)
	}
	want := []string{"spaces/newer", "spaces/older", "spaces/tie", "spaces/unknown", "spaces/bad"}
	if !slices.Equal(ids, want) || got.NextPageToken != "" || got.Spaces[0].LastActiveTime != "2026-10-01T01:00:00.123Z" {
		t.Fatalf("recent spaces: %s", result.stdout)
	}
	plain := executeWithChatTestService(t, append(recent, "--plain"), svc)
	if plain.err != nil || !strings.Contains(plain.stdout, "LAST_ACTIVE_TIME") || !strings.Contains(plain.stdout, "2026-10-01T01:00:00.123Z") {
		t.Fatalf("plain: %v %q", plain.err, plain.stdout)
	}
	original := executeWithChatTestService(t, append(slices.Clone(args), "--plain"), svc)
	if original.err != nil || !strings.HasPrefix(original.stdout, "RESOURCE\tNAME\tTYPE\n") || strings.Contains(original.stdout, "spaces/newer") {
		t.Fatalf("default: %v %q", original.err, original.stdout)
	}
}

func TestChatSpacesRecentRequiresAllPages(t *testing.T) {
	for _, args := range [][]string{{"--sort", "recent"}, {"--sort", "recent", "--all", "--page", "next"}, {"--sort", "oldest", "--all"}} {
		err := Execute(append([]string{"chat", "spaces", "list"}, args...))
		if err == nil || !strings.Contains(err.Error(), "--sort") {
			t.Fatalf("%v: %v", args, err)
		}
	}
}
