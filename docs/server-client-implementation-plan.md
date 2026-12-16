# 固定サーバー方式の実装計画

作成日: 2026-12-15

状態: 段階0〜11を実施（2026-12-15）。実機での確認が残る項目は§7。進捗は§7。

対象設計: [固定サーバー方式による複数PC共有の設計](server-client-design.md)（第3版）。本書の「§」は、特に断りがない限り設計書の節番号を指す。

作業ブランチ: `feature/server-client`

## 1. 方針

- 段階ごとに、ビルドとテストが通る状態でコミットする。コミットとプッシュは、利用者の指示があったときだけ行う。
- 依存の向きは `cmd`・`tui` → `backend`（抽象）→ `client`（HTTP）→ サーバー → `engine` とする。`engine` の操作ロジック（`Apply`・`Removal`・`Validate`・`Renumber`）は、サーバー側でだけ実行する。
- 既存の `internal/storage` は、移行時の旧形式の読み込み（§11.2）にだけ使う。書き込みの経路は最後の段階で削除する。
- テストは `go test ./...` で実行する。
- 配布物（ZIP・インストーラー）の作成と署名は、利用者が `-Sign` 付きで行う。Claudeは作成しない。

## 2. 現在のコードで変更する接点

コードの読み取りで確認した。

| 箇所 | 現在 | 変更 |
| --- | --- | --- |
| `cmd/root.go:92` | `engine.Service{Repo: &storage.Store{...}}` を作る | `backend.Backend`（HTTPクライアント）を作る |
| `cmd/root.go:205,230` | `s.Execute(ctx, nil, r)` | `backend.Execute`。CLIは照合なし |
| `cmd/root.go:283,343` | `s.Repo.Read` | `backend.Read` |
| `cmd/root.go:121-133` | `migrate-split` コマンド | 削除（§9.2） |
| `cmd/root.go:36` `ExitCode` | 0・1・2・3 | 結果不明を3、接続失敗を4に分類（§6.1） |
| `internal/tui/model.go:122,401,412,429` | `s.Repo.Read` | `backend.Read` |
| `internal/tui/model.go:397` | `s.Execute(ctx, &rev, r)`（全体のRevisionで照合） | タスク単位の照合情報を付けて `backend.Execute`（§4.2） |
| `internal/tui/model.go:75,418` | `statStamp` によるファイル監視 | `GET /v1/status` を2秒ごとに問い合わせ（§7） |
| `internal/tui/model.go:897` | 一括削除の対象を `engine.Removal` で決める | 対象の全子孫の `internal_id` と `version` を照合情報に含める |
| `internal/engine/service.go:17` `Repository` | `Read`・`Update` | サーバー側のSQLite実装が満たす |
| `internal/engine/service.go:101` `NewID` | 最大番号+1 | 最大使用番号+1（§4.5） |
| `internal/engine/renumber.go:13` | 番号の付け替え | 最大使用番号の更新（§4.5） |
| `internal/config/config.go:33` | 許可項目は `data_dir` のみ | `server`・`servers`・`db_dir`・`listen`・`listen_tls` を追加（§8.1） |
| `installer/tque.iss:112` | `migrate-split` を実行 | 削除し、Runキー・`[Code]` での `--quit`・サーバー実行ファイルを追加（§9.2） |

## 3. 段階

### 段階0: 事前確認（スパイク）

設計書§14の残件と、本文で「実装時のテストで確認する」とした事項を、使い捨てのコードで確認する。結果は設計書に追記する。ここで設計と矛盾が出た場合は、実装に進まずに利用者へ報告する。

| 確認項目 | 方法 | 設計書 |
| --- | --- | --- |
| `modernc.org/sqlite` の採用版（v1.64.0）の同梱SQLite版・依存・ライセンス | `go get` 後に `go.mod`・`lib/sqlite.go` を確認 | §3.2 |
| `_txlock=immediate` による書き込みの排他 | 2接続で同時に書き込み | §4.6 |
| `defer_foreign_keys` とコミット時の外部キー検査 | 子→親の順で挿入してコミット | §3.1 |
| 負の仮番号による番号の入れ替え | 1と2の入れ替え | §3.1 |
| SAVEPOINTへ戻した後の失敗記録のコミット | 制約違反を起こして確認 | §4.6 |
| `VACUUM INTO` と複製の `FlushFileBuffers` | 稼働中のDBから複製し、整合性検査 | §10.1 |
| `journal_mode=DELETE` で停止後にDB本体だけが残ること | 停止後のファイル一覧 | §3.2・§10.2 |
| `fyne.io/systray` を `CGO_ENABLED=0` でWindows向けにビルド | amd64・arm64でビルドし、トレイとメニューの表示を確認 | §9 |
| 依存追加後のライセンス収集 | `scripts/collect-licenses.ps1` を新しい依存で実行 | `version-update-checklist.md` |

完了条件: すべての項目の結果を記録し、設計の変更が必要かを判断できる。

### 段階1: engine の変更

- `model.Document` に最大使用番号を持たせる。既存の `IDFloor` を使うか、新しい項目にするかは実装時に決める。
- `NewID` を「最大使用番号+1」に変える。上限に達した場合はエラーにする。
- 追加・振り直し・インポートで最大使用番号を増やし、減らさない（§4.5）。
- `identity_test.go:131`（番号の再利用を前提とするテスト）を書き換える。
- 分割形式の制約（`HierarchyMove`・`CrossFileDependency`・欠損時の制限）は `storage` 側にあるため、`engine` では変更しない。DB版で使わないことは段階2で担保する。

テスト: 最大番号の削除後の追加、大きい番号への振り直しの後の削除、上限。

### 段階2: SQLiteストア（`internal/sqlstore`、新規）

- スキーマの作成と、スキーマ版による自動移行（§3.1・§12）。移行の前に、検査と永続化を行ったバックアップを取る（§10.1と同じ手順）。
- `engine.Repository` を実装する。`Update` は§4.6の手順で処理する。
  - 書き込みは `BEGIN IMMEDIATE` で行う。SAVEPOINTを使い、`Apply`・`Validate` はメモリ上で行う。
  - 保存内容が変わったタスクを前後の比較で求め、その `version` を進める（§4.2）。
  - 書き込み順序と `defer_foreign_keys`。振り直しでは負の仮番号を使う（§3.1）。
  - `Revision`・`commit_token` を更新する。
- 照合（§4.2）: 表示番号と `internal_id` の一致、`version` の一致、一括削除での全子孫の集合の一致。
- メタ情報: `db_instance_id`・`commit_token`・`max_used_id`・`initialized`。
- 日付の列の形式と、空文字列とNULLの対応（§3.1）。

テスト: 同じ `version` での同時更新、依存関係の循環の同時追加、番号の入れ替え、親より小さい番号の子の保存、検証失敗時の巻き戻し、未初期化の判定。

### 段階3: サーバー状態とバックアップ（`internal/serverstate`・`internal/backup`、新規）

- `%LOCALAPPDATA%\tque\server\` の作成とアクセス権の設定（§8.4）。
- `server-state.json`（§10.3）:
  - 最大使用番号をコミットの前に予約して永続化する。
  - `commit_token` はコミットの後に書く。
  - 開始時に、移行より前に同じDBかどうかを比べ、DB世代IDを決める。
- バックアップ（§10.1）:
  - `VACUUM INTO` で一時ファイルに書き出し、整合性を検査し、`FlushFileBuffers` で永続化してから名前を変え、20世代に整理する。
  - 開始時・1日1回・メニューから実行する。

テスト: 予約の前後・コミットの前後で停止させた後に古いバックアップへ復旧しても、番号が再利用されないこと。同じ回数だけ更新した後の復旧を検出すること。世代の整理の順序。

### 段階4: HTTPサーバー（`internal/server`、新規）

- API（§5.1）: `status`・`tasks`・`ops`・`ops/{id}`・`import`。API専用の型と、共通のエラー形式。
- 要求ID（§5.2）:
  - 受付表（メモリ）、内容ハッシュ、重複判定、確定した失敗の記録。
  - 「取消済み」の原子的な登録、7日で詳細を削除、旧世代からの照会は「確認不能」。
- 認証（§8.2）: Bearerトークン。`X-Tque-Version` の完全一致（§12）。
- 待受（§8.1・§8.3）:
  - `listen` はループバックの平文のみとし、ループバック以外の値は拒否する。
  - `listen_tls` はTLSで、自己署名証明書を生成する。
- 停止の手順（§9.1）: 新しい要求の停止、DBを使う処理の完了待ち（30秒）、DBのクローズ、置換可能かの状態。

テスト: 遅れて届いた要求と照会の競合、内容が異なる同じ要求ID、トークンとバージョンの不一致、停止中の要求の拒否。

### 段階5: クライアントとbackendの抽象（`internal/backend`・`internal/client`、新規）

- `backend.Backend` インターフェース: `Read`・`Execute(照合情報, Request)`・`Status`・`Query(要求ID)`・`Import`・`Export`。
- HTTPクライアント:
  - 設定の `server`・`servers`、`--server`、`TQUE_SERVER` を解決する。
  - ループバック以外への平文接続を拒否する。TLSはSPKIのSHA-256で照合し、ピンが未設定なら接続しない（§8.3）。
  - サーバーPC上ではトークンを自動で読み込む（§8.4）。
  - 送信前の失敗（終了コード4）と、送信後の不明（3）を区別する。不明の場合は1回だけ照会する（§5.2）。
- `config` に設定項目を追加する（§8.1）。

テスト: `httptest` のサーバーを使った正常系、切断の位置ごとの分類、ピンの不一致、平文接続の拒否。

### 段階6: CLI と TUI の切り替え

- `cmd`:
  - `backend` を使うように変える。
  - 終了コードに4を追加する。
  - `migrate-split` を削除する。
  - `request`・`export`・`import` を追加する（§6.3）。接続情報の表示・再発行は、当初 `token show/renew` として実装したが、2026-12-15にサーバーのトレイへ移した（§9）。
- TUI:
  - タスク単位の照合情報を付けて送る（§4.2）。
  - 照合が一致しないときの動作は今のままにする（§4.4）。
  - `status` の問い合わせで変更を反映する（§7）。
  - 接続断を表示し、入力案を保持する。
  - 結果が確定しない要求IDを表示する。
- 既存の `cmd`・`tui` のテストは、テスト用の `backend`（メモリ上でサーバーの処理を呼ぶもの）で動かす。

### 段階7: 旧形式のインポート（`internal/legacyimport`、新規）

- ファイルに書き込まない読み込み処理を作る（§11.2）。
  - `storage.Decode` と分割形式の解析・検証を、書き込みの経路から切り離して流用する。
  - ハッシュの計算と解析に同じバイト列を使う。読み込みの後に、ファイル一覧とハッシュを再確認する。
  - 表示番号の重複、ローカルのジャーナル、欠損、検証エラーがあれば拒否する。
- サーバー側:
  - 未初期化の判定と取り込みを1つのトランザクションで行う。
  - 最大使用番号の期待値は、旧データ由来の値と `server-state.json` の値の大きい方にする（§11.4）。
  - 取り込んだ後に照合し、両方の値を表示する。

テスト: 単一ファイル形式（各スキーマ）と分割形式の取り込み、旧ファイルが一切変わらないこと、拒否の各条件、初期化済みのDBへの取り込みの拒否。

### 段階8: サーバー実行ファイルとトレイ（`cmd/tque-server`、新規）

- `-H windowsgui` でビルドする。Windows専用のビルドタグを付ける。
- ユーザー単位の名前付きミューテックスで、1つだけ起動する（§9.1）。
- トレイのメニュー: 状態・開始・停止・再起動・今すぐバックアップ・接続情報を表示・トークンを再発行・終了（再起動・接続情報・再発行は2026-12-15に追加）。状態の遷移と、「失敗」からの復帰（§9.1）。
- `--quit`:
  - 名前付きイベントで終了を伝え、ミューテックスが解放されるまで最大35秒待つ。
  - 終了コードは0か1（§9.2）。
- ログの出力先とログの形式は実装時に決める。

### 段階9: ビルド・インストーラー・ライセンス

- `scripts/build-release.*`: `tque-server.exe` を追加する（Windowsのみ）。
- `installer/tque.iss`:
  - `migrate-split` を削除する。
  - HKCUのRunキーに登録する。
  - `[Code]` で `--quit` を実行し、失敗したら中止する。
  - 更新後に `[Run]` でサーバーを再起動する。
  - `-Sign` の署名対象に `tque-server.exe` を追加する。
- `scripts/collect-licenses.*`: 2つの実行ファイルの依存を収集する。
- 配布物の作成は利用者が行う。

### 段階10: 不要になったコードの整理

- `internal/storage` の書き込み経路（`Update`・`saveSplit`・`recoverSplit`・`MigrateSplit`・ロック）を削除する。`legacyimport` が使う読み込み部分だけを残す。
- 分割形式に関するテスト（`split_test.go`、TUIの `split_test.go` など）の扱いを決める。

### 段階11: 文書とバージョン

- `docs/user-manual.md`・`.ja.md`:
  - サーバーの導入。
  - 接続情報の設定（トークンとピン）。
  - 移行の手順（旧クライアントの停止・各PCでの復旧・同期の確認）。
  - 取り込み直し。
  - 振り直しの後の連絡。
  - 復旧の手順。
  - 端末を紛失したとき。
  - 制約（サインインが必要、同じディスクへのバックアップ）。
- `README.*`、`CHANGELOG.md`、`docs/implementation-status.md`、`docs/version-update-checklist.md`（DBのスキーマ移行の確認項目を追加）。
- `VERSION` の番号は**未決**。

## 4. 検証

- 各段階でテストを追加し、`go test ./...` を実行する。
- Windows・macOS・Linuxでのクライアントのビルドを、`CGO_ENABLED=0` で確認する。
- 設計書§15の検証項目を、段階ごとのテストか、最後の結合試験で確認する。対応表は段階を進めながら本書に追記する。
- 結合試験（Windowsの実機）:
  - サーバーPCと別のPCからの同時操作。
  - LAN公開（TLS）。
  - 停止・復旧。
  - インストーラーでの更新とアンインストール。
  - 旧データの取り込み。

## 5. 順序と依存

```text
段階0 → 段階1 → 段階2 → 段階3 → 段階4 ┬→ 段階5 → 段階6 ─┬→ 段階10 → 段階11
                                       ├→ 段階7 ──────────┤
                                       └→ 段階8 → 段階9 ──┘
```

- 段階5〜8は、段階4（APIの型）が固まった後なら並行して進められる。
- 段階6の完了までは、既存のCLI・TUIはファイル保存のまま動く。段階6で一括して切り替える。

## 6. 決めておく事項

| 項目 | 内容 |
| --- | --- |
| リリースの版番号 | `VERSION` の値（段階11） |
| ログ | サーバーのログの出力先、形式、保持期間（段階8） |
| 最大使用番号の持ち方 | `IDFloor` を使うか、新しい項目にするか（段階1。実装上の選択） |
| 分割形式のテストの扱い | 削除するか、インポートのテストへ移すか（段階10） |

## 7. 進捗（2026-12-15）

| 段階 | 状態 | 主な成果物 |
| --- | --- | --- |
| 0 | 完了 | 結果は設計書§3.2・§9に記録。トレイの目視確認のみ未実施 |
| 1 | 完了 | `model.Document.MaxUsedID`。`engine.Apply` が最大使用番号+1で採番し、最大使用番号を下げない |
| 2 | 完了 | `internal/sqlstore`（スキーマ、差分保存、`version`、負の仮番号、`defer_foreign_keys`、SAVEPOINT） |
| 3 | 完了 | `internal/serverstate`（予約・`commit_token`・世代判定）、`internal/backup`、`internal/fsutil` |
| 4 | 完了 | `internal/api`、`internal/server`（§4.6のトランザクション、要求ID、取消済み、確認不能、照合、HTTP、2つの待受、停止、状態遷移）、`internal/serverdir`（トークン・証明書） |
| 5 | 完了 | `internal/client`（接続先の解決、ピン留め、終了コード3・4の分類、1回の照会）、`internal/backend`、設定項目の追加 |
| 6 | 完了 | CLI・TUIをサーバー経由に切替。`--server`、`request`・`export`・`import`・`token`、`migrate-split` の削除、TUIの照合・状態の問い合わせ・接続断 |
| 7 | 完了 | `storage.ReadForImport`（書き込みなしの読み込み）、`internal/legacyimport`、サーバー側の取り込みと照合 |
| 8 | 完了 | `cmd/tque-server`（ユーザー単位のミューテックス、`--quit`、トレイ、ログ）。分離したプロファイルで起動・操作・`--quit` を確認 |
| 9 | 完了（実機未確認） | ビルドスクリプト、インストーラー（サーバー専用。選択項目「ログオン時に起動する」（Runキー）と完了画面の「インストール後に起動する」（2026-12-16）、`[Code]` での `--quit`、`[Run]`、署名対象、ライセンス収集）。ZIPはクライアント専用（決定）。インストーラーの実機確認は未実施 |
| 10 | 完了 | `internal/storage` を取り込み用の読み込みだけに縮小（`Decode`、分割形式の解析、`ReadForImport`）。ロック・更新・ジャーナル復旧・`MigrateSplit`・重複番号の自動修正の保存・OS別のファイル置換を削除。`engine.Service`・`engine.Repository` も削除。テストは書き込みに依存するものを削除し、読み込みのテストをファイルを直接置く形で書き直した（案A、2026-12-15） |
| 11 | 完了 | VERSIONを1.0.0に変更（決定、2026-12-15）。利用マニュアル（日英）、README（日英）、CHANGELOG、実装・検証記録、バージョン更新チェックリスト、設計書の状態を更新。分割形式の制限がなくなったことの回帰テストを追加 |

実装上の選択（計画§6）:

- 最大使用番号は、`IDFloor` とは別の `model.Document.MaxUsedID` で持つ。`IDFloor` は旧分割形式の読み込みだけで使う。
- サーバーのログは `%LOCALAPPDATA%\tque\server\server.log` に出力し、90日より古い行を起動時と、前回の削除から24時間以上たった後の書き込み時に削除する（2026-12-16に変更。以前は1 MiBを超えたら `server.log.1` に回して1世代だけ残していた）。トレイの「開始」「停止」「再起動」は、操作と結果を1行ずつ記録する。
- `tque-server.exe` の版番号は、`go:embed` で親フォルダの `VERSION` を読めないため、ビルド時に `-ldflags -X main.version=<VERSION>` で埋め込む。版番号なしでビルドした場合は起動しない。
- 分割形式のテスト（`cmd/split_test.go`、`internal/tui/split_test.go`）は、CLI・TUIが分割形式を使わなくなったため削除した。
- `internal/storage` のテストは、旧形式への書き込みに依存する6ファイルを削除し、`decode_test.go`（スキーマ2〜6、不正な参照、メモ、日付）と `importread_test.go`（単一ファイル、分割形式、欠落、重複番号、ファイル間の依存、壊れたファイル、未完了のジャーナル、ファイルを変更しないこと）に置き換えた。
- `model.Document` の分割形式用の項目（`Split`、`FileKeys`、`MissingParents`、`IDFloor`、`Incomplete`、`ReassignedIDs`、`Warnings`）は、旧データの解析で使うため残している。
