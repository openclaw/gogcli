package cmd

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestExecuteRejectsNonFiniteFlags(t *testing.T) {
	setTestConfigHome(t)
	for _, args := range [][]string{
		{"classroom", "submissions", "grade", "c1", "cw1", "s1", "--draft=NaN"},
		{"classroom", "submissions", "grade", "c1", "cw1", "s1", "--assigned=-Inf"},
		{"classroom", "coursework", "create", "c1", "--title=Quiz", "--max-points=+Inf"},
		{"classroom", "coursework", "update", "c1", "cw1", "--max-points=NaN"},
		{"docs", "format", "doc1", "--font-size=Inf"},
		{"slides", "element", "transform", "p1", "e1", "--rotate=-Infinity"},
	} {
		t.Run(args[len(args)-1], func(t *testing.T) {
			res := executeWithTestRuntime(t, append([]string{"--json", "--dry-run"}, args...), nil)
			var body struct {
				Error struct {
					Code int `json:"code"`
				} `json:"error"`
			}
			if ExitCode(res.err) != 2 || json.Unmarshal([]byte(res.stdout), &body) != nil || body.Error.Code != 2 ||
				!strings.Contains(res.stdout, "invalid number") {
				t.Fatalf("%v: expected numeric usage error, got %v and %q", args, res.err, res.stdout)
			}
		})
	}
}

func TestExecuteFiniteFlags(t *testing.T) {
	setTestConfigHome(t)
	for _, args := range [][]string{
		{"classroom", "submissions", "grade", "c1", "cw1", "s1", "--draft= 42.5 ", "--assigned=43"},
		{"classroom", "coursework", "create", "c1", "--title=Quiz", "--max-points=100"},
		{"slides", "element", "transform", "p1", "e1", "--rotate=-12.5"},
	} {
		res := executeWithTestRuntime(t, append([]string{"--json", "--dry-run"}, args...), nil)
		var body struct {
			DryRun bool `json:"dry_run"`
		}
		if res.err != nil || json.Unmarshal([]byte(res.stdout), &body) != nil || !body.DryRun {
			t.Errorf("%v: expected a dry run, got %v and %q", args, res.err, res.stdout)
		}
	}
}
