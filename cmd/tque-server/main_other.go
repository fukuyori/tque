//go:build !windows

package main

import (
	"fmt"
	"os"
)

// The server runs on Windows only (§2).
func main() {
	fmt.Fprintln(os.Stderr, "tque-server runs on Windows only")
	os.Exit(1)
}
