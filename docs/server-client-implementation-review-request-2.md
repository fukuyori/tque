あなたは熟練のGo開発者・システム設計レビュアーです。日本語で回答してください。

対象: ブランチ `feature/server-client` の、前回のレビュー指摘を修正したコミット `8e9e088` より後の変更（tque 1.0.0、固定サーバー方式）。コミットは `ef67080`・`5444fbc`・`8078505` と、作業ツリーの未コミットの変更（`README.md`・`README.ja.md`）。差分は `git diff 8e9e088`（作業ツリーを含む）で確認できます。
設計: `docs/server-client-design.md`。実装計画: `docs/server-client-implementation-plan.md`。実機テスト手順: `docs/manual-test-procedure.md`。
主な変更:
- インストーラーをサーバー専用に変更（`installer/tque.iss`、`scripts/build-installer.ps1`）。ログオン時の起動とインストール後の起動の選択肢、アイコン。
- `tque token show/renew` を削除し、トレイの「接続情報を表示」「トークンを再発行」に移動（`cmd/tque-server/tray_windows.go`、`internal/serverdir`、`cmd/root.go`）。
- トレイの「再起動」（設定を読み直す。`internal/server/control.go` の `Restart`）。
- `listen_tls` への接続元を制限する `allow`・`deny`（`internal/server/access.go`、`internal/config`）。
- 設定の誤りでは終了せず「停止済み（設定エラー）」で常駐し、メッセージボックスで理由を出す（`cmd/tque-server/main_windows.go`、`control.go`）。
- ログ `server.log` を90日分残す（起動時と1日1回、古い行を削除）。トレイの開始・停止・再起動を記録（`cmd/tque-server/log.go`）。
- アイコン生成 `scripts/icon/main.go`（ICOとCOFFリソース `.syso` を自作）。
- 署名 `build-release.ps1 -Sign`、クライアントZIP `scripts/package-zip.ps1`、ライセンス収集の修正 `scripts/licenses/main.go`。
- 文書: `README*.md`、`CHANGELOG.md`、`docs/user-manual*.md`、`docs/manual-test-procedure.md`、`docs/version-update-checklist.md`、設計書の追記。
依存モジュールは `~/go/pkg/mod` で読み取りのみ可（`fyne.io/systray@v1.12.2`、`golang.org/x/sys@v0.49.0` など）。

依頼:
1. 正しさの欠陥（競合状態、資源の解放漏れ、エラーの取り違え、状態遷移の誤り、ログの削除で記録を失う場合、設定の読み直しの抜け）を、具体的な操作の順序つきで指摘してください。
2. `allow`・`deny` の判定（IPv4射影アドレス、IPv6、ゾーン付きアドレス、`deny` 優先、空の配列）と、拒否した接続の扱いを確認してください。
3. インストーラー（`[Tasks]`・`[Registry]`・`[Run]`・`[Code]`、更新時とアンインストール時のサーバーの終了、選択肢をオフにした更新）を確認してください。
4. `scripts/icon` が作るICOとCOFFリソース（RT_ICON・RT_GROUP_ICON、再配置、amd64・arm64）の形式の誤りを確認してください。
5. スクリプト（`build-release.ps1`、`build-installer.ps1`、`package-zip.ps1`、`package-zip.sh`、`package-release.sh`）の誤り（失敗の見逃し、作業フォルダの後始末、署名の対象漏れ）を確認してください。
6. セキュリティ（トークンの表示とクリップボード、ログへの秘密情報の出力、ファイルのアクセス権）を確認してください。
7. 文書と実装の不一致、文書どうしの不一致（README、CHANGELOG、利用マニュアル日英、実機テスト手順、設計書）を指摘してください。
8. テストの不足を挙げてください。
9. 各指摘に重大度（致命的・高・中・低）、対象ファイルと行、問題、修正案を付けてください。確認済みの事実と推測を区別してください。

前提: 設計書で「決定」とした方針は利用者が採用したものです。その前提のもとで生じる問題を指摘してください。前提自体への異論は、別枠で理由とともに述べてください。

制約: ファイルの変更、コマンドによる書き込み、ネットワークアクセスは行わないでください。読み取りのみで行ってください（`go test` などのビルドも行わないでください）。
