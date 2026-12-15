package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"tque/internal/api"
	"tque/internal/backend"
	"tque/internal/engine"
	"tque/internal/legacyimport"
	"tque/internal/model"
	"tque/internal/serverdir"
)

func exactArgs(n int, msg string) cobra.PositionalArgs {
	return func(_ *cobra.Command, a []string) error {
		if len(a) != n {
			return usage("%s", msg)
		}
		return nil
	}
}

// addServerCommands adds request, export, import and token (§6.3).
func addServerCommands(root *cobra.Command, o Options, service func() (backend.Service, string, error)) {
	request := &cobra.Command{Use: "request <request-id>", Short: "要求IDの処理状態と結果を表示", Args: exactArgs(1, "request requires a request ID")}
	request.Long = "結果不明（終了コード3）になった要求の処理状態を照会します。\n記録も処理中もない要求は、この照会で取消済みとして登録され、以後実行されません。"
	request.Flags().Bool("json", false, "JSON形式で出力")
	request.RunE = func(c *cobra.Command, a []string) error {
		s, _, err := service()
		if err != nil {
			return err
		}
		st, err := s.Remote.Query(c.Context(), a[0])
		if err != nil {
			return backend.Convert(err)
		}
		if asJSON, _ := c.Flags().GetBool("json"); asJSON {
			enc := json.NewEncoder(c.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(st)
		}
		out := c.OutOrStdout()
		fmt.Fprintf(out, "要求ID: %s\n状態: %s\n", st.RequestID, st.State.Label())
		switch {
		case st.Result != nil:
			r := st.Result
			if r.Import != nil {
				fmt.Fprintf(out, "取り込み: %d件、最大使用番号 %d（旧データ %d、server-state.json %d）\n", r.Import.Count, r.Import.MaxUsedID, r.Import.SourceMaxUsedID, r.Import.StateMaxUsedID)
			} else {
				fmt.Fprintf(out, "結果: ID #%d、変更あり=%t\n", r.ID, r.Changed)
			}
		case st.Error != nil:
			fmt.Fprintf(out, "エラー: %s: %s\n", st.Error.Kind, st.Error.Message)
		}
		return nil
	}
	root.AddCommand(request)

	export := &cobra.Command{Use: "export [file]", Short: "全タスクをls --jsonと同じ形式で出力", Args: func(_ *cobra.Command, a []string) error {
		if len(a) > 1 {
			return usage("export takes at most one file")
		}
		return nil
	}}
	export.Long = "完了済みを含む全タスクを、ls --all --jsonと同じ形式で出力します。内部IDは含みません。\nファイルを省略すると標準出力に書きます。エクスポートしたJSONを読み込む機能はありません。"
	export.RunE = func(c *cobra.Command, a []string) error {
		s, _, err := service()
		if err != nil {
			return err
		}
		d, err := s.Read(c.Context())
		if err != nil {
			return err
		}
		rows, _ := engine.Select(d, engine.Query{All: true, Sort: "id", Today: o.Now().Format("2006-01-02")})
		var w io.Writer = c.OutOrStdout()
		if len(a) == 1 {
			f, err := os.OpenFile(a[0], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if err != nil {
				return model.Err("InvalidInput", "export: %v", err)
			}
			defer f.Close()
			w = f
		}
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(rows)
	}
	root.AddCommand(export)

	imp := &cobra.Command{Use: "import <folder>", Short: "旧形式のデータを未初期化のDBへ取り込む", Args: exactArgs(1, "import requires the old data folder")}
	imp.Long = "旧バージョンのtqueのデータフォルダ（tasks.jsonのあるフォルダ）を読み、サーバーの未初期化のDBへ取り込みます。\n旧ファイルは変更しません。取り込む前に、全PCで旧バージョンを終了し、旧データを更新した各PCで旧バージョンを1回起動して復旧を済ませ、同期の完了を確認してください。"
	imp.RunE = func(c *cobra.Command, a []string) error {
		src, err := legacyimport.Read(a[0])
		if err != nil {
			return err
		}
		s, _, err := service()
		if err != nil {
			return err
		}
		req := api.ImportRequest{HighID: src.HighID}
		for _, t := range src.Tasks {
			req.Tasks = append(req.Tasks, api.FromModel(t))
		}
		st, err := s.Remote.Import(c.Context(), req)
		if err != nil {
			return backend.Convert(err)
		}
		if err := backend.StatusError(st); err != nil {
			return err
		}
		r := st.Result.Import
		_, err = fmt.Fprintf(c.OutOrStdout(), "取り込みました: %d件\n最大使用番号: %d（旧データ由来 %d、server-state.json %d）\n要求ID: %s\n", r.Count, r.MaxUsedID, r.SourceMaxUsedID, r.StateMaxUsedID, st.RequestID)
		return err
	}
	root.AddCommand(imp)

	token := &cobra.Command{Use: "token", Short: "接続情報（トークンとフィンガープリント）の表示・再発行。サーバーPCでのみ動作"}
	show := &cobra.Command{Use: "show", Short: "トークンとフィンガープリントを表示", Args: exactArgs(0, "token show takes no arguments")}
	show.RunE = func(c *cobra.Command, _ []string) error {
		dir, err := o.ServerDir()
		if err != nil {
			return err
		}
		id, err := serverdir.Load(dir)
		if err != nil {
			return model.Err("NotFound", "no tque server has been set up on this PC (%v)", err)
		}
		_, err = fmt.Fprintf(c.OutOrStdout(), "token: %s\nfingerprint: %s\n", id.Token, id.Fingerprint)
		return err
	}
	renew := &cobra.Command{Use: "renew", Short: "トークンを再発行（古いトークンは直ちに無効）", Args: exactArgs(0, "token renew takes no arguments")}
	renew.RunE = func(c *cobra.Command, _ []string) error {
		dir, err := o.ServerDir()
		if err != nil {
			return err
		}
		if _, err := serverdir.Load(dir); err != nil {
			return model.Err("NotFound", "no tque server has been set up on this PC (%v)", err)
		}
		t, err := serverdir.RenewToken(dir)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(c.OutOrStdout(), "token: %s\n各クライアントの設定のtokenを更新してください\n", t)
		return err
	}
	token.AddCommand(show, renew)
	root.AddCommand(token)
}
