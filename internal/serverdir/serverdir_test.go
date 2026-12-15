package serverdir

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureCreatesOnceAndRenewChangesToken(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "server")
	a, err := Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Token) != 64 || !strings.HasPrefix(a.Fingerprint, "sha256:") {
		t.Fatal(a.Token, a.Fingerprint)
	}
	b, err := Ensure(dir)
	if err != nil || b.Token != a.Token || b.Fingerprint != a.Fingerprint {
		t.Fatal("identity regenerated", err)
	}
	n, err := RenewToken(dir)
	if err != nil || n == a.Token {
		t.Fatal(err)
	}
	if got, _ := ReadToken(dir); got != n {
		t.Fatal(got)
	}
}
