//go:build windows

package main

import (
	"fmt"
	"strings"
	"sync"

	"fyne.io/systray"
	"golang.org/x/sys/windows"

	"tque/internal/server"
	"tque/internal/serverdir"
)

// idYes is the MessageBox result of the Yes button.
const idYes = 6

type tray struct {
	ctl      *server.Controller
	log      *logFile
	stateDir string // token, certificate (serverdir)

	once                              sync.Once
	status, start, stop, backup, exit *systray.MenuItem
	restart, showToken, renewToken    *systray.MenuItem
	mu                                sync.Mutex
	ready_                            bool
	// renewing allows one token renewal at a time, from the confirmation to
	// the closing of the result, so no result shows a token already replaced.
	renewing sync.Mutex
	// refreshing serialises refresh: it is called from several goroutines,
	// and each call reads the state while holding it, so the last call
	// always shows the latest state.
	refreshing sync.Mutex
	note       string
}

func (t *tray) ready() {
	systray.SetIcon(icon())
	systray.SetTooltip("tque server")
	t.status = systray.AddMenuItem("状態: 停止済み", "現在の状態と待受アドレス")
	t.status.Disable()
	systray.AddSeparator()
	t.start = systray.AddMenuItem("開始", "DBを開き、待受を開始します")
	t.stop = systray.AddMenuItem("停止", "受付を止め、処理の完了を待ってDBを閉じます")
	t.restart = systray.AddMenuItem("再起動", "停止して、設定を読み直して開始します")
	t.backup = systray.AddMenuItem("今すぐバックアップ", "DBのバックアップを作成します")
	systray.AddSeparator()
	t.showToken = systray.AddMenuItem("接続情報を表示", "クライアントの設定に写すトークンとフィンガープリントを表示します")
	t.renewToken = systray.AddMenuItem("トークンを再発行", "新しいトークンを発行します。古いトークンは直ちに使えなくなります")
	systray.AddSeparator()
	t.exit = systray.AddMenuItem("終了", "停止してトレイから消えます")
	t.mu.Lock()
	t.ready_ = true
	t.mu.Unlock()
	t.refresh()
	go t.loop()
	go t.run("start", func() error { return t.ctl.Start() })
}

func (t *tray) loop() {
	for {
		select {
		case <-t.start.ClickedCh:
			t.log.Printf("tray: start")
			go t.run("start", func() error { return t.ctl.Start() })
		case <-t.stop.ClickedCh:
			t.log.Printf("tray: stop")
			go t.run("stop", func() error { _, err := t.ctl.Stop(); return err })
		case <-t.restart.ClickedCh:
			t.log.Printf("tray: restart")
			go t.run("restart", func() error { return t.ctl.Restart() })
		case <-t.backup.ClickedCh:
			go t.run("backup", func() error {
				p, err := t.ctl.Backup()
				if err == nil {
					t.log.Printf("backup %s", p)
					t.setNote("バックアップ完了")
				}
				return err
			})
		case <-t.showToken.ClickedCh:
			go t.showConnection()
		case <-t.renewToken.ClickedCh:
			go t.renew()
		case <-t.exit.ClickedCh:
			go t.quit()
		}
	}
}

func message(text string, flags uint32) int32 {
	r, _ := windows.MessageBox(0, ptr(text), ptr("tque server"), flags|windows.MB_SETFOREGROUND|windows.MB_TOPMOST)
	return r
}

// connection is the text for the clients' config.json (§8.4).
func (t *tray) connection(token string, id serverdir.Identity) string {
	var b strings.Builder
	fmt.Fprintf(&b, "token: %s\nfingerprint: %s\n", token, id.Fingerprint)
	if addrs := t.ctl.Snapshot().Addrs; len(addrs) > 0 {
		fmt.Fprintf(&b, "待受: %s\n", strings.Join(addrs, ", "))
	}
	b.WriteString("\n各クライアントの ~/.tque/config.json の servers に写してください。Ctrl+C でこの画面の全文をコピーできます。")
	return b.String()
}

func (t *tray) showConnection() {
	id, err := serverdir.Load(t.stateDir)
	if err != nil {
		message("接続情報がありません。サーバーを一度開始してください。\n"+err.Error(), windows.MB_ICONERROR)
		return
	}
	message(t.connection(id.Token, id), windows.MB_OK|windows.MB_ICONINFORMATION)
}

func (t *tray) renew() {
	if !t.renewing.TryLock() {
		return
	}
	defer t.renewing.Unlock()
	id, err := serverdir.Load(t.stateDir)
	if err != nil {
		message("接続情報がありません。サーバーを一度開始してください。\n"+err.Error(), windows.MB_ICONERROR)
		return
	}
	if message("トークンを再発行します。古いトークンは直ちに使えなくなり、すべてのクライアントの設定を書き直す必要があります。続けますか。",
		windows.MB_YESNO|windows.MB_ICONWARNING|windows.MB_DEFBUTTON2) != idYes {
		return
	}
	tok, err := serverdir.RenewToken(t.stateDir)
	if err != nil {
		t.log.Printf("token renewal failed: %v", err)
		message("トークンの再発行に失敗しました。\n"+err.Error(), windows.MB_ICONERROR)
		return
	}
	t.log.Printf("token renewed")
	message("トークンを再発行しました。\n\n"+t.connection(tok, id), windows.MB_OK|windows.MB_ICONINFORMATION)
}

func (t *tray) run(what string, f func() error) {
	err := f()
	if err == server.ErrBusy {
		t.log.Printf("%s ignored: another operation is in progress", what)
	}
	if err != nil && err != server.ErrBusy {
		t.log.Printf("%s failed: %v", what, err)
		t.setNote(what + " に失敗: " + err.Error())
		t.refresh()
		if what == "start" || what == "restart" {
			// The tooltip is too short for a configuration error, which
			// names the file; show the whole reason.
			message("サーバーを開始できませんでした。\n\n"+err.Error()+
				"\n\n原因を取り除いてから（設定の誤りなら ~/.tque/config.json を直してから）、トレイの「開始」を選んでください。", windows.MB_ICONERROR)
		}
		return
	}
	if err == nil && what != "backup" {
		// Start, stop and restart leave a line, so the log tells whether
		// the server was running (backup logs its own line).
		s := t.ctl.Snapshot()
		t.log.Printf("%s", strings.TrimSpace(what+": "+s.State.Label()+" "+strings.Join(s.Addrs, ", ")))
	}
	t.refresh()
}

func (t *tray) setNote(s string) {
	t.mu.Lock()
	t.note = s
	t.mu.Unlock()
	t.refresh()
}

func (t *tray) refresh() {
	t.refreshing.Lock()
	defer t.refreshing.Unlock()
	t.mu.Lock()
	ok, note := t.ready_, t.note
	t.mu.Unlock()
	if !ok {
		return
	}
	s := t.ctl.Snapshot()
	label := "状態: " + s.State.Label()
	if len(s.Addrs) > 0 {
		label += "  " + strings.Join(s.Addrs, ", ")
	}
	if s.BackupErr != nil {
		label += "（バックアップ失敗）"
	}
	if s.State == server.Stopped && s.Err != nil {
		// Stopped by a configuration error (Controller.Start).
		label += "（設定エラー）"
	}
	if s.State == server.Failed {
		if s.DBClosed {
			label += "（DBは閉じています）"
		} else {
			label += "（DBは開いたまま。置き換え不可）"
		}
	}
	t.status.SetTitle(label)
	tip := "tque server: " + s.State.Label()
	if s.Err != nil {
		tip += "\n" + s.Err.Error()
	}
	if s.BackupErr != nil {
		tip += "\nバックアップ失敗: " + s.BackupErr.Error()
	}
	if note != "" {
		tip += "\n" + note
	}
	systray.SetTooltip(truncate(tip, 120))
	enable(t.start, s.CanStart())
	enable(t.stop, s.CanStop())
	enable(t.restart, s.CanRestart())
	enable(t.backup, s.CanBackup())
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func enable(m *systray.MenuItem, on bool) {
	if on {
		m.Enable()
	} else {
		m.Disable()
	}
}

// quit stops the server (cancelling a start or migration), removes the icon
// and ends the process (§9, §9.2).
func (t *tray) quit() {
	t.once.Do(func() {
		t.log.Printf("quitting")
		t.ctl.Quit()
		t.log.Printf("stopped: %s", fmt.Sprint(t.ctl.Snapshot().State.Label()))
		systray.Quit()
	})
}
