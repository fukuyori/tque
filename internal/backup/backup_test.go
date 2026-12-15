package backup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tque/internal/sqlstore"
)

func TestRunRotatesAndVerifies(t *testing.T) {
	dir := t.TempDir()
	s, err := sqlstore.Open(context.Background(), filepath.Join(dir, "tque.db"), sqlstore.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	bdir := filepath.Join(dir, "backup")
	base := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	var first string
	for i := range Keep + 3 {
		p, err := Run(context.Background(), s.DB(), bdir, base.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = p
		}
	}
	gens, _ := Generations(bdir)
	if len(gens) != Keep {
		t.Fatal(len(gens))
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatal("oldest generation kept")
	}
	ents, _ := os.ReadDir(bdir)
	if len(ents) != Keep {
		t.Fatal("temporary files left", len(ents))
	}
	b, err := sqlstore.Open(context.Background(), filepath.Join(bdir, gens[len(gens)-1]), sqlstore.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	m1, _ := s.ReadMeta(context.Background())
	m2, _ := b.ReadMeta(context.Background())
	if m1 != m2 {
		t.Fatal(m1, m2)
	}
}
