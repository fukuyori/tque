# tque

[English](README.md) | [日本語](README.ja.md)

CLIとTUIを一つの実行ファイルにまとめたタスク管理アプリです。親子関係、依存先、開始日・期日、手動／自動進捗を管理します。タスクはWindowsのサーバー `tque-server` が管理し、各PCのCLI・TUIが接続して使います（[サーバー](#サーバー)）。

OSごとの実行検証、署名、配布準備の状態は [実装・検証記録](docs/implementation-status.md) を参照してください。

導入後の操作、コマンド一覧、サーバーと接続先の設定、トラブル時の対処は [利用マニュアル](docs/user-manual.ja.md) にまとめています。

Windows版の対象はWindows 11です。インストーラーはビルド22000以上を要求し、Windows 10にはインストールできません。

## スクリーンショット

TUIでは、親子関係・進捗・期日・依存待ちを一覧で確認できます。

![tqueのTUI：タスクの親子関係と進捗を表示](images/screenshot1.png)

CLIからタスクを追加し、ツリー形式で一覧を表示する例です。

![tqueのCLI：タスクの追加とツリー形式の一覧](images/screenshot2.png)

## ビルドと起動

```powershell
# Windows / PowerShell
go test ./...
go vet ./...
./scripts/build-release.ps1
./.work/build/tque.exe
```

```sh
# macOS / Linux（Goを導入済みの環境）
go test ./...
go vet ./...
bash scripts/build-release.sh "$(go env GOOS)" "$(go env GOARCH)"
./.work/build/tque-$(go env GOOS)-$(go env GOARCH)
```

`go.mod`のtoolchainはGo 1.27.3です。ビルド時に必要なツールチェーンと依存を取得します。実行時にGo、PowerShell、外部DBは不要です。サーバー `tque-server` も同時に作成し、`VERSION` の版番号を埋め込みます。

## CLI

コマンドの詳細とオプション表は、利用マニュアルの[コマンド一覧](docs/user-manual.ja.md#コマンド一覧)、[追加・編集の属性](docs/user-manual.ja.md#追加編集の属性)、[一覧・検索・並べ替え](docs/user-manual.ja.md#一覧検索並べ替え)を参照してください。

実行ファイルを`tque`という名前でPATHの通ったフォルダへコピーした場合の例です。例のIDは、追加時に表示された実際のIDに読み替えてください。

表示用IDの付け直しは `tque renumber 8 6`（TUIでは `i`）で行います。削除した番号は再利用しません。0.9以前のデータは `tque import フォルダ` で取り込みます（利用マニュアルを参照）。

最上位（第一階層）のタスクは `newproject` で作成します。`add` は子タスク用で、`--parent ID` が必須です。`newproject` でも、親指定以外の作成用属性フラグを使用できます。 従来の親指定なしの `tque add "タイトル"` は、`tque newproject "タイトル"` に置き換えてください。`add` で `--parent ID` を省略すると、引数エラー（終了コード2）になります。

```text
tque newproject "リリース準備" --due +7d
tque add "保存処理" --parent 1
tque add "保存処理を実装" --parent 2 -p 50
tque add "結合テスト" --parent 2 --dep 3
tque ls --all --tree
tque ls --search 保存 --sort due
tque ls --due-today
tque ls --ready --json
tque edit 2 -p auto
tque edit 2 --due none
tque edit 2 --note "一行の備考"
tque edit 2 --note-file memo.txt
tque show 2
tque done 3
tque undone 3
# 注意: 確認なしでタスク1とすべての子孫を削除
tque rm 1 --cascade
```

- `ls`は未完了のみ、`--all`で全件。`--due-today`は今日までの期日（期限超過を含む）です。
- `--dep 2,3 --dep 4`のように指定できます。編集時は依存先全体を置き換えます。
- `edit --dep/--start/--due/--note none`で解除します。`edit --parent`で親を変更すると、子孫も一緒に移動します。
- 備考は複数行の文章で、最大10,000コードポイントです。`--note-file`はUTF-8のファイルを読み込み、`-`で標準入力を読み込みます。備考のあるタスクは`[note]`を表示し、`show ID`で全文を確認できます。
- `--tree --json`、`--ready --blocked`の併用は引数エラーです。
- 進捗100%だけでは完了になりません。親の完了は子へ伝播せず、親を完了にできるのは子孫がすべて完了している場合だけです。
- 自動進捗は直下の子の表示進捗の平均です。`[manual]`は手動固定です。
- 依存待ちは警告であり、編集や完了を禁止しません。外部のタスクから依存されているタスクの削除は拒否します。
- 終了コードは0が成功、1が業務・設定・サーバーのエラー、2が引数エラー、3が結果不明、4がサーバーに接続できない（未送信のため再実行してよい）です。3の場合は同じ操作を再実行せず、表示された要求IDを `tque request 要求ID` で確認してください。
- `tque export [ファイル]` は全タスクを `ls --json` と同じ形式で出力します。接続用のトークンの表示・再発行は、サーバーPCで行います（Windowsはトレイ、macOS・Linuxは `tque-server --show-connection` と `--renew-token`）。

`rm`は確認なしで削除し、Undoはありません。

## TUI

引数なし、または`--tui`で起動します。対話端末が必要です。

| キー | 操作 |
| --- | --- |
| 上下 / j・k | 選択移動 |
| PageUp / PageDown | ページ単位で移動 |
| g | タスク番号を入力し Enter で移動（祖先を展開。表示条件・起点の範囲内） |
| J / K | 選択位置を固定して下／上へスクロール |
| 左右 | 折り畳み・展開・親子移動 |
| Enter / Esc | 全文詳細を開く／戻る |
| a / A | 選択タスクの子を追加／選択タスクと同じ階層に追加 |
| e | 編集画面を開く。タイトル・日付・進捗・依存先・登録者・担当者をまとめて編集し、Enterで保存 |
| E | 備考を外部エディタで編集。保存してエディタを閉じると反映 |
| i | 選択タスクの表示用IDを変更 |
| Space | 完了・未完了を切替 |
| + / - | 進捗を10ずつ変更し、手動固定 |
| x / Delete | 削除確認。yで実行、n・Esc・Enterで取消 |
| / | タイトル検索。入力中の左右は文字カーソル移動 |
| f | 全件→未完了→今日まで→期限超過→着手可能 |
| c | 完了タスクの表示切替（全件 ↔ 未完了。その他の表示条件からは全件へ） |
| o | ID順・期日順・名前順を切替 |
| r | サーバーから再読込 |
| ? | 操作ヘルプ。接続先・最新通知の全文も確認可能 |
| q / Ctrl+C | 終了。入力中のqは文字として入力 |

属性入力はEnterで保存、Escで取消。日付・依存先の空欄は解除です。備考のエディタは環境変数`EDITOR`で指定します。未設定の場合はWindowsでは`notepad`、その他では`vi`です。備考の全文は全文詳細に表示します。検索入力はEnterで条件を維持、Escで入力開始前へ戻ります。一覧のEscは検索だけを解除し、fの条件は維持します。

複数のプロジェクトを管理するには、プロジェクトごとに最上位のタスクを作り、`tque --root 名前またはID`で起動すると、そのタスクと子孫だけを表示します。起点には任意のタスクを指定できます。同じタイトルが複数ある場合はTUIで選択します。`tque ls --root 名前またはID`でも同じ範囲に絞り込めます。TUIの起点表示では起点と子孫をすべて展開します。`--collapse-done`を併用すると、完了したタスクの下は折り畳んで表示します。

`--root` は `-r`、`--collapse-done` は `-c` と短く指定できます（例: `tque -r ブログ -c`、`tque ls -r ブログ`）。

TUIは子を持つタスクをすべて折り畳んだ状態で起動し、最上位のタスクだけを表示します。親を展開すると直下の子が表示され、さらに下の親は折り畳まれたままです。`r`で再読み込みしても開閉状態は維持されます。

検索・絞り込み中は一致したタスクの祖先を`[context]`で残します。一致件数には祖先を含めません。`!dep`は依存待ち、期日末尾の`!`は未完了の期限超過です。詳細で未完了の依存先IDを確認できます。

保存は操作ごとに行います。保存中の更新入力は無視し、保存中はCtrl+Cだけが終了予約となり、成功が判明してから終了します。qは無視します。編集したタスクが他で変更されていた場合は最新データを読み込み、編集案を保持して再確認を求めます。他のPCの変更は約2秒以内に反映します。サーバーに接続できない間は上部に「接続断」と表示し、再接続するまで編集できません。

## サーバー

tque 1.2.0では、1台のPC（Windows・macOS・Linux）で動く `tque-server` がSQLiteのDBでタスクを管理します。Windows・macOS・LinuxのCLIとTUIがこのサーバーに接続するので、複数のPCで同じタスクを使えます。1台だけで使う場合も、同じPCでサーバーを動かします。

- Windowsインストーラーはサーバー専用です。サーバーPCでだけ使い、`tque-server.exe` を導入します。サーバーはログオン時に起動し（インストール時に選択。既定はオン）、通知領域（タスクトレイ）に常駐します（開始・停止・再起動・今すぐバックアップ・接続情報を表示・トークンを再発行・終了）。
- **Linuxのサーバーは、既定ではログインするまで起動しません。** ログインなしでPCの起動時から動かすには、サーバーを動かすアカウントで `loginctl enable-linger` を1回実行します。
- macOS・Linuxでは、`tque-server` はZIPのほか、Debian・Ubuntu用のdebパッケージと、macOS用のサーバーのインストーラーに入っています。トレイのアイコンはなく、`service/` のファイルでsystemdまたはlaunchdに登録して起動し、`--status`・`--restart`・`--backup`・`--show-connection`・`--renew-token`・`--quit` で操作します。
- 0.9以前をWindowsインストーラーで導入したPCでは、1.0.0以降を使う前に、Windowsの「設定 → アプリ → インストールされているアプリ」から旧版のtqueをアンインストールしてください。旧版のアンインストーラーが、旧版の `tque.exe` と、旧版が追加したPATHの項目を削除します。0.9以前のデータのフォルダは削除しないので、アンインストール後に `tque import` で取り込めます。
- クライアント `tque` は、サーバーPCを含むすべてのPCで、ZIPの実行ファイルをコピーして使います。どのPCでも同じ機能です。サーバーPCのクライアントは設定不要です。
- 他のPCから接続する場合は、サーバーPCで `listen_tls`（既定のポートは8766）を設定し、トレイの「接続情報を表示」（macOS・Linuxは `tque-server --show-connection`）で表示したトークンと証明書のフィンガープリントを、各クライアントの `~/.tque/config.json` の `servers` に写します。クライアントはフィンガープリントで証明書を照合し、他のPCへ平文HTTPでトークンを送りません。
- `allow`・`deny`で、`listen_tls`に接続できるPCの範囲を絞れます（`deny`優先）。Windowsでは、ファイアウォールで`tque-server.exe`の受信の許可が必要です。初めて待ち受けるときに出るWindowsセキュリティの画面で「キャンセル」を選んだ場合の直し方は、利用マニュアルを参照してください。
- サーバーの設定に誤りがあると、Windowsでは理由をメッセージボックスで知らせ、停止した状態でトレイに常駐します。macOS・Linuxでは、起動時に理由を表示して終了します。ログ（`server.log`）は90日分を残します。
- サーバーは開始時・1日1回・メニューからの指示でDBをバックアップし、20世代を残します。復旧は、サーバーを停止してファイルを差し替える手作業です。
- 全PCで同じバージョンのtqueを使ってください。
- 0.9以前のデータは自動では移行しません。`tque import フォルダ` で一度だけ取り込みます。

設定、取り込み、バックアップ、復旧の手順は [利用マニュアル](docs/user-manual.ja.md#サーバーと接続先を設定する) を参照してください。

## GitHub ActionsでのZIP作成

`test-and-package`はブランチpush、`v*`タグのpush、pull request、手動実行で起動します。`VERSION`を検査し、Windows・macOS・Linuxでのテスト成功後、Ubuntu上で5種類のZIPを作成します。WindowsとLinuxはamd64／arm64、macOSはarm64だけです。バージョンは`VERSION`から取得します。

```text
tque-1.2.0-windows-amd64.zip
tque-1.2.0-windows-arm64.zip
tque-1.2.0-darwin-arm64.zip
tque-1.2.0-linux-amd64.zip
tque-1.2.0-linux-arm64.zip
```

`darwin`はmacOSで、Appleシリコン（arm64）だけに対応します。ZIP内の同名ディレクトリに、クライアント`tque`とサーバー`tque-server`（Windowsは`.exe`付き）、macOS/Linuxでは自動起動の登録用の`service/`、英語・日本語のREADME、CHANGELOG、docs（英語・日本語の利用マニュアルとその画像）、LICENSE、依存ライセンスを同梱します。Unixの実行権限はZIP内に保持します。

GitHubの **Actions → test-and-package → 成功した実行 → Artifacts** から対象を取得します。各ArtifactにはZIPと`.zip.sha256`チェックサムを含みます。ダウンロードするアーカイブの中に目的のZIPがあるため、中のZIPも展開してください。実行ファイルはランナーの一時ディレクトリでビルドし、リポジトリの`dist`には置きません。バージョンタグのpush時は、以下の手順でReleaseにも登録します。タグ作成や署名付きインストーラー作成は行いません。

### バージョンタグによるRelease公開

`VERSION`の値と同じ名前のタグをpushします。例えば`1.2.0`です。先に公開対象のソースとワークフロー変更をコミット・pushし、そのコミットへタグを付けてください。タグとVERSIONが不一致なら、テストやパッケージ作成の前に停止します。形式は`v`を付けない`MAJOR.MINOR.PATCH`で、プレリリース用の接尾辞には対応しません。

3 OSのテストと5対象すべてのパッケージ作成に成功した後、同じ実行のArtifactsを取得してZIPとSHA256を確認し、`tque 1.2.0`というタイトルのReleaseを公開します。説明はGitHubが自動生成します。添付はZIP 5個、debパッケージ2個（Linuxのamd64・arm64）と、それぞれの`.sha256`で、リポジトリのReleasesから直接取得できます。これらはアプリ本体であり、署名付きインストーラーではありません。

公開するのは**タグのpush時だけ**です。ブランチpush・pull request・手動実行ではArtifactsの作成までに留めます。公開ジョブだけに組込み`GITHUB_TOKEN`の`contents: write`を付与し、個人アクセストークンは不要です。再実行しても既存Releaseを上書きしません。アップロードが失敗した場合は、残ったRelease／下書きと添付内容を確認してから再試行してください。タグの作成・pushは利用者が明示的に行います。[GitHub CLIのRelease作成仕様](https://cli.github.com/manual/gh_release_create)を参照しています。

本体の[MITライセンス](LICENSE)の著作権者は`fukuyori`です。ZIP作成に必要なLICENSEの条件は満たしています。

Actionsの設定は[setup-goのバージョンファイル指定](https://github.com/actions/setup-go/blob/main/docs/advanced-usage.md)と[upload-artifactの公式資料](https://github.com/actions/upload-artifact)を参照しています。

Goと`zip`を導入したUnix環境で、次のコマンドでスクリプトを確認できます。ZIPは`dist`にでき、同名のものは上書きします。

```sh
bash scripts/build-release.sh linux amd64
bash scripts/package-zip.sh linux amd64
```

Windows用のZIPは、PowerShellの`scripts/package-zip.ps1`でも作れます。中身は`package-zip.sh`と同じで、`dist/tque-<版>-windows-<CPU>.zip`と`.zip.sha256`を作ります（`-OutputDirectory`で変更可。同名のZIPと`.zip.sha256`がある場合は、新しいものが完成してから上書きします）。`-Sign`を付けると、ZIPに入れる`tque.exe`と`tque-server.exe`に署名します（`CODESIGN_CERT`）。作業用フォルダは終了時に削除します。

```powershell
./scripts/build-release.ps1 -Arch amd64
./scripts/package-zip.ps1 -Arch amd64 -Sign
```

既定の出力先は、実行ファイルが`.work/build`、配布物が`dist`です。CIでは出力先を明示しています。ビルド・収集スクリプトに明示した相対出力先は、呼び出し時の作業ディレクトリを基準にします。ZIPの照合にはLinuxで`sha256sum -c NAME.zip.sha256`、macOSで`shasum -a 256 -c NAME.zip.sha256`を使えます。

## 補完

`tque completion powershell|bash|zsh|fish`でスクリプトを標準出力へ生成します。プロファイルは自動変更しません。

```powershell
tque completion powershell | Out-String | Invoke-Expression
```

```sh
# Bash: 現在のシェルで有効化
source <(tque completion bash)
# Zsh: 補完初期化後に読み込む
autoload -Uz compinit; compinit
source <(tque completion zsh)
# Fish
tque completion fish | source
```

## 配布用スクリプト

`build-release.ps1 -OS windows|darwin|linux -Arch amd64|arm64`、または`bash scripts/build-release.sh OS ARCH`で対象別にビルドします。`build-release.ps1`は、`tque`と`tque-server`（Windowsでは`tque.exe`と`tque-server.exe`）を既定で`.work/build`に作り、前のものは上書きします。署名はしません。`build-installer.ps1`と`package-zip.ps1`より先に実行してください。この2つは再度ビルドせず、`.work/build`の実行ファイルをパッケージにします。`-Sign`を付けると、パッケージに入れるコピーに署名します。実行ファイルがない、CPUが違う、`VERSION`より古い場合は中止します。ソースを変更したときや`git pull`の後は、もう一度実行してください。bash版（`build-release.sh`）のファイル名は`tque-OS-ARCH`と`tque-server-OS-ARCH`です。`package-zip.sh`・`package-deb.sh`・`package-pkg.sh`も、同じように先に`build-release.sh`を実行してから使います。クロスビルド成功は対象OSでの実行確認を意味しません。

配布物には`Copyright (c) 2026 fukuyori`を記載した本体の[LICENSE](LICENSE)を同梱します。パッケージ作成スクリプトはLICENSEの欠落や未確定のプレースホルダーを検査します。

[依存モジュール一覧](third-party-licenses/MODULES.txt)に取得対象のバージョンを記録し、対応するサブディレクトリに著作権表示とライセンス原文を保存しました。パッケージ作成時には、テスト用・ツール用の依存とサブディレクトリ内のライセンスを含め、モジュールグラフ全体から再取得します。特定の実行ファイルにリンクされる依存だけの一覧ではありません。

Windowsは`build-installer.ps1`でInno Setupを使用します。インストーラーはサーバーPC用で、`tque-server.exe`だけを含めます（`dist/tque-server-<版>-windows-<CPU>-setup.exe`）。`-Sign`指定時は`tque-server.exe`、インストーラー、アンインストーラーに署名します。クライアントは`package-zip.ps1`で作るZIPに入っています。サーバーのアイコン（Tq）は`go run ./scripts/icon`で生成し、`cmd/tque-server/tque.ico`（トレイとインストーラー）と`rsrc_windows_*.syso`（`tque-server.exe`に組み込み、「インストールされているアプリ」にも表示）をコミットしています。`CODESIGN_CERT`には**証明書ストア内の証明書のサブジェクト名**を指定し、`signtool /n`へ渡します。SignToolはWindows SDK（OSのネイティブアーキテクチャ優先、次にx64）またはPATHから検出します。RFC3161タイムスタンプURLの既定値は`http://timestamp.sectigo.com`です。

```powershell
# CODESIGN_CERTに証明書のサブジェクト名を設定した環境で実施
./scripts/build-release.ps1
./scripts/build-installer.ps1 -Sign
```

40桁のSHA1拇印で選ぶ場合は、`CODESIGN_CERT`に拇印を設定し、`-CertificateSelector Thumbprint`を追加してください。既定の選択方法は`SubjectName`で、証明書ファイルやPFXには対応しません。`-SignToolPath`／`-TimestampUrl`で検出先やタイムスタンプサービスを変更できます。CurrentUserの証明書ストアを既定とし、LocalMachineは`-MachineCertificateStore`を明示します。設定、サーバーのフォルダ、DBはアンインストールで削除しません。`/n`と`/sha1`の指定方法は[MicrosoftのSignTool公式資料](https://learn.microsoft.com/en-us/windows/win32/seccrypto/signtool)を参照しています。

macOS/LinuxのZIPの実行ファイルには、Developer IDの署名と公証はありません。

Debian・Ubuntuでは、`bash scripts/build-release.sh linux amd64|arm64`の後に`bash scripts/package-deb.sh [amd64|arm64] [出力先]`で`tque-server_<版>_<CPU>.deb`を作成します。サーバーとsystemdのユーザーユニットを含み、クライアントは含みません。CIでインストールと削除を確認し、Releaseにも含めます。

macOSでは、`scripts/package-pkg.sh`でサーバーのインストーラー`dist/tque-server-<版>-macos.pkg`（Appleシリコン用）を作成します。Developer IDで署名し、Appleに提出して公証を受け、その結果をpkgに付けます。含めるのは`tque-server`だけで、現在のユーザーにインストールします。公証の認証情報は、最初に1回キーチェーンへ保存します。

```sh
xcrun notarytool store-credentials notarytool --apple-id APPLE-ID --team-id TEAM-ID
bash scripts/build-release.sh
bash scripts/package-pkg.sh
```

「Developer ID Application」と「Developer ID Installer」の証明書が必要です。キーチェーンに複数ある場合は、`TQUE_APP_SIGN_IDENTITY`と`TQUE_INSTALLER_SIGN_IDENTITY`で選びます。別の公証プロファイルは`TQUE_NOTARY_PROFILE`で指定します。`--skip-notarize`は署名だけを行い、`--unsigned`はテスト用のpkgを作ります。CIは署名なしのpkgを作成し、インストール・更新・削除を確認します。Releaseにpkgは含めません。

macOS/Linuxで、展開した実行ファイルを利用者のフォルダへコピーする例:

```sh
mkdir -p "$HOME/.local/bin"
install -m 755 tque "$HOME/.local/bin/tque"
```

`~/.local/bin`がPATHにない場合は利用者がシェル設定へ追加してください。アプリはシェル設定を書き換えません。
