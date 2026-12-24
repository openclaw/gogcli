package cmd

import (
	"strings"
	"testing"
)

func TestMCPWindowsCommandLineLimit(t *testing.T) {
	if !mcpCommandFits("gog", []string{strings.Repeat("a", 32762)}) || mcpCommandFits("gog", []string{strings.Repeat("a", 32763)}) {
		t.Fatal("wrong command line limit including NUL")
	}
	for _, text := range []string{strings.Repeat("😀", 16382), strings.Repeat("\"", 16382), " " + strings.Repeat("a", 32760)} {
		if mcpCommandFits("gog", []string{text}) {
			t.Fatal("escaped UTF-16 length was not checked")
		}
	}
	rt := &mcpToolRuntime{self: "missing.exe", budget: 4096, calls: make(chan struct{}, 1)}
	rt.runChild = rt.runBoundedRead
	ids := make([]string, 50)
	for i := range ids {
		ids[i] = strings.Repeat("a", 800)
	}
	tool := mcpCalendarFreeBusyTool()
	result := rt.runSpecial(t.Context(), tool, mcpGmailRequest(tool.Name, map[string]any{"calendars": ids, "from": "2026-10-01", "to": "2026-10-02"}))
	if !result.IsError || result.StructuredContent.(mcpCommandResult).Stdout.(map[string]any)["error"].(map[string]string)["code"] != "input_too_large" {
		t.Fatal(result)
	}
}

func TestMCPWindowsOversizedMutationIsNotAttempted(t *testing.T) {
	rt := &mcpToolRuntime{self: "missing.exe"}
	receipt, code := rt.dispatchMutation(t.Context(), []string{"--description=" + strings.Repeat("x", 40000)})
	if code != "input_too_large" || receipt.Outcome != "not_attempted" || receipt.AttemptedSteps != 0 {
		t.Fatal(code, receipt)
	}
}
