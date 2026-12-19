// tque-server is the tque server. On Windows it stays in the notification
// area; on macOS and Linux it runs without a window and is controlled with
// its own options (§9, §9.3).
package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"tque/internal/config"
	"tque/internal/model"
	"tque/internal/server"
	"tque/internal/serverdir"
)

// version is set by the build scripts from VERSION:
// -ldflags "-X main.version=<VERSION>". The client requires an exact match.
var version string

// quitWait is how long --quit waits for the server process to exit (R9).
const quitWait = 35 * time.Second

func checkVersion() error {
	if strings.TrimSpace(version) == "" {
		return fmt.Errorf("built without a version; use scripts/build-release")
	}
	return nil
}

func loadConfig(stateDir string, logf func(string, ...any)) (server.Config, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return server.Config{}, err
	}
	c, err := config.Load(home)
	if err != nil {
		return server.Config{}, err
	}
	// listen is checked here too, so that a wrong value is reported as a
	// configuration error (the server stays stopped).
	if err := server.ValidateListen(c.Listen); err != nil {
		return server.Config{}, model.Err("ConfigError", "%s: %v", c.Path, err)
	}
	if err := server.ValidateListenTLS(c.ListenTLS); err != nil {
		return server.Config{}, model.Err("ConfigError", "%s: %v", c.Path, err)
	}
	dbDir := c.DBDir
	if dbDir == "" {
		if dbDir, err = serverdir.DefaultDBDir(); err != nil {
			return server.Config{}, err
		}
	}
	return server.Config{DBDir: dbDir, StateDir: stateDir, Listen: c.Listen, ListenTLS: c.ListenTLS, Access: server.Access{Allow: c.Allow, Deny: c.Deny},
		Version: strings.TrimSpace(version), Logf: logf}, nil
}

// connectionText is the part of the connection details for the clients'
// config.json (§8.4).
func connectionText(id serverdir.Identity, addrs []string) string {
	s := fmt.Sprintf("token: %s\nfingerprint: %s\n", id.Token, id.Fingerprint)
	if len(addrs) > 0 {
		s += fmt.Sprintf("待受: %s\n", strings.Join(addrs, ", "))
	}
	return s + "\n各クライアントの ~/.tque/config.json の servers に写してください。"
}
