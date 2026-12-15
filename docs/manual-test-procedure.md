# 1.0.0 実機テスト手順

作成日: 2026-12-15

対象は、`scripts/build-installer.ps1` で作るサーバーのインストーラー（`dist/tque-server-1.0.0-windows-amd64-setup.exe`）と、`scripts/build-release.ps1` で作るクライアント（`dist/tque-windows-amd64.exe`）である。各手順の「確認」に書いた結果にならなければ、その時点の `server.log` と画面の表示を記録する。

## 0. 前提と注意

- サーバーPC（Windows 11）を1台使う。LANの確認（手順7〜9）には、別のクライアントPCをもう1台使う。
- 0.9のtqueと同じPCで試す場合は、次の点に注意する。
  - 1.0.0は `~/.tque/config.json` の `data_dir` を読み飛ばすので、手順1〜6は今の設定ファイルのままで試せる。
  - 手順7以降で `listen_tls`・`allow`・`deny` を書き加えると、そのPCの0.9のtqueは設定の誤りとして起動しなくなる（0.9.2は `data_dir` 以外のキーを受け付けない）。手順10で元に戻す。
  - 1.0.0のDBは `%LOCALAPPDATA%\tque\db\` にできる。0.9のデータ（Dropboxなど）は、手順5の取り込みでも変更しない。
- 0.9をインストーラーで導入しているPCでは、先に旧版をアンインストールする（README）。この確認をする場合は手順1の前に行い、`%LOCALAPPDATA%\Programs\tque\tque.exe` とPATHの項目が消えることを確かめる。
- 手順の作業前に、`~/.tque/config.json` を別名でコピーしておく。

## 1. インストール

1. `tque-server-1.0.0-windows-amd64-setup.exe` を実行する。
2. 確認:
   - 管理者権限を求められない。
   - `%LOCALAPPDATA%\Programs\tque\` に `tque-server.exe`・文書・`third-party-licenses\` があり、`tque.exe` はない。
   - インストール後、通知領域にtqueのアイコンが出る。
   - レジストリ `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` に値 `tque-server` がある。
   - ユーザーのPATHが変わっていない。
   - `%LOCALAPPDATA%\tque\server\` に `token`・`server.crt`・`server.key`・`server-state.json`・`server.log` が、`%LOCALAPPDATA%\tque\db\` に `tque.db` と `backup\`（開始時のバックアップ1件）がある。

## 2. トレイのメニュー

右クリックでメニューを開き、次を順に確かめる。

| 操作 | 確認 |
| --- | --- |
| 開いた直後 | 状態が「稼働中  127.0.0.1:8765」。「開始」は選べず、「停止」「再起動」「今すぐバックアップ」は選べる |
| 今すぐバックアップ | `db\backup\` に1件増える。ツールチップに「バックアップ完了」 |
| 接続情報を表示 | token・fingerprint・待受アドレスが表示される。Ctrl+Cを押してメモ帳に貼ると全文が貼れる |
| 停止 | 状態が「停止済み」。「開始」だけが選べる。`tque.db` を別の場所へコピーできる |
| 開始 | 「稼働中」に戻る。`backup\` に1件増える |
| 再起動 | いったん止まり「稼働中」に戻る。`server.log` に `backup …` と `listening on …` が1行ずつ増える |

## 3. クライアント（同じPC）

1. `tque-windows-amd64.exe` を任意のフォルダに `tque.exe` という名前で置き、そのフォルダでPowerShellを開く。
2. 次を実行する。

```powershell
.\tque.exe --version
.\tque.exe new "実機テスト1"
.\tque.exe ls
.\tque.exe rm 1
.\tque.exe new "実機テスト2"
.\tque.exe ls
```

3. 確認:
   - `tque version 1.0.0` と表示される。
   - 2件目は #2 になる（削除した番号を再利用しない）。
   - 設定ファイルに `server`・`servers` を書かなくても接続できる。
   - `.\tque.exe token show` は `unknown command "token"` になる。
4. TUIを `.\tque.exe` で起動し、追加・編集・完了・削除ができることを確かめる。別のPowerShellから `.\tque.exe new "外部から追加"` を実行し、2秒ほどでTUIの一覧に出ることを確かめる。

## 4. 停止中の動作

1. トレイで「停止」を選ぶ。
2. `.\tque.exe ls` を実行し、「cannot connect to the tque server」と終了コード4（`$LASTEXITCODE`）になることを確かめる。
3. TUIを起動していた場合は「接続断」と表示され、編集できないことを確かめる。
4. トレイで「開始」を選び、TUIが元に戻ることを確かめる。

## 5. 旧データの取り込み

取り込みは空のサーバーにしかできない。手順3で書き込んだので、先に空にする。

1. TUIを終了し、トレイで「停止」を選ぶ。
2. `%LOCALAPPDATA%\tque\db\tque.db` を削除する。
3. トレイで「開始」を選ぶ。
4. 0.9のデータのコピー（例: リポジトリの `test\`。本番のフォルダは使わない）を取り込む。

```powershell
.\tque.exe import "D:\home\source\go\tque\test"
.\tque.exe ls --all --tree
```

5. 確認:
   - 取り込んだ件数と最大使用番号が表示される。
   - 番号・親子関係・依存関係・備考が0.9と同じである（0.9で `ls --all --tree` した結果と比べる）。
   - 取り込み元のファイルの更新日時が変わっていない。
   - もう一度 `import` すると `AlreadyInitialized` になる。
   - `.\tque.exe new "取り込み後"` の番号が、表示された最大使用番号より大きい。

## 6. 結果不明の照会

```powershell
.\tque.exe request bogus
```

`InvalidInput: invalid request ID bogus` と終了コード1になることを確かめる。

## 7. 他のPCからの接続

1. サーバーPCの `~/.tque/config.json` に次を書き加える（`data_dir` の行は残してよい）。

```json
{
  "listen_tls": "0.0.0.0:8766"
}
```

2. トレイで「再起動」を選び、状態に `0.0.0.0:8766` が加わることを確かめる。
3. Windowsのファイアウォールで、TCP 8766の受信を許可する。
4. トレイの「接続情報を表示」で token と fingerprint を写す。
5. クライアントPCに `tque.exe` を置き、そのPCの `~/.tque/config.json` を次のように書く。

```json
{
  "server": "office",
  "servers": {
    "office": {
      "url": "https://<サーバーPCのホスト名またはIP>:8766",
      "token": "<表示されたtoken>",
      "fingerprint": "<表示されたfingerprint>"
    }
  }
}
```

6. 確認:
   - クライアントPCで `.\tque.exe ls` を実行すると、サーバーPCと同じ一覧が出る。
   - クライアントPCで追加したタスクが、サーバーPCのTUIに2秒ほどで出る。
   - `fingerprint` を1文字変えると接続が拒否される（終了コード4）。
   - `url` を `http://` にすると、送信前に `ConfigError` で止まる。

## 8. 接続できるPCの制限（allow/deny）

クライアントPCのIPアドレスを `<クライアントIP>` とする。各設定を書いたら、トレイで「再起動」を選んでから、クライアントPCで `.\tque.exe ls` を実行する。

| サーバーPCの設定（`listen_tls` に追加） | 確認 |
| --- | --- |
| `"allow": ["<クライアントIP>"]` | 接続できる |
| `"allow": ["192.0.2.0/24"]`（クライアントを含まない範囲） | 終了コード4。`server.log` に `refused a connection from <クライアントIP>` |
| `"deny": ["<クライアントIP>"]` | 終了コード4。`server.log` に同じ記録 |
| `"allow": ["<クライアントIP>"], "deny": ["<クライアントIP>"]` | 終了コード4（deny が優先） |
| `"allow": []` | 再起動すると状態が「失敗（DBは閉じています）」になる。`server.log` に `restart failed: … allow: empty list` がある。サーバーPCの `tque.exe` も同じ設定ファイルを読むため `ConfigError` になる |

`allow: []` 以外の設定では、サーバーPC上の `.\tque.exe ls` が接続できることを確かめる。最後に `allow`・`deny` を消して「再起動」する。

## 9. トークンの再発行

1. サーバーPCのトレイで「トークンを再発行」を選ぶ。確認の画面で「いいえ」を選ぶと何も変わらないことを確かめる。
2. もう一度選び、「はい」を選ぶ。新しい token が表示される。
3. 確認:
   - クライアントPCの `.\tque.exe ls` が `Unauthorized` になる。
   - クライアントPCの設定の token を新しい値に変えると接続できる。
   - サーバーPCの `.\tque.exe ls` は設定を変えずに接続できる。

## 10. 後始末と確認

1. サーバーPCの `~/.tque/config.json` を、手順0でコピーした元の内容に戻す。
2. 0.9を残しているPCでは、0.9のtqueが起動できることを確かめる。

## 11. 更新とアンインストール

1. 同じインストーラーをもう一度実行する（更新の確認）。確認: サーバーがいったん終了し、インストール後に再び起動する。DBの内容は変わらない。
2. 「設定 → アプリ → インストールされているアプリ」からtqueをアンインストールする。
3. 確認:
   - アンインストールの前にサーバーが終了し、トレイのアイコンが消える。
   - `%LOCALAPPDATA%\Programs\tque\` が消え、Runキーの `tque-server` が消える。
   - `%LOCALAPPDATA%\tque\server\` と `%LOCALAPPDATA%\tque\db\` は残る（DB・トークン・証明書は削除しない）。
4. サーバーを動かしたまま、トレイの「停止」を選ばずにアンインストールしても止まることを確かめる。

## 12. 2つ目の起動とログオン時の起動

1. サーバーが動いている間に `%LOCALAPPDATA%\Programs\tque\tque-server.exe` をもう一度起動し、アイコンが増えないことを確かめる。
2. サインアウトしてサインインし直し、サーバーが自動で起動することを確かめる。
