package main

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"strings"
	"tque/cmd"
	"tque/internal/backend"
	"tque/internal/tui"
)

//go:embed VERSION
var versionFile string

func main() {
	runTUI := func(ctx context.Context, s backend.Service, location, root string, collapseDone bool) error {
		return tui.Run(ctx, s, location, root, collapseDone)
	}
	root := cmd.New(cmd.Options{Version: strings.TrimSpace(versionFile), RunTUI: runTUI})
	if e := root.ExecuteContext(context.Background()); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(cmd.ExitCode(e))
	}
}
