package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/openclaw/gogcli/internal/errfmt"
	"github.com/openclaw/gogcli/internal/outfmt"
)

type errorOutputWriter struct {
	io.Writer
	wrote bool
}

func (w *errorOutputWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	w.wrote = w.wrote || n > 0
	return n, err
}

func (s argumentScan) earlyJSONMode(out io.Writer) bool {
	mode := outfmt.FromEnv()
	if s.json != nil {
		return *s.json
	}
	if s.plain != nil {
		return !*s.plain && mode.JSON
	}
	return mode.JSON || (!mode.Plain && envBool("GOG_AUTO_JSON") && !isTerminalWriter(out))
}

func emitJSONErrorEnvelope(w io.Writer, err error) {
	if err == nil || ExitCode(err) == 0 {
		return
	}
	code := ExitCode(err)
	class := "error"
	for name, candidate := range stableExitCodes() {
		if candidate == code {
			class = name
			break
		}
	}
	message := strings.TrimSpace(errfmt.Format(err))
	if message == "" {
		message = err.Error()
	}
	// Error metadata is never subject to --results-only or --select.
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{"code": code, "message": message, "class": class},
	})
}

func writeNoArgsHeader(w io.Writer) {
	exe, err := os.Executable()
	if err != nil {
		exe = "gog"
	}
	_, _ = fmt.Fprintf(w, "bin: %s\ndescription: Google Workspace from the terminal\n", exe)
}
