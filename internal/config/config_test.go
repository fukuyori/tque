package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestConfig(t *testing.T) {
	home := t.TempDir()
	c, e := Load(home)
	if e != nil || c.DataDir != filepath.Join(home, ".tque") {
		t.Fatal(c, e)
	}
	if _, e := os.Stat(c.DataDir); !os.IsNotExist(e) {
		t.Fatal("read created directory")
	}
	if e := os.Mkdir(c.DataDir, 0700); e != nil {
		t.Fatal(e)
	}
	for _, b := range []string{`{}`, `{"data_dir":"data 日本語"}`, "\xef\xbb\xbf" + `{"data_dir":"~/tasks"}`} {
		if e := os.WriteFile(c.Path, []byte(b), 0600); e != nil {
			t.Fatal(e)
		}
		v, e := Load(home)
		if e != nil || !filepath.IsAbs(v.DataDir) {
			t.Fatal(v, e)
		}
	}
	for _, b := range []string{`null`, `[]`, `{"data_dir":null}`, `{"data_dir":""}`, `{"data_dir":" "}`, `{"other":1}`, `{"data_dir":"a","data_dir":"b"}`, `{} {}`, `{"data_dir":"~other/tasks"}`} {
		_ = os.WriteFile(c.Path, []byte(b), 0600)
		if _, e := Load(home); e == nil {
			t.Fatal("accepted", b)
		}
	}
	if runtime.GOOS == "windows" {
		for _, b := range []string{`{"data_dir":"D:tasks"}`, `{"data_dir":"\\tasks"}`} {
			_ = os.WriteFile(c.Path, []byte(b), 0600)
			if _, e := Load(home); e == nil {
				t.Fatal(b)
			}
		}
	}
}

func TestAllowDeny(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".tque")
	if e := os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "config.json")
	write := func(b string) {
		if e := os.WriteFile(path, []byte(b), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write(`{"allow":["192.168.1.0/24","10.0.0.5","fd00::/8","192.168.2.9/24"],"deny":["192.168.1.50"]}`)
	c, e := Load(home)
	if e != nil {
		t.Fatal(e)
	}
	got := fmt.Sprint(c.Allow, c.Deny)
	if got != "[192.168.1.0/24 10.0.0.5/32 fd00::/8 192.168.2.0/24] [192.168.1.50/32]" {
		t.Fatal(got)
	}
	// IPv4-mapped ranges become IPv4 ranges, because peers are compared as IPv4.
	write(`{"deny":["::ffff:192.168.1.50/128","::ffff:10.0.0.0/104","::ffff:192.168.1.50"]}`)
	if c, e = Load(home); e != nil || fmt.Sprint(c.Deny) != "[192.168.1.50/32 10.0.0.0/8 192.168.1.50/32]" {
		t.Fatal(c.Deny, e)
	}
	write(`{}`)
	if c, e := Load(home); e != nil || c.Allow != nil || c.Deny != nil {
		t.Fatal(c, e)
	}
	for _, b := range []string{`{"allow":[]}`, `{"deny":[]}`, `{"allow":["192.168.1.0/33"]}`, `{"allow":["host.local"]}`, `{"deny":[""]}`, `{"allow":"192.168.1.0/24"}`, `{"allow":null}`, `{"deny":["fe80::1%eth0"]}`, `{"deny":["::ffff:0:0/95"]}`} {
		write(b)
		if _, e := Load(home); e == nil {
			t.Fatal("accepted", b)
		}
	}
}
