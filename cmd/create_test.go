package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"tque/internal/engine"
)

func TestCreateCommands(t *testing.T) {
	h := t.TempDir()
	if out, err := run(h, "newproject", "Root"); err != nil || !strings.Contains(out, "[+] Created new project #1: Root\n") {
		t.Fatal(out, err)
	}
	for _, op := range []string{"newproject", "add"} {
		args := []string{op, op, "-s", "today", "-d", "+3d", "-p", "20", "-n", "memo"}
		if op == "newproject" { args = append(args,"--dep","1") }
		if op == "add" {
			args = append(args, "--parent", "1")
		}
		out, err := run(h, args...)
		if err != nil || strings.Contains(out, "Created new project #") != (op == "newproject") || strings.Contains(out, "Created task #") != (op == "add") {
			t.Fatal(out, err)
		}
	}
	for _, tc := range []struct{ op, flag string }{{"newproject", "--note-file"}, {"add", "--note-file"}} {
		args := []string{tc.op, "From input", tc.flag, "-"}
		if tc.op == "add" {
			args = append(args, "--parent", "1")
		}
		if out, err := runInput(h, "stdin memo\n", args...); err != nil {
			t.Fatal(out, err)
		}
	}
	file := filepath.Join(t.TempDir(), "memo.txt")
	if err := os.WriteFile(file, []byte("file memo"), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(h, "newproject", "From file", "--note-file", file); err != nil {
		t.Fatal(out, err)
	}
	for _, tc := range []struct {
		id, note string
		child    bool
	}{{"2", "memo", false}, {"3", "memo", true}, {"4", "stdin memo", false}, {"5", "stdin memo", true}, {"6", "file memo", false}} {
		out, err := run(h, "show", tc.id, "--json")
		var v engine.View
		if err != nil || json.Unmarshal([]byte(out), &v) != nil || v.Note != tc.note || (v.ParentID != nil) != tc.child {
			t.Fatal(out, err)
		}
		if tc.child && *v.ParentID != 1 {
			t.Fatal(v)
		}
		if tc.id == "2" || tc.id == "3" {
			if v.StartDate != "2026-10-21" || v.DueDate != "2026-10-24" || v.Progress != 20 || (tc.id=="2" && (len(v.DependsOn)!=1 || v.DependsOn[0]!=1)) || (tc.id=="3" && len(v.DependsOn)!=0) {
				t.Fatal(v)
			}
		}
	}
	before, err := run(h, "ls", "--all", "--json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		code int
	}{
		{[]string{"add", "Missing"}, 2},
		{[]string{"add", "Invalid", "--parent", "none"}, 2},
		{[]string{"add", "Invalid", "--parent", "0"}, 2},
		{[]string{"add", "Invalid", "--parent", ""}, 2},
		{[]string{"add", "Missing parent", "--parent", "999"}, 1},
		{[]string{"newproject", "Invalid", "--parent", "1"}, 2},
	} {
		if out, err := run(h, tc.args...); ExitCode(err) != tc.code {
			t.Fatal(tc.args, out, err)
		}
	}
	if after, err := run(h, "ls", "--all", "--json"); err != nil || after != before {
		t.Fatal("rejected creation changed tasks", after, err)
	}
}

func TestCreateUsageBeforeIO(t *testing.T) {
	for _, args := range [][]string{{"add", "Missing"}, {"add", "Missing", "--note-file", "-"}, {"add", "Missing", "--note-file", "missing.txt"}} {
		c := New(Options{Connect: testConnect, Home: func() (string, error) {
			t.Fatal("missing parent must be rejected before loading configuration")
			return "", nil
		}})
		c.SetIn(rejectCreateInput{t})
		c.SetArgs(args)
		err := c.ExecuteContext(context.Background())
		if ExitCode(err) != 2 || !strings.Contains(err.Error(), "newproject") || !strings.Contains(err.Error(), "--parent") {
			t.Fatal(args, err)
		}
	}
}

type rejectCreateInput struct{ t *testing.T }

func (r rejectCreateInput) Read([]byte) (int, error) {
	r.t.Fatal("missing parent must be rejected before reading stdin")
	return 0, nil
}

func TestCreateHelp(t *testing.T) {
	for _, op := range []string{"newproject", "add"} {
		c := New(Options{Connect: testConnect, Home: func() (string, error) {
			t.Fatal("help must not load configuration")
			return "", nil
		}})
		out := &bytes.Buffer{}
		c.SetOut(out)
		c.SetArgs([]string{op, "--help"})
		if err := c.ExecuteContext(context.Background()); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "--note-file") {
			t.Fatal(out.String())
		}
		command, _, err := c.Find([]string{op})
		if err != nil || (command.Flags().Lookup("parent") != nil) != (op == "add") {
			t.Fatal(op, err)
		}
		if !strings.Contains(out.String(), "tque "+op+" \"") || !strings.Contains(out.String(), "第一階層") {
			t.Fatal(out.String())
		}
		if op == "add" && !strings.Contains(out.String(), "必須") {
			t.Fatal(out.String())
		}
	}
}
