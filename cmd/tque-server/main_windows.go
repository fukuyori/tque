//go:build windows

package main

import (
	"flag"
	"fmt"
	"os"
	"time"
	"unsafe"

	"fyne.io/systray"
	"golang.org/x/sys/windows"

	"tque/internal/server"
	"tque/internal/serverdir"
)

func userSID() (string, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String(), nil
}

// Object names are per user (R8). They live in the Global\ namespace so
// that one server runs per user across all of the user's sessions (a Local\
// name would be per session). The SID keeps users apart.
func names(sid string) (mutex, quit string) {
	return `Global\tque-server-` + sid, `Global\tque-server-quit-` + sid
}

// objectSA grants the objects to this user and SYSTEM only, so a process of
// the same user in another session can open them.
func objectSA(sid string) (*windows.SecurityAttributes, error) {
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + sid + ")(A;;GA;;;SY)")
	if err != nil {
		return nil, err
	}
	return &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}, nil
}

func ptr(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }

// runQuit asks the running server to quit and waits until its process
// releases the single-instance mutex: 0 = exited or not running, 1 = not
// within quitWait or failed (§9.2).
func runQuit(sid string) int {
	mname, qname := names(sid)
	m, err := windows.OpenMutex(windows.SYNCHRONIZE, false, ptr(mname))
	if err == windows.ERROR_FILE_NOT_FOUND {
		return 0 // not running
	}
	if err != nil {
		// Running state unknown (e.g. access denied): do not let the
		// installer replace files (§9.2).
		fmt.Fprintln(os.Stderr, "cannot check the tque server:", err)
		return 1
	}
	defer windows.CloseHandle(m)
	ev, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, ptr(qname))
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot signal the tque server:", err)
		return 1
	}
	err = windows.SetEvent(ev)
	windows.CloseHandle(ev)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot signal the tque server:", err)
		return 1
	}
	r, err := windows.WaitForSingleObject(m, uint32(quitWait/time.Millisecond))
	switch r {
	case windows.WAIT_OBJECT_0, windows.WAIT_ABANDONED:
		windows.ReleaseMutex(m)
		return 0
	}
	fmt.Fprintln(os.Stderr, "the tque server did not exit in time", err)
	return 1
}

// main runs the tray. The server is started at logon from the HKCU Run key (§9).
func main() {
	quit := flag.Bool("quit", false, "(installer) stop the running server and wait for it to exit")
	showVersion := flag.Bool("version", false, "show the version of this file")
	flag.Parse()
	if *showVersion {
		// A message box, because this program has no console.
		windows.MessageBox(0, ptr(serverName()), ptr("tque server"), windows.MB_OK|windows.MB_ICONINFORMATION)
		return
	}
	sid, err := userSID()
	if err != nil {
		fatal(err)
	}
	if *quit {
		os.Exit(runQuit(sid))
	}
	mname, qname := names(sid)
	sa, err := objectSA(sid)
	if err != nil {
		fatal(err)
	}
	m, err := windows.CreateMutex(sa, true, ptr(mname))
	if err == windows.ERROR_ALREADY_EXISTS {
		return // another instance of this user is running (R8)
	}
	if err != nil {
		fatal(err)
	}
	defer windows.CloseHandle(m)
	quitEvent, err := windows.CreateEvent(sa, 0, 0, ptr(qname))
	if err != nil {
		fatal(err)
	}
	if err := checkVersion(); err != nil {
		fatal(err)
	}
	stateDir, err := serverdir.Dir()
	if err != nil {
		fatal(err)
	}
	log, err := openLog(stateDir)
	if err != nil {
		fatal(err)
	}
	defer log.Close()
	// A configuration error does not end the process: the first start (in
	// the tray) reports it and the server stays resident, stopped, until the
	// file is fixed and 開始 is chosen.
	cfg, _ := loadConfig(stateDir, log.Printf)
	ctl := server.NewController(cfg)
	// Reread config.json at every start, so stop and start applies edits.
	ctl.Load = func() (server.Config, error) { return loadConfig(stateDir, log.Printf) }
	t := &tray{ctl: ctl, log: log, stateDir: stateDir}
	ctl.OnChange = func(server.Snapshot) { t.refresh() }
	go func() {
		windows.WaitForSingleObject(quitEvent, windows.INFINITE)
		log.Printf("quit requested by the installer")
		t.quit()
	}()
	systray.Run(t.ready, func() {})
	windows.ReleaseMutex(m)
}

func fatal(err error) {
	windows.MessageBox(0, ptr("tque-server: "+err.Error()), ptr("tque server"), windows.MB_ICONERROR)
	os.Exit(1)
}
