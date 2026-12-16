package config

import (
	"bytes"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"tque/internal/model"
	"tque/internal/strictjson"
	"unicode"
)

type Config struct {
	DataDir string
	Path    string
	// Client settings (§8.1).
	Server  string
	Servers map[string]ServerEntry
	// Server settings (§8.1). Empty values mean the defaults.
	DBDir     string
	Listen    string
	ListenTLS string
	// Allow and Deny limit the PCs that may connect to ListenTLS; Deny wins.
	// Nil means not set.
	Allow, Deny []netip.Prefix
}

// ServerEntry holds one server's address and credentials.
type ServerEntry struct {
	URL         string `json:"url"`
	Token       string `json:"token"`
	Fingerprint string `json:"fingerprint"`
}

// DefaultListen is the loopback listener and the default client target.
const DefaultListen = "127.0.0.1:8765"

func Load(home string) (Config, error) {
	c := Config{DataDir: filepath.Join(home, ".tque"), Path: filepath.Join(home, ".tque", "config.json"), Listen: DefaultListen}
	bad := func(e error) (Config, error) { return Config{}, model.Err("ConfigError", "%s: %v", c.Path, e) }
	if home == "" || !filepath.IsAbs(home) {
		return bad(model.Err("InvalidInput", "home must be absolute"))
	}
	b, err := os.ReadFile(c.Path)
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return bad(err)
	}
	b = bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})
	if err := strictjson.Allowed(b, "data_dir", "server", "servers", "db_dir", "listen", "listen_tls", "allow", "deny"); err != nil {
		return bad(err)
	}
	var data struct {
		DataDir   *string                `json:"data_dir"`
		Server    *string                `json:"server"`
		Servers   map[string]ServerEntry `json:"servers"`
		DBDir     *string                `json:"db_dir"`
		Listen    *string                `json:"listen"`
		ListenTLS *string                `json:"listen_tls"`
		Allow     *[]string              `json:"allow"`
		Deny      *[]string              `json:"deny"`
	}
	if err := strictjson.Decode(b, &data); err != nil {
		return bad(err)
	}
	c.Servers = data.Servers
	for name, e := range c.Servers {
		if strings.TrimSpace(name) == "" || strings.TrimSpace(e.URL) == "" {
			return bad(model.Err("InvalidInput", "servers: each entry needs a name and url"))
		}
	}
	if data.Server != nil {
		c.Server = strings.TrimSpace(*data.Server)
	}
	if data.Listen != nil {
		c.Listen = strings.TrimSpace(*data.Listen)
	}
	if data.ListenTLS != nil {
		c.ListenTLS = strings.TrimSpace(*data.ListenTLS)
	}
	if c.Allow, err = prefixes("allow", data.Allow); err != nil {
		return bad(err)
	}
	if c.Deny, err = prefixes("deny", data.Deny); err != nil {
		return bad(err)
	}
	if data.DBDir != nil {
		if c.DBDir, err = c.path(home, *data.DBDir); err != nil {
			return bad(err)
		}
	}
	if data.DataDir == nil {
		return c, nil
	}
	if c.DataDir, err = c.path(home, *data.DataDir); err != nil {
		return bad(err)
	}
	return c, nil
}

// prefixes parses allow/deny: address ranges (192.168.1.0/24) and single
// addresses (192.168.1.50), IPv4 or IPv6. An empty list is refused.
func prefixes(key string, v *[]string) ([]netip.Prefix, error) {
	if v == nil {
		return nil, nil
	}
	if len(*v) == 0 {
		return nil, model.Err("InvalidInput", "%s: empty list; omit the key instead", key)
	}
	out := make([]netip.Prefix, 0, len(*v))
	for _, s := range *v {
		s = strings.TrimSpace(s)
		if p, err := netip.ParsePrefix(s); err == nil {
			// Connections are compared as IPv4 (Access.Permits unmaps them), so
			// an IPv4-mapped range (::ffff:192.168.1.0/120) is turned into the
			// IPv4 range. A shorter one would cover more than the mapped
			// addresses and is refused.
			if p.Addr().Is4In6() {
				if p.Bits() < 96 {
					return nil, model.Err("InvalidInput", "%s: %q mixes IPv4-mapped and other IPv6 addresses; write the IPv4 range instead", key, s)
				}
				p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
			}
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(s)
		if err != nil || a.Zone() != "" {
			return nil, model.Err("InvalidInput", "%s: %q is not an address or address range", key, s)
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out, nil
}

// path resolves a configured folder like data_dir.
func (c Config) path(home, v string) (string, error) {
	if strings.TrimSpace(v) == "" || strings.IndexFunc(v, unicode.IsControl) >= 0 {
		return "", model.Err("InvalidInput", "empty path or control character")
	}
	sep := func(c byte) bool { return c == '/' || runtime.GOOS == "windows" && c == '\\' }
	if v[0] == '~' {
		if v == "~" {
			v = home
		} else if len(v) > 1 && sep(v[1]) {
			v = filepath.Join(home, v[2:])
		} else {
			return "", model.Err("InvalidInput", "~user expansion is unsupported")
		}
	}
	if runtime.GOOS == "windows" && !filepath.IsAbs(v) && (filepath.VolumeName(v) != "" || sep(v[0])) {
		return "", model.Err("InvalidInput", "drive-relative/root-relative path is unsupported")
	}
	if !filepath.IsAbs(v) {
		v = filepath.Join(filepath.Dir(c.Path), v)
	}
	return filepath.Abs(v)
}
