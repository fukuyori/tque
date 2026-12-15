あなたは熟練のGo開発者・システム設計レビュアーです。日本語で回答してください。

対象: ブランチ `feature/server-client` のコミット `f2a9134`（tque 1.0.0、固定サーバー方式の実装）。差分は `git diff 2d52587 f2a9134` で確認できます。
設計: `docs/server-client-design.md`（第3版）。実装計画と進捗: `docs/server-client-implementation-plan.md`（§7）。検証記録: `docs/implementation-status.md` の1.0.0の節。
主なコード: `internal/sqlstore`、`internal/server`（`core.go` の書き込みトランザクション §4.6、`server.go`、`control.go`、`http.go`）、`internal/serverstate`、`internal/backup`、`internal/serverdir`、`internal/fsutil`、`internal/client`、`internal/backend`、`internal/api`、`internal/storage`（取り込み用の読み込み）、`internal/legacyimport`、`internal/tui/model.go`、`cmd/root.go`、`cmd/server.go`、`cmd/tque-server/`、`installer/tque.iss`、`scripts/build-release.*`、`scripts/build-installer.ps1`。
依存モジュールは `~/go/pkg/mod` で読み取りのみ可（`modernc.org/sqlite@v1.64.0`、`fyne.io/systray@v1.12.2`、`golang.org/x/sys@v0.49.0`）。

依頼:
1. 実装が設計書の「決定」と一致しているかを確認し、不一致を指摘してください。特に、§4.6の書き込みトランザクション（要求IDの重複排除、SAVEPOINT、最大使用番号の予約とコミットの順序、失敗の記録）、§5.2の要求の状態（取消済みの記録、確認不能、期限切れ）、§10.3のDB世代の判定、§9.1の停止の状態遷移と失敗からの復帰、§9.2の `--quit` とインストーラー、§8の接続先の解決・認証・ピン留め、§11のインポートの拒否条件と照合。
2. 正しさの欠陥（データの損失・二重適用・番号の再利用・競合状態・デッドロック・資源の解放漏れ・エラーの取り違え・終了コード3と4の誤分類）を、具体的な再現手順や操作の順序つきで指摘してください。
3. セキュリティ上の問題（トークンの扱い、TLSのピン留め、ループバック判定、ファイルのアクセス権、ログへの秘密情報の出力）を指摘してください。
4. テストの不足（設計書§15の検証項目のうち、自動テストで確認されていないもの）を挙げてください。
5. 文書（`docs/user-manual*.md`、`README*.md`、`CHANGELOG.md`）と実装の不一致を指摘してください。
6. 各指摘に重大度（致命的・高・中・低）、対象ファイルと行、問題、修正案を付けてください。確認済みの事実と推測を区別してください。

前提: 設計書で「決定」とした方針は利用者が採用したものです。その前提のもとで生じる問題を指摘してください。前提自体への異論は、別枠で理由とともに述べてください。

制約: ファイルの変更、コマンドによる書き込み、ネットワークアクセスは行わないでください。読み取りのみで行ってください（`go test` などのビルドも行わないでください）。
