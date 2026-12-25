package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/spf13/cobra"
	"io"
	"os"
	"strings"
	"time"
	"tque/internal/backend"
	"tque/internal/client"
	"tque/internal/config"
	"tque/internal/engine"
	"tque/internal/model"
	"tque/internal/serverdir"
)

type Options struct {
	Version string
	Home    func() (string, error)
	Now     func() time.Time
	// RunTUI receives the normalized --root value, or "" for all tasks.
	// collapseDone (--collapse-done) is only set together with a root.
	RunTUI func(ctx context.Context, s backend.Service, location, root string, collapseDone bool) error
	// Connect opens the server connection. server is --server or
	// TQUE_SERVER ("" for the configured default). Tests replace it.
	Connect func(c config.Config, server string) (backend.Service, error)
	// ServerDir is the server's private folder (token, certificate).
	ServerDir func() (string, error)
}
type usageError struct{ error }

func usage(format string, args ...any) error { return usageError{fmt.Errorf(format, args...)} }
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var u usageError
	if errors.As(err, &u) {
		return 2
	}
	var notSent *client.NotSentError
	if errors.As(err, &notSent) {
		return 4
	}
	var e *model.Error
	if errors.As(err, &e) && e.Kind == "CommitUncertain" {
		return 3
	}
	return 1
}

// connect is the default Options.Connect: it resolves the target (§8.1) and
// reads the local server's token on the server PC (§8.4).
func connect(o Options) func(config.Config, string) (backend.Service, error) {
	return func(c config.Config, server string) (backend.Service, error) {
		local := func() (string, error) {
			dir, err := o.ServerDir()
			if err != nil {
				return "", err
			}
			return serverdir.ReadToken(dir)
		}
		t, err := client.Resolve(c, server, local)
		if err != nil {
			return backend.Service{}, err
		}
		cl, err := client.New(t, o.Version)
		if err != nil {
			return backend.Service{}, err
		}
		return backend.Service{Remote: cl, Clock: o.Now, Location: t.URL}, nil
	}
}

func New(o Options) *cobra.Command {
	if o.Home == nil {
		o.Home = os.UserHomeDir
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.ServerDir == nil {
		o.ServerDir = serverdir.Dir
	}
	if o.Connect == nil {
		o.Connect = connect(o)
	}
	var forceTUI bool
	var serverFlag string
	root := &cobra.Command{Use: "tque", Short: "階層・依存関係・進捗を管理するタスクキュー", Version: o.Version, SilenceUsage: true, SilenceErrors: true, CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true}}
	root.Long = "階層・依存関係・進捗を管理するタスクキュー。\n引数なしでTUIを起動します。最上位（第一階層）のタスクはnewproject、子タスクはadd --parent IDで作成します。"
	root.Example = "  tque newproject \"リリース準備\" --due +7d\n  tque add \"保存処理を実装\" --parent 1\n  tque -r 1 -c\n  tque ls -r 1 --tree"
	root.PersistentFlags().BoolVar(&forceTUI, "tui", false, "TUIを起動（サブコマンドとの併用不可）")
	root.PersistentFlags().StringVar(&serverFlag, "server", "", "接続先（設定のservers名またはURL。環境変数TQUE_SERVERでも指定可）")
	root.Args = func(_ *cobra.Command, args []string) error {
		if len(args) > 0 {
			return usage("unknown command %q", args[0])
		}
		return nil
	}
	root.SetFlagErrorFunc(func(_ *cobra.Command, e error) error { return usage("%v", e) })
	root.Flags().StringP("root", "r", "", "起点タスクのIDまたはタイトル（その子孫だけを表示）")
	root.Flags().BoolP("collapse-done", "c", false, "--root（-r）必須。起動時に完了したタスクの下を折り畳んで表示")
	rootValue := func(c *cobra.Command) (string, error) {
		if !c.Flags().Changed("root") {
			return "", nil
		}
		raw, _ := c.Flags().GetString("root")
		v, e := engine.RootValue(raw)
		if e != nil {
			return "", usage("%v", e)
		}
		return v, nil
	}
	service := func() (backend.Service, string, error) {
		home, e := o.Home()
		if e != nil {
			return backend.Service{}, "", model.Err("ConfigError", "home: %v", e)
		}
		c, e := config.Load(home)
		if e != nil {
			return backend.Service{}, "", e
		}
		target := serverFlag
		if target == "" {
			target = os.Getenv("TQUE_SERVER")
		}
		s, e := o.Connect(c, target)
		if e != nil {
			return backend.Service{}, "", e
		}
		return s, s.Location, nil
	}
	root.RunE = func(c *cobra.Command, args []string) error {
		if len(args) > 0 {
			return usage("unknown command %q", args[0])
		}
		rv, e := rootValue(c)
		if e != nil {
			return e
		}
		collapseDone, _ := c.Flags().GetBool("collapse-done")
		if collapseDone && rv == "" {
			return usage("--collapse-done requires --root")
		}
		if o.RunTUI == nil {
			return model.Err("InvalidInput", "TUI runner is unavailable")
		}
		s, path, e := service()
		if e != nil {
			return e
		}
		s.Reload = true
		return o.RunTUI(c.Context(), s, path, rv, collapseDone)
	}
	root.PersistentPreRunE = func(c *cobra.Command, _ []string) error {
		if forceTUI && c != root {
			return usage("--tui cannot be combined with a subcommand")
		}
		return nil
	}
	for _, op := range []string{"newproject", "add", "edit", "done", "undone", "rm"} {
		creating := op == "newproject" || op == "add"
		c := &cobra.Command{Use: op + " <id>", Short: map[string]string{"newproject": "最上位のタスクを作成", "add": "子タスクを追加（--parent必須）", "edit": "属性を編集", "done": "完了にする", "undone": "未完了に戻す", "rm": "タスクを削除"}[op]}
		if creating {
			c.Use = op + " <title>"
			if op == "add" {
				c.Use += " --parent ID"
				c.Long = "指定した親の下に子タスクを作成します。--parent IDは必須です。\n最上位（第一階層）のタスクを作成するにはnewprojectを使用してください。"
				c.Example = "  tque add \"保存処理\" --parent 1\n  tque add \"実装\" --parent 2 -p 50\n  tque add \"結合テスト\" --parent 2 --dep 3"
			} else {
				c.Long = "最上位（第一階層）の親を持たないタスクを作成します。\n--parentは指定できません。開始日・期日・進捗・依存先・備考はaddと同じように指定できます。\n子タスクを作成するにはadd --parent IDを使用してください。"
				c.Example = "  tque newproject \"リリース準備\" --due +7d\n  tque newproject \"調査\" --note-file memo.txt"
			}
		}
		c.Args = func(_ *cobra.Command, a []string) error {
			if len(a) != 1 {
				return usage("exactly one argument is required")
			}
			return nil
		}
		if creating || op == "edit" {
			if op != "newproject" {
				parentHelp := "親タスクのID（子孫も一緒に移動）"
				if op == "add" {
					parentHelp = "親タスクのID（必須。最上位の作成にはnewprojectを使用）"
				}
				c.Flags().String("parent", "", parentHelp)
			}
			attributeFlags(c, op == "edit")
		}
		if op == "rm" {
			c.Flags().Bool("cascade", false, "子孫も削除")
		}
		c.RunE = func(c *cobra.Command, a []string) error {
			if op == "add" && !c.Flags().Changed("parent") {
				return usage("add requires --parent ID; use newproject to create a top-level task")
			}
			r := engine.Request{Op: op}
			if creating {
				r.Op = "add"
				r.Patch.Title = &a[0]
			} else {
				id, e := engine.ID(a[0])
				if e != nil {
					return usage("%v", e)
				}
				r.ID = id
			}
			if creating || op == "edit" {
				p, e := parsePatch(c, creating)
				if e != nil {
					return e
				}
				if creating {
					p.Title = &a[0]
				}
				r.Patch = p
			}
			if op == "rm" {
				r.Cascade, _ = c.Flags().GetBool("cascade")
			}
			s, _, e := service()
			if e != nil {
				return e
			}
			res, e := s.Execute(c.Context(), nil, r)
			return reportResult(c.OutOrStdout(), r, res, e)
		}
		root.AddCommand(c)
	}
	renumber := &cobra.Command{Use: "renumber <id> <new-id>", Short: "表示用IDを付け直す", Args: func(_ *cobra.Command, a []string) error {
		if len(a) != 2 {
			return usage("renumber requires an ID and a new ID")
		}
		return nil
	}, RunE: func(c *cobra.Command, a []string) error {
		from, err := engine.ID(a[0])
		if err != nil {
			return usage("%v", err)
		}
		to, err := engine.ID(a[1])
		if err != nil {
			return usage("%v", err)
		}
		s, _, err := service()
		if err != nil {
			return err
		}
		r := engine.Request{Op: "renumber", ID: from, NewID: to}
		res, err := s.Execute(c.Context(), nil, r)
		return reportResult(c.OutOrStdout(), r, res, err)
	}}
	root.AddCommand(renumber)
	list := &cobra.Command{Use: "ls", Short: "タスク一覧", Args: func(_ *cobra.Command, a []string) error {
		if len(a) > 0 {
			return usage("ls takes no arguments")
		}
		return nil
	}}
	list.Long = "未完了のタスクを一覧表示します。--allで完了済みも含め、--root（-r）で指定したタスクと子孫に絞り込みます。\n--collapse-done（-c）はTUI起動専用のため指定できません。"
	list.Example = "  tque ls --all --tree\n  tque ls -r 1 --hide-done\n  tque ls --ready --json"
	for _, f := range []struct{ name, help string }{
		{"all", "完了済みのタスクも表示"},
		{"tree", "親子関係をツリー表示（--jsonとの併用不可）"},
		{"blocked", "未完了の依存先があるタスクを表示（--readyとの併用不可）"},
		{"json", "JSON形式で出力（--treeとの併用不可）"},
		{"due-today", "期日が今日以前の未完了タスクを表示"},
		{"overdue", "期日が今日より前の未完了タスクを表示"},
		{"ready", "未完了の依存先がなく開始日を迎えた未完了タスクを表示（開始日なしも対象）"},
	} {
		list.Flags().Bool(f.name, false, f.help)
	}
	list.Flags().String("search", "", "タイトルの部分一致検索")
	list.Flags().Bool("hide-done", false, "完了タスクを除外（--allより優先）")
	list.Flags().StringP("root", "r", "", "起点タスクのIDまたはタイトル（その子孫だけを表示）")
	list.Flags().String("sort", "id", "id、due または name")
	_ = list.RegisterFlagCompletionFunc("sort", fixed("id", "due", "name"))
	list.RunE = func(c *cobra.Command, _ []string) error {
		b := func(n string) bool { v, _ := c.Flags().GetBool(n); return v }
		str := func(n string) string { v, _ := c.Flags().GetString(n); return v }
		q := engine.Query{All: b("all"), Tree: b("tree"), Blocked: b("blocked"), DueToday: b("due-today"), Overdue: b("overdue"), Ready: b("ready"), Search: str("search"), Sort: str("sort"), Today: o.Now().Format(time.DateOnly)}
		if b("hide-done") {
			q.All = false
		}
		if q.Tree && b("json") {
			return usage("--tree and --json cannot be combined")
		}
		if q.Blocked && q.Ready {
			return usage("--blocked and --ready cannot be combined")
		}
		if q.Sort != "id" && q.Sort != "due" && q.Sort != "name" {
			return usage("--sort must be id, due or name")
		}
		rv, e := rootValue(c)
		if e != nil {
			return e
		}
		s, _, e := service()
		if e != nil {
			return e
		}
		d, e := s.Read(c.Context())
		if e != nil {
			return e
		}
		if rv != "" {
			candidates := engine.RootCandidates(d, rv)
			switch len(candidates) {
			case 0:
				return model.Err("NotFound", "no task matches --root %q", rv)
			case 1:
				q.Root = candidates[0].ID
			default:
				return model.Err("InvalidInput", "--root %q matches %d tasks; specify an ID: %s", rv, len(candidates), engine.FormatRootCandidates(d, candidates))
			}
		}
		rows, _ := engine.Select(d, q)
		if b("json") {
			enc := json.NewEncoder(c.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(rows)
		}
		if len(rows) == 0 {
			_, e = fmt.Fprintln(c.OutOrStdout(), "対象なし")
			return e
		}
		prefixes := treePrefixes(rows)
		for i, v := range rows {
			if q.Tree && engine.TreeGap(rows, i) {
				if _, e = fmt.Fprintln(c.OutOrStdout()); e != nil {
					return e
				}
			}
			prefix := ""
			if q.Tree {
				prefix = prefixes[v.ID]
			}
			if _, e = fmt.Fprintln(c.OutOrStdout(), prefix+FormatTask(v)); e != nil {
				return e
			}
		}
		return nil
	}
	root.AddCommand(list)
	show := &cobra.Command{Use: "show <id>", Short: "タスクの詳細と備考を表示", Args: func(_ *cobra.Command, a []string) error {
		if len(a) != 1 {
			return usage("exactly one argument is required")
		}
		return nil
	}}
	show.Flags().Bool("json", false, "json")
	show.RunE = func(c *cobra.Command, a []string) error {
		id, e := engine.ID(a[0])
		if e != nil {
			return usage("%v", e)
		}
		s, _, e := service()
		if e != nil {
			return e
		}
		d, e := s.Read(c.Context())
		if e != nil {
			return e
		}
		v, ok := engine.Views(d)[id]
		if !ok {
			return model.Err("NotFound", "task #%d", id)
		}
		if asJSON, _ := c.Flags().GetBool("json"); asJSON {
			enc := json.NewEncoder(c.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(v)
		}
		_, e = fmt.Fprint(c.OutOrStdout(), formatDetail(v))
		return e
	}
	root.AddCommand(show)
	completion := &cobra.Command{Use: "completion <powershell|bash|zsh|fish>", Short: "シェル補完を生成", ValidArgs: []string{"powershell", "bash", "zsh", "fish"}, Args: func(_ *cobra.Command, a []string) error {
		if len(a) != 1 {
			return usage("specify one shell")
		}
		return nil
	}, RunE: func(c *cobra.Command, a []string) error {
		switch a[0] {
		case "powershell":
			return root.GenPowerShellCompletionWithDesc(c.OutOrStdout())
		case "bash":
			return root.GenBashCompletionV2(c.OutOrStdout(), true)
		case "zsh":
			return root.GenZshCompletion(c.OutOrStdout())
		case "fish":
			return root.GenFishCompletion(c.OutOrStdout(), true)
		}
		return usage("unsupported shell %q", a[0])
	}}
	root.AddCommand(completion)
	addServerCommands(root, o, service)
	return root
}

func fixed(values ...string) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		return values, cobra.ShellCompDirectiveNoFileComp
	}
}
func attributeFlags(c *cobra.Command, edit bool) {
	if edit {
		c.Flags().StringP("title", "t", "", "タイトル")
	}
	c.Flags().StringP("start", "s", "", "開始日")
	c.Flags().String("start-at", "", "開始日時（RFC3339、例: 2026-12-14T09:00:00+09:00）")
	c.Flags().String("registrant", "", "登録者")
	c.Flags().String("assignee", "", "担当者")
	c.Flags().StringP("due", "d", "", "期日")
	c.Flags().StringP("progress", "p", "", "0..100 または auto")
	c.Flags().StringArray("dep", nil, "依存先のID（カンマ区切り・繰返し可）")
	c.Flags().StringP("note", "n", "", "備考")
	c.Flags().String("note-file", "", "備考を読み込むUTF-8ファイル（- は標準入力）")
	_ = c.RegisterFlagCompletionFunc("progress", fixed("auto"))
	if edit {
		for _, f := range []string{"dep", "start", "due", "note"} {
			_ = c.RegisterFlagCompletionFunc(f, fixed("none"))
		}
	}
}
func parsePatch(c *cobra.Command, add bool) (engine.Patch, error) {
	p := engine.Patch{}
	f := c.Flags()
	for _, item := range []struct {
		name string
		dst  **string
	}{{"title", &p.Title}, {"progress", &p.Progress}, {"start", &p.Start}, {"due", &p.Due}, {"start-at", &p.StartAt}, {"registrant", &p.Registrant}, {"assignee", &p.Assignee}} {
		if !f.Changed(item.name) {
			continue
		}
		v, _ := f.GetString(item.name)
		if (item.name == "start" || item.name == "due") && v == "none" {
			if add {
				return p, usage("none is only valid with edit")
			}
			v = ""
		}
		*item.dst = &v
	}
	if f.Changed("parent") {
		p.ParentSet = true
		v, _ := f.GetString("parent")
		if v == "none" && !add {
		} else {
			id, e := engine.ID(v)
			if e != nil {
				return p, usage("%v", e)
			}
			p.Parent = &id
		}
	}
	if f.Changed("dep") {
		p.DepsSet = true
		vals, _ := f.GetStringArray("dep")
		if len(vals) == 1 && vals[0] == "none" && !add {
			p.Deps = []int64{}
		} else {
			for _, v := range vals {
				for _, part := range strings.Split(v, ",") {
					id, e := engine.ID(part)
					if e != nil {
						return p, usage("%v", e)
					}
					p.Deps = append(p.Deps, id)
				}
			}
		}
	}
	if f.Changed("note") && f.Changed("note-file") {
		return p, usage("--note and --note-file cannot be combined")
	}
	if f.Changed("note") {
		v, _ := f.GetString("note")
		if v == "none" {
			if add {
				return p, usage("none is only valid with edit")
			}
			v = ""
		}
		p.Note = &v
	}
	if f.Changed("note-file") {
		v, e := readNoteFile(c)
		if e != nil {
			return p, e
		}
		p.Note = &v
	}
	if !add && p.Empty() {
		return p, usage("edit requires at least one attribute flag")
	}
	return p, nil
}

// readNoteFile returns the text of --note-file; "-" reads standard input.
func readNoteFile(c *cobra.Command) (string, error) {
	path, _ := c.Flags().GetString("note-file")
	var b []byte
	var e error
	if path == "-" {
		b, e = io.ReadAll(c.InOrStdin())
	} else {
		b, e = os.ReadFile(path)
	}
	if e != nil {
		return "", model.Err("InvalidInput", "read note file: %v", e)
	}
	return string(b), nil
}

// formatDetail is the output of show: the ls line, the attributes ls omits
// and the note.
func formatDetail(v engine.View) string {
	parent := "なし"
	if v.ParentID != nil {
		parent = fmt.Sprintf("#%d", *v.ParentID)
	}
	deps := []string{}
	for _, id := range v.DependsOn {
		deps = append(deps, fmt.Sprintf("#%d", id))
	}
	if len(deps) == 0 {
		deps = []string{"なし"}
	}
	s := FormatTask(v) + "\n"
	s += fmt.Sprintf("開始: %s\n開始日時: %s\n期日: %s\n登録者: %s\n担当者: %s\n親: %s\n依存: %s\n作成: %s\n更新: %s\n完了: %s\n", v.StartDate, v.StartAt, v.DueDate, v.Registrant, v.Assignee, parent, strings.Join(deps, ", "), v.CreatedAt, v.UpdatedAt, v.CompletedAt)
	if v.Note != "" {
		s += "\n備考:\n" + v.Note + "\n"
	}
	return s
}

func FormatTask(v engine.View) string {
	status := "[ ]"
	if v.Status == "done" {
		status = "[x]"
	}
	s := fmt.Sprintf("%d %s %s", v.ID, status, v.Title)
	if v.Context {
		s += " [context]"
	}
	if v.ProgressMode == "manual" {
		s += " [manual]"
	}
	if v.Note != "" {
		s += " [note]"
	}
	s += fmt.Sprintf(" [%s%s %d%%]", strings.Repeat("#", v.EffectiveProgress/10), strings.Repeat(".", 10-v.EffectiveProgress/10), v.EffectiveProgress)
	if v.StartDate != "" || v.DueDate != "" {
		s += " " + v.StartDate + " -> " + v.DueDate
	}
	if v.Blocked {
		ids := []string{}
		for _, id := range v.BlockedBy {
			ids = append(ids, fmt.Sprintf("#%d", id))
		}
		s += " (blocked by " + strings.Join(ids, ", ") + ")"
	}
	return s
}

func treePrefixes(rows []engine.View) map[int64]string { return engine.TreePrefixes(rows) }

// Report a confirmed commit even if subsequent lock cleanup failed. Keep the
// error so callers see a nonzero exit, but never hide the assigned task ID.
func reportResult(w io.Writer, r engine.Request, res engine.Result, err error) error {
	if err != nil && !res.Changed {
		return err
	}
	return errors.Join(printResult(w, r, res), err)
}

func printResult(w io.Writer, r engine.Request, res engine.Result) error {
	var s string
	if !res.Changed {
		s = fmt.Sprintf("[=] Unchanged task #%d", res.ID)
	} else {
		switch r.Op {
		case "renumber":
			s = "[*] Renumbered: " + engine.FormatIDChanges(res.Renumbered)
		case "add":
			title := ""
			if r.Patch.Title != nil {
				title, _ = engine.Title(*r.Patch.Title)
			}
			for _, t := range res.Document.Tasks {
				if t.ID == res.ID {
					title = t.Title
					break
				}
			}
			kind := "task"
			if r.Patch.Parent == nil { // tque newproject
				kind = "new project"
			}
			s = fmt.Sprintf("[+] Created %s #%d: %s", kind, res.ID, title)
		case "edit":
			s = fmt.Sprintf("[*] Updated task #%d", res.ID)
		case "done":
			s = fmt.Sprintf("[x] Completed task #%d", res.ID)
		case "undone":
			s = fmt.Sprintf("[ ] Reopened task #%d", res.ID)
		case "rm":
			ids := []string{}
			for _, id := range res.Removed {
				ids = append(ids, fmt.Sprintf("#%d", id))
			}
			s = fmt.Sprintf("[-] Removed %d task(s): %s", len(ids), strings.Join(ids, ", "))
		}
	}
	_, e := fmt.Fprintln(w, s)
	return e
}
