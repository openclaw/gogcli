package cmd

import (
	"syscall"
	"unicode/utf16"
)

func mcpCommandFits(self string, args []string) bool {
	size := len(utf16.Encode([]rune(syscall.EscapeArg(self)))) + 1
	for _, arg := range args {
		size += 1 + len(utf16.Encode([]rune(syscall.EscapeArg(arg))))
	}
	return size <= 32767
}
