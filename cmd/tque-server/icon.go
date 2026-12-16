package main

import _ "embed"

// tqueICO is the server icon, drawn by scripts/icon (go run ./scripts/icon).
// The same image is linked into tque-server.exe through
// rsrc_windows_*.syso and used by the installer.
//
//go:embed tque.ico
var tqueICO []byte

func icon() []byte { return tqueICO }
