//go:build !unix && !windows

package cmd

import "os"

func docsFetchPrivate(*os.File) bool {
	return false
}
