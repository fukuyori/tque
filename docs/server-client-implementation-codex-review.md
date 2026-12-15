レモン、`f2a9134` は設計上の決定を完全には満たしていません。特に、**復旧後の旧要求の拒否、要求記録の巻き戻り検出、TUIの結果不明の保持、停止再試行の競合**は修正が必要です。

対象ブランチ・HEADが指定どおりで、追跡対象ファイルに差分がないことを確認しました。以下はソースとテストの静的レビューです。**再現手順は実行していません。ファイル変更、ビルド、テスト、ネットワークアクセスは行っていません。**

1. **高：バックアップに存在しない旧世代の要求を拒否できない**

   対象：[api.go:122](/D:/home/source/go/tque/internal/api/api.go:122)、[api.go:227](/D:/home/source/go/tque/internal/api/api.go:227)、[core.go:196](/D:/home/source/go/tque/internal/server/core.go:196)、[core.go:387](/D:/home/source/go/tque/internal/server/core.go:387)。

   **確認済み：** 要求自体にはDB世代がありません。`Check.DBEpoch` はTUIの照合用で、CLI・追加・インポートには付かず、照会も要求IDだけです。世代判定できるのは、復旧したDBに要求記録が残っている場合に限られます。§10.3の「世代が異なる要求は実行せず、照会には確認不能」に不一致です。

   操作順序：
   - バックアップBを作成する。
   - 要求Rを適用する。
   - Bに復旧する。Rの記録は消える。
   - Rを照会すると「確認不能」ではなく「取消済み」になる。
   - 照会より先にRが再到着すると、新規要求として実行される。

   **修正案：** 操作・インポート・照会のすべてに要求の発行時のDB世代を持たせ、記録の有無にかかわらず現在世代と照合してください。CLIから後日照会できるよう、表示する要求識別情報にも世代を含める必要があります。

2. **高：要求記録だけのコミットでは、DB復旧を検出できない**

   対象：[core.go:210](/D:/home/source/go/tque/internal/server/core.go:210)、[core.go:388](/D:/home/source/go/tque/internal/server/core.go:388)、[core.go:436](/D:/home/source/go/tque/internal/server/core.go:436)、[sqlstore.go:444](/D:/home/source/go/tque/internal/sqlstore/sqlstore.go:444)。

   **確認済み：** `commit_token` はタスク等を変更する `Save` で更新されます。失敗記録、取消記録、結果詳細の削除、変更のない成功要求では更新されません。§10.3の「コミットごとに新しいランダム値」に不一致です。

   操作順序：
   - Bをバックアップする。
   - 未知の要求Rを照会し、取消済みとして永続化する。
   - タスクを変更せず停止し、Bに復旧する。
   - インスタンスIDとトークンが一致するため、世代が変わらない。
   - Rの遅延要求が実行される。

   **修正案：** タスクの `Revision` とは分離して、要求記録を含むDB変更の各コミットで識別トークンを更新し、コミット後に外部状態へ記録してください。指摘1と両方の修正が必要です。

3. **中：同時到着した同一ID・異なる内容を拒否しない**

   対象：[core.go:75](/D:/home/source/go/tque/internal/server/core.go:75)、[core.go:177](/D:/home/source/go/tque/internal/server/core.go:177)、[client.go:264](/D:/home/source/go/tque/internal/client/client.go:264)。

   **確認済み：** 受付表はIDに対する真偽値だけです。同じIDが処理中なら、内容を照合せず `pending` を返します。§5.2の内容との結び付けを満たしません。

   操作順序：内容Aの要求Rを処理中に、内容Bで同じRを送信する。Bへの `pending` 応答後、AのコミットとBの自動照会が続くと、BのクライアントはAの結果を成功として受け取れます。

   **修正案：** 受付表にも操作種別・内容ハッシュ・世代を保持し、異なる内容は直ちに `RequestIDMismatch` にしてください。

4. **高：TUIは再読込だけで結果不明の保持を解除する**

   対象：[model.go:534](/D:/home/source/go/tque/internal/tui/model.go:534)、[model.go:554](/D:/home/source/go/tque/internal/tui/model.go:554)、[model_test.go:251](/D:/home/source/go/tque/internal/tui/model_test.go:251)。

   **確認済み：** `r` の成功で `uncertain=false` になります。未確定要求を照会するためのIDを独立した状態として保持していません。§5.2は「再読込で変更が見えなくても確定とは扱わない」と決定しています。

   操作順序：要求Rの応答と照会が失敗する → TUIで `r` が成功する → 未確定表示が解除され、再び更新できる状態になる。再読込時点の一覧だけでは、Rの最終結果は確定しません。

   **修正案：** 未確定要求のID・世代・状態を一覧とは別に保持してください。再読込で解除せず、照会結果によって更新する必要があります。既存テストも現在の誤った解除を期待しています。

5. **高：保存成功後の再取得失敗を、未送信に分類し得る**

   対象：[backend.go:109](/D:/home/source/go/tque/internal/backend/backend.go:109)、[root.go:45](/D:/home/source/go/tque/cmd/root.go:45)、[model.go:550](/D:/home/source/go/tque/internal/tui/model.go:550)。

   **確認済み：** TUI用の `Reload=true` では、操作成功後に `Read` します。その接続が失敗すると、成功済みの操作結果とともに `NotSentError` が返ります。これは終了コード4に分類されるエラーですが、未送信なのは再取得です。

   操作順序：追加成功 → 再取得の接続失敗 → TUIに追加入力が残る → 再接続後にEnterで再追加する。`Document` がないため、成功済みでも入力画面を抜けない経路があります。

   **修正案：** 「操作成功・再取得失敗」を専用の結果として扱い、追加等を確定済みにしてください。要求IDも保持し、再取得だけを再試行します。通常CLIは `Reload=false` なので、この経路を通常CLIの終了コード4発生としては確認していません。

6. **高：停止再試行と自動復帰が競合し、新しいサーバーへの参照を失う**

   対象：[control.go:124](/D:/home/source/go/tque/internal/server/control.go:124)。

   **確認済み：** タイムアウト後の監視処理は `c.srv == srv` を確認しますが、`Stop` の成功経路は確認せず `c.srv=nil` にします。

   発生可能な順序：
   - 最初の停止がタイムアウトし、完了監視が残る。
   - 停止を再試行する。
   - 処理完了後、最初の監視が「停止済み」にする。
   - 新しい開始処理が、新しいサーバーを登録する。
   - 再試行した古い停止処理が戻り、新しい参照を消して「停止済み」にする。

   DBが開いているのに置換可能と表示されるため、§9.1に反します。これは静的に確認した競合経路で、実行再現は未実施です。

   **修正案：** 停止完了の反映を一元化し、すべての経路でサーバー個体または処理世代を確認してください。

7. **高：PowerShellのリリーススクリプトに構文不備がある**

   対象：[build-release.ps1:30](/D:/home/source/go/tque/scripts/build-release.ps1:30)、[build-installer.ps1:21](/D:/home/source/go/tque/scripts/build-installer.ps1:21)。

   **確認済み：** 30行目が `}"` になっており、余分な引用符があります。後続に閉じる引用符がなく、PowerShellスクリプトとして構文が成立しません。インストーラー作成もこのスクリプトを呼びます。

   **修正案：** 余分な引用符を除去し、両対応PowerShellで構文解析してください。今回、スクリプト実行はしていません。

8. **高：`--quit` はミューテックスを開けないエラーをすべて「停止済み」と扱う**

   対象：[main_windows.go:49](/D:/home/source/go/tque/cmd/tque-server/main_windows.go:49)、[tque.iss:82](/D:/home/source/go/tque/installer/tque.iss:82)。

   **確認済み：** `OpenMutex` のエラーがアクセス拒否等であっても0を返します。インストーラーはその0を信頼して置換・削除へ進みます。§9.2の「失敗は1」に不一致です。

   再現条件：サーバーのミューテックスが存在する一方、終了要求プロセスからの `SYNCHRONIZE` アクセスが拒否される状態で更新する。

   **修正案：** 対象不存在と確認できるエラーだけ0にし、その他は1にしてください。

9. **高：単一起動の範囲がユーザー単位ではなくセッション単位**

   対象：[main_windows.go:37](/D:/home/source/go/tque/cmd/tque-server/main_windows.go:37)。

   **確認済み：** 名前にSIDを含めていますが、名前空間が `Local\` なので別Windowsセッションには別のミューテックス・イベントが存在します。§9.1のユーザー単位の排他になっていません。

   再現条件：同じSID・プロファイルで、異なるセッションからサーバーを起動する。片方を停止済みにしても、もう片方の起動を防げません。`--quit` も別セッションの対象を検出できません。

   **修正案：** 同じユーザーの全セッションを対象にした排他と終了通知に変更してください。通常の同一セッションでの二重起動テストでは確認できません。

10. **中：リダイレクト先に通信保護規則を再適用しない**

    対象：[client.go:175](/D:/home/source/go/tque/internal/client/client.go:175)。

    **確認済み：** `CheckRedirect` がなく、接続前の検査は最初のURLだけです。Goの標準HTTPクライアントのリダイレクト処理に任せています。

    条件付きの再現：ピンが一致するHTTPS接続先が、同じホストの平文HTTPへ307を返す。追従先ではTLS検証が行われず、認証ヘッダーや再送する本文を平文で送る経路になります。

    現行のtqueの `Handler` 自体は、このリダイレクトを返しません。**接続先がリダイレクトを返す場合の問題**であり、現行サーバーの通常応答で漏えいすると断定するものではありません。

    **修正案：** APIクライアントではリダイレクトを拒否するのが明確です。許可する場合も、URL・平文制限・認証情報・ピンを再検査してください。

11. **中：空データのインポート成功後も未初期化のままになる**

    対象：[core.go:404](/D:/home/source/go/tque/internal/server/core.go:404)、[sqlstore.go:444](/D:/home/source/go/tque/internal/sqlstore/sqlstore.go:444)。

    **確認済み：** 新規DBへタスク0件・`high_id=0`を取り込むと、`Save` が早期returnし、`initialized` を更新しません。§11.3の「最初のインポート成功で初期化済み」に不一致です。

    操作順序：空の旧データを取り込む → 別の要求IDで別データを取り込む → 2回目も受け付ける。

    **修正案：** 初期化状態の変更を、タスク差分の有無から独立させて保存してください。

12. **中：番号予約の失敗を、永続化した失敗結果として返さない**

    対象：[core.go:240](/D:/home/source/go/tque/internal/server/core.go:240)。

    **確認済み：** 外部状態への予約に失敗すると `fail` を通らず、要求記録を残さずに返ります。DBが書ける状態でも、同じ要求IDを後から実行できてしまいます。

    操作順序：状態ファイルの保存だけを失敗させる → 要求Rを送る → 保存先を直す → 同じRを再送する。照会を先に行わなければ再実行されます。

    **修正案：** DBが利用可能ならSAVEPOINTへ戻して失敗記録をコミットしてください。失敗記録自体を永続化できなかった場合は、失敗確定と区別します。

13. **中：開始時・定期バックアップの失敗をトレイへ通知しない**

    対象：[server.go:167](/D:/home/source/go/tque/internal/server/server.go:167)、[server.go:234](/D:/home/source/go/tque/internal/server/server.go:234)、[tray_windows.go:67](/D:/home/source/go/tque/cmd/tque-server/tray_windows.go:67)。

    **確認済み：** 開始時と定期処理の失敗はログだけです。手動バックアップにあるトレイ通知の経路を通りません。§10.1の「トレイとログで通知」に不一致です。

    **修正案：** バックアップ結果をコントローラーへ通知し、バックアップ失敗をトレイに保持・表示してください。

14. **中：文書どおり停止・開始しても設定変更が反映されない**

    対象：[main_windows.go:110](/D:/home/source/go/tque/cmd/tque-server/main_windows.go:110)、[control.go:98](/D:/home/source/go/tque/internal/server/control.go:98)、[user-manual.ja.md:442](/D:/home/source/go/tque/docs/user-manual.ja.md:442)、[user-manual.md:506](/D:/home/source/go/tque/docs/user-manual.md:506)。

    **確認済み：** 設定はプロセス起動時に一度だけ読み、トレイの開始は保存済みの `Config` を使います。

    操作順序：起動後に `listen_tls` や `db_dir` を変更する → 文書どおり停止・開始する → 元の設定で動く。

    **修正案：** 開始時に設定を再読込するか、文書を「終了してプロセスを起動し直す」に変更してください。

15. **中：DB・バックアップのアクセス権を、文書の保証どおりに設定していない**

    対象：[server.go:108](/D:/home/source/go/tque/internal/server/server.go:108)、[backup.go:69](/D:/home/source/go/tque/internal/backup/backup.go:69)、[private_windows.go:13](/D:/home/source/go/tque/internal/fsutil/private_windows.go:13)、[user-manual.md:432](/D:/home/source/go/tque/docs/user-manual.md:432)。

    **確認済み：** 明示的なユーザー専用DACLを設定するのはサーバー状態フォルダーです。DB・バックアップは `MkdirAll(...,0700)` だけで、Windows用ACL設定を適用しません。

    再現条件：他ユーザーに読取権限を継承する既存のローカルフォルダーを `db_dir` に指定する。文書に反して、DBとバックアップが他ユーザーから読める構成になります。

    **修正案：** データ専用フォルダーと配下ファイルのACLを設定・検証するか、文書の保証範囲と必要な権限設定を正確にしてください。既定フォルダーから実際に情報が漏れていることを確認したわけではありません。

16. **低：日本語READMEとヘルプに廃止済みの親変更制限が残る**

    対象：[README.ja.md:75](/D:/home/source/go/tque/README.ja.md:75)、[root.go:188](/D:/home/source/go/tque/cmd/root.go:188)、[CHANGELOG.md:23](/D:/home/source/go/tque/CHANGELOG.md:23)。

    **確認済み：** READMEと `edit --parent` のヘルプは「同じファイル・同じ深さ」に限定すると記載します。一方、設計§4.7、CHANGELOG、実装はその制限を廃止しています。

    **修正案：** READMEとヘルプを、現在の親子関係検証に合わせて修正してください。

自動テストの不足は、設計§15に対して次のとおりです。「テストがある」項目でも、右欄の条件までは確認されていません。

| 重大度 | 対象と既存の根拠 | 不足している検証・追加案 |
|---|---|---|
| 高 | [core_test.go:249](/D:/home/source/go/tque/internal/server/core_test.go:249) | 復旧したDBに**残っていない要求**の照会・遅延到着。既存テストはバックアップに残る `pre` のみ確認 |
| 高 | [core_test.go:283](/D:/home/source/go/tque/internal/server/core_test.go:283)、[serverstate_test.go:40](/D:/home/source/go/tque/internal/serverstate/serverstate_test.go:40) | 状態ファイル保存の前後、DBコミットの前後での実際の中断。既存フックは予約成功後のエラーで、予約そのものの失敗ではない。要求記録だけを更新した復旧も追加 |
| 中 | [core_test.go:117](/D:/home/source/go/tque/internal/server/core_test.go:117) | 同一ID・異なる内容の同時要求、取消記録と到着の競合、失敗・取消の再起動後の維持 |
| 高 | [control_test.go:50](/D:/home/source/go/tque/internal/server/control_test.go:50) | 停止タイムアウト後の**再停止と再開始の交差**。実HTTP・インポート・バックアップ中の停止。既存はWaitGroupを人工的に保持する試験 |
| 高 | [main_windows.go:47](/D:/home/source/go/tque/cmd/tque-server/main_windows.go:47)、[tque.iss:74](/D:/home/source/go/tque/installer/tque.iss:74) | `--quit` の35秒超過、アクセス拒否、開始・移行中の終了、インストーラーの置換・削除中止、別セッションの排他。スモーク記録は自動回帰テストではない |
| 高 | [server_test.go:114](/D:/home/source/go/tque/internal/server/server_test.go:114)、[server_test.go:82](/D:/home/source/go/tque/internal/server/server_test.go:82) | 送信後切断→照会成功／失敗、未送信との分類、インポート応答喪失。既存は主に接続拒否とピン不一致。接続先上書き時の認証情報選択、リダイレクトも追加 |
| 中 | [importread_test.go:71](/D:/home/source/go/tque/internal/storage/importread_test.go:71)、[core_test.go:301](/D:/home/source/go/tque/internal/server/core_test.go:301) | 読込中のファイル追加・削除・変更を実際に発生させる試験、空インポート、全削除後の拒否、インポート応答喪失後の照会、外部状態の最大番号が旧データより大きい場合 |
| 中 | [backup_test.go:13](/D:/home/source/go/tque/internal/backup/backup_test.go:13) | 複製・検査・Sync・Renameの各失敗で、既存20世代を削除しないこと。既存は正常な23回の作成・整理が中心 |
| 高 | [model_test.go:216](/D:/home/source/go/tque/internal/tui/model_test.go:216)、[model_test.go:753](/D:/home/source/go/tque/internal/tui/model_test.go:753) | 結果不明の要求IDを再読込後も保持すること、編集中の切断→入力保持→再接続→再照合、保存成功後の再取得失敗。既存は一部を模擬し、結果不明の解除は誤った期待値 |
| 中 | [core_test.go:180](/D:/home/source/go/tque/internal/server/core_test.go:180)、[core_test.go:236](/D:/home/source/go/tque/internal/server/core_test.go:236) | 同一versionの異なる要求を同時実行して片方だけ成功すること、逆向き依存の同時追加、振り直しと別更新の並行実行。既存は順次実行が中心 |

文書については、指摘14〜16に加えて、次の記載も実装と一致していません。

- **中：復旧後は旧要求がすべて確認不能になるという説明。** [日本語マニュアル:549](/D:/home/source/go/tque/docs/user-manual.ja.md:549)、[英語マニュアル:548](/D:/home/source/go/tque/docs/user-manual.md:548)。指摘1・2の修正が必要です。
- **低：サーバーが動いていなければ常に終了コード4になるという説明。** [日本語マニュアル:55](/D:/home/source/go/tque/docs/user-manual.ja.md:55)。ローカルトークンも存在しない場合、[client.go:108](/D:/home/source/go/tque/internal/client/client.go:108) から `ConfigError` になり、終了コード1です。初回設定前と接続拒否を区別してください。
- **低：重複表示番号は常に `DuplicateIDs` という説明。** [日本語マニュアル:526](/D:/home/source/go/tque/docs/user-manual.ja.md:526)、[英語マニュアル:525](/D:/home/source/go/tque/docs/user-manual.md:525)。単一ファイル形式の重複は [storage.go:93](/D:/home/source/go/tque/internal/storage/storage.go:93) で `CorruptData` に包まれます。形式間でエラーを統一するか、文書を補足してください。

なお、SPKIのSHA-256によるピン照合、ループバック要求にもトークンを要求する処理、番号予約をDB保存・コミットより前に行う順序、検証失敗をSAVEPOINTへ戻して記録する基本経路は確認できました。通常のサーバーログへトークンや秘密鍵を直接出力する箇所は、確認した範囲では見つかっていません。

採用済みの固定サーバー方式や運用方針自体への異論はありません。上記は、その決定を実装で満たすための指摘です。


