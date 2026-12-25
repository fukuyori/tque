package tui

import (
	tea "charm.land/bubbletea/v2"
	"context"
	"errors"
	"fmt"
	"github.com/charmbracelet/x/term"
	"os"
	"strconv"
	"strings"
	"time"
	"tque/internal/api"
	"tque/internal/engine"
	"tque/internal/model"
)

// Service is the server connection the TUI uses (backend.Service).
type Service interface {
	Read(ctx context.Context) (model.Document, error)
	// Execute applies r; check is what the user saw (§4.2), nil for adds.
	Execute(ctx context.Context, check *api.Check, r engine.Request) (engine.Result, error)
	Status(ctx context.Context) (api.Status, error)
	// Query returns the state of a request whose result was unknown.
	Query(ctx context.Context, id string) (api.OpStatus, error)
	Now() time.Time
}

// pollInterval is how often the server status is checked (§7).
const pollInterval = 2 * time.Second

type Model struct {
	service                        Service
	ctx                            context.Context
	dir                            string
	doc                            model.Document
	views                          map[int64]engine.View
	rows                           []engine.View
	treePrefixes                   map[int64]string
	children                       map[int64][]int64
	selected                       int64
	width, height, offset, matched int
	idWidth                        int
	collapsed                      map[int64]bool
	filter                         int
	search, sort, today            string
	mode, helpReturn               string
	input                          editor
	draftID, revision              int64
	previousSearch                 string
	busy, exitPending, uncertain   bool
	// uncertainID is the request whose result is unknown (§5.2).
	uncertainID string
	notice      string
	// warned is the notice text set by warn. The notice is a warning while it
	// still starts with that text, so appended details keep the warning and
	// any later plain notice clears it.
	warned  string
	page    int
	noColor bool
	// The --root task is tracked by internal identity so renumbering keeps it.
	// rootID is its current display ID; 0 shows every task.
	rootKey  string
	rootID   int64
	rootLost string
	// collapseDone (--collapse-done) closes completed parents when the root is set.
	collapseDone bool
	pick         []int64
	pickIndex    int
	pickValue    string
	// External changes are detected by polling the server status (§7);
	// pending holds a changed document until the list is shown again.
	lastPoll time.Time
	watching bool
	pending  *model.Document
	watchErr string
	// disconnected is set while the server cannot be reached; new edits and
	// saves are refused and drafts are kept (§7).
	disconnected bool
	// noteFile is the temporary file open in the external editor, or holding a
	// note that is being saved; noteBefore is the note when editing started.
	noteFile, noteBefore string
}
type watchMsg struct {
	doc  model.Document
	err  error
	same bool
}
type resultMsg struct {
	result    engine.Result
	err       error
	latest    *model.Document
	reloadErr error
}

// resolveMsg is the answer to querying an uncertain request, with the
// tasks read afterwards.
type resolveMsg struct {
	status   api.OpStatus
	queryErr error
	doc      model.Document
	readErr  error
}
type readMsg struct {
	doc model.Document
	err error
}
type dayMsg time.Time

// Run starts the TUI. location is the server shown in the title line. If the
// server cannot be reached at start, Run returns the error (§7).
func Run(ctx context.Context, s Service, location, root string, collapseDone bool) error {
	if !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd()) {
		return model.Err("InvalidInput", "TUI requires an interactive terminal")
	}
	d, e := s.Read(ctx)
	if e != nil {
		return e
	}
	m := New(s, location, d)
	m.ctx = ctx
	m.collapseDone = collapseDone
	if root != "" {
		if e := m.chooseRoot(root); e != nil {
			return e
		}
	}
	_, e = tea.NewProgram(m, tea.WithContext(ctx)).Run()
	return e
}

// chooseRoot resolves --root. Several matches open the root picker instead.
func (m *Model) chooseRoot(raw string) error {
	value, e := engine.RootValue(raw)
	if e != nil {
		return e
	}
	candidates := engine.RootCandidates(m.doc, value)
	switch len(candidates) {
	case 0:
		return model.Err("NotFound", "no task matches --root %q", value)
	case 1:
		m.setRoot(candidates[0])
	default:
		m.mode = "pick"
		m.pickValue = value
		m.pickIndex = 0
		m.pick = nil
		for _, t := range candidates {
			m.pick = append(m.pick, t.ID)
		}
	}
	return nil
}

// setRoot opens the root and all its descendants expanded; tasks outside the
// root keep the startup collapse. With collapseDone, completed parents in the
// root (the root included) stay collapsed.
func (m *Model) setRoot(t model.Task) {
	m.rootKey = t.InternalID
	m.rootID = t.ID
	open := map[int64]bool{t.ID: true}
	for changed := true; changed; {
		changed = false
		for _, c := range m.doc.Tasks {
			if c.ParentID != nil && open[*c.ParentID] && !open[c.ID] {
				open[c.ID], changed = true, true
			}
		}
	}
	for id := range open {
		delete(m.collapsed, id)
	}
	if m.collapseDone {
		done := map[int64]bool{}
		for _, c := range m.doc.Tasks {
			done[c.ID] = c.Status == "done"
		}
		for _, c := range m.doc.Tasks {
			if c.ParentID != nil && open[*c.ParentID] && done[*c.ParentID] {
				m.collapsed[*c.ParentID] = true
			}
		}
	}
	m.selected = t.ID
	m.offset = 0
	m.mode = "list"
	m.refresh()
}
func New(s Service, location string, d model.Document) *Model {
	m := &Model{service: s, ctx: context.Background(), dir: location, doc: d, width: 80, height: 24, collapsed: map[int64]bool{}, sort: "id", mode: "list", noColor: os.Getenv("NO_COLOR") != ""}
	m.today = m.now().Format(time.DateOnly)
	m.lastPoll = time.Now()
	// Start with every parent collapsed; tasks that become parents later stay expanded.
	for _, t := range d.Tasks {
		if t.ParentID != nil {
			m.collapsed[*t.ParentID] = true
		}
	}
	m.refresh()
	if len(d.Warnings) != 0 {
		m.warn(strings.Join(d.Warnings, "; "))
	}
	return m
}
func (m *Model) now() time.Time { return m.service.Now() }
func tick() tea.Cmd             { return tea.Tick(time.Second, func(t time.Time) tea.Msg { return dayMsg(t) }) }
func (m *Model) Init() tea.Cmd  { return tick() }
func (m *Model) filtered() bool { return m.search != "" || m.filter != 0 }
func (m *Model) refresh() {
	m.syncRoot()
	q := engine.Query{All: m.filter == 0, Tree: true, Search: m.search, Sort: m.sort, Today: m.today, DueToday: m.filter == 2, Overdue: m.filter == 3, Ready: m.filter == 4, Root: m.rootID}
	all, n := engine.Select(m.doc, q)
	m.matched = n
	m.views = engine.Views(m.doc)
	m.children = map[int64][]int64{}
	highest := int64(1)
	for _, t := range m.doc.Tasks {
		highest = max(highest, t.ID)
		if t.ParentID != nil {
			m.children[*t.ParentID] = append(m.children[*t.ParentID], t.ID)
		}
	}
	m.idWidth = len(strconv.FormatInt(highest, 10))
	m.rows = nil
	hide := -1
	for _, r := range all {
		if hide >= 0 && r.Depth > hide {
			continue
		}
		hide = -1
		m.rows = append(m.rows, r)
		if !m.filtered() && m.collapsed[r.ID] {
			hide = r.Depth
		}
	}
	m.treePrefixes = engine.TreePrefixes(m.rows)
	if m.index() < 0 {
		m.selected = 0
		for _, r := range m.rows {
			if !r.Context {
				m.selected = r.ID
				break
			}
		}
	}
	m.ensureVisible()
}

// syncRoot follows the root through renumbering and falls back to all tasks
// when it was deleted. The notice is appended after the current message.
func (m *Model) syncRoot() {
	if m.rootID == 0 {
		return
	}
	for _, t := range m.doc.Tasks {
		if m.rootKey != "" && t.InternalID == m.rootKey || m.rootKey == "" && t.ID == m.rootID {
			m.rootID = t.ID
			return
		}
	}
	m.rootLost = fmt.Sprintf("起点 #%d は削除されたため全体表示に切り替えました", m.rootID)
	m.rootKey, m.rootID = "", 0
}
func (m *Model) flushRootNotice() {
	if m.rootLost == "" {
		return
	}
	if m.notice == "" {
		m.warn(m.rootLost)
	} else {
		m.notice += " / " + m.rootLost
	}
	m.rootLost = ""
}
func (m *Model) index() int {
	for i, r := range m.rows {
		if r.ID == m.selected {
			return i
		}
	}
	return -1
}
func (m *Model) ensureVisible() {
	slots := m.listSlots()
	i := -1
	for line, row := range slots {
		if row >= 0 && m.rows[row].ID == m.selected {
			i = line
			break
		}
	}
	count := m.listHeight()
	if i < 0 {
		m.offset = 0
		return
	}
	if i < m.offset {
		m.offset = i
	}
	if i >= m.offset+count {
		m.offset = i - count + 1
	}
	m.offset = max(0, min(m.offset, max(0, len(slots)-count)))
}

// Blank separators occupy screen space but are not selectable task rows.
func (m *Model) listSlots() []int {
	slots := make([]int, 0, len(m.rows))
	for i := range m.rows {
		if engine.TreeGap(m.rows, i) {
			slots = append(slots, -1)
		}
		slots = append(slots, i)
	}
	return slots
}
func (m *Model) move(delta int) {
	if len(m.rows) == 0 {
		return
	}
	i := max(0, min(len(m.rows)-1, m.index()+delta))
	m.selected = m.rows[i].ID
	m.ensureVisible()
}

// Scroll the viewport while keeping selection on the same screen line.
// Skip separator lines, and leave both viewport and selection unchanged if
// no task can occupy that line before reaching the viewport boundary.
func (m *Model) scrollFixed(delta int) {
	slots := m.listSlots()
	line := -1
	for i, row := range slots {
		if row >= 0 && m.rows[row].ID == m.selected {
			line = i
			break
		}
	}
	anchor := line - m.offset
	if line < 0 || anchor < 0 || anchor >= m.listHeight() || delta == 0 {
		return
	}
	step := 1
	if delta < 0 {
		step = -1
	}
	last := max(0, len(slots)-m.listHeight())
	for offset := m.offset + step; offset >= 0 && offset <= last; offset += step {
		row := slots[offset+anchor]
		if row < 0 {
			continue
		}
		m.offset = offset
		m.selected = m.rows[row].ID
		return
	}
}

// warn shows a refused or failed operation; View draws it as a warning.
func (m *Model) warn(text string) {
	m.notice = text
	m.warned = text
}
func (m *Model) warning() bool { return m.warned != "" && strings.HasPrefix(m.notice, m.warned) }
func (m *Model) begin(mode, value string) {
	if m.disconnected && mode != "search" && mode != "goto" {
		m.warn("接続断のため編集できません。再接続を待っています")
		return
	}
	m.mode = mode
	m.input.set(value)
	m.draftID = m.selected
	m.revision = m.doc.Revision
}
func (m *Model) save(r engine.Request) tea.Cmd {
	if m.uncertain {
		m.warn("保存結果が不明です。rで結果を確認してください")
		return nil
	}
	if m.disconnected {
		m.warn("接続断のため保存できません。入力案を保持しています")
		return nil
	}
	m.busy = true
	if !m.editing() && m.mode != "delete" {
		m.draftID = r.ID
	}
	m.notice = "保存中..."
	check := m.check(r)
	s := m.service
	ctx := m.ctx
	return func() tea.Msg {
		res, e := s.Execute(ctx, check, r)
		msg := resultMsg{result: res, err: e}
		var typed *model.Error
		if errors.As(e, &typed) && typed.Kind == "Conflict" {
			d, re := s.Read(ctx)
			msg.reloadErr = re
			if re == nil {
				msg.latest = &d
			}
		}
		return msg
	}
}

// check describes what the user saw of the target (§4.2): its identity and
// version, and for a cascade delete the whole set that will be removed,
// hidden descendants included. Adds are not checked.
func (m *Model) check(r engine.Request) *api.Check {
	if r.Op == "add" {
		return nil
	}
	c := &api.Check{DBEpoch: m.doc.Epoch, Target: api.Expect{ID: r.ID}}
	byID := map[int64]model.Task{}
	for _, t := range m.doc.Tasks {
		byID[t.ID] = t
	}
	if t, ok := byID[r.ID]; ok {
		c.Target = api.Expect{ID: t.ID, InternalID: t.InternalID, Version: t.Version}
	}
	if r.Op == "rm" && r.Cascade {
		ids, _ := engine.Removal(m.doc, r.ID, true)
		for _, id := range ids {
			t := byID[id]
			c.Removal = append(c.Removal, api.Expect{ID: t.ID, InternalID: t.InternalID, Version: t.Version})
		}
	}
	return c
}

func (m *Model) read() tea.Cmd {
	m.busy = true
	return func() tea.Msg { d, e := m.service.Read(m.ctx); return readMsg{d, e} }
}

// resolve queries the uncertain request and then reads all tasks. Only the
// query settles the result: a reload alone does not (§5.2).
func (m *Model) resolve() tea.Cmd {
	m.busy = true
	s, ctx, id := m.service, m.ctx, m.uncertainID
	return func() tea.Msg {
		st, qe := s.Query(ctx, id)
		msg := resolveMsg{status: st, queryErr: qe}
		if qe == nil {
			msg.doc, msg.readErr = s.Read(ctx)
		}
		return msg
	}
}

// watch polls the server status every pollInterval and reads all tasks when
// the revision or DB epoch changed (§7). Unlike r it does not block keys.
// Saving and uncertain states are left to the save result and the reload.
func (m *Model) watch() tea.Cmd {
	if m.watching || m.busy || m.uncertain || time.Since(m.lastPoll) < pollInterval {
		return nil
	}
	m.lastPoll = time.Now()
	m.watching = true
	s, ctx := m.service, m.ctx
	epoch, rev := m.doc.Epoch, m.doc.Revision
	return func() tea.Msg {
		st, e := s.Status(ctx)
		if e != nil {
			return watchMsg{err: e}
		}
		if st.DBEpoch == epoch && st.Revision == rev {
			return watchMsg{same: true}
		}
		d, e := s.Read(ctx)
		return watchMsg{doc: d, err: e}
	}
}

// newer reports whether d is a later state than the current document.
func (m *Model) newer(d model.Document) bool {
	return d.Epoch != m.doc.Epoch || d.Revision > m.doc.Revision
}

func (m *Model) watched(msg watchMsg) {
	m.watching = false
	if msg.err != nil {
		// Keep the current view and drafts, refuse edits, and retry.
		m.disconnected = true
		if text := msg.err.Error(); text != m.watchErr {
			m.watchErr = text
			m.warn("接続断: " + text)
		}
		return
	}
	m.watchErr = ""
	if m.disconnected {
		m.disconnected = false
		m.notice = "再接続しました"
	}
	if msg.same || m.busy || m.uncertain {
		return
	}
	if !m.newer(msg.doc) {
		return // Our own save, or nothing new.
	}
	if m.mode == "list" {
		m.applyExternal(msg.doc)
		return
	}
	if m.pending == nil {
		m.notice = "外部で更新されました。一覧に戻ると反映します"
	}
	m.pending = &msg.doc
}
func (m *Model) applyExternal(d model.Document) {
	m.pending = nil
	m.acceptDocument(d)
	m.refresh()
	m.notice = "外部の変更を反映しました"
	if len(d.Warnings) != 0 {
		m.warn(strings.Join(d.Warnings, "; "))
	}
}

// afterUpdate applies a deferred external change once the list is shown.
func (m *Model) afterUpdate() {
	if p := m.pending; p != nil && m.mode == "list" && !m.busy && !m.uncertain {
		if m.newer(*p) {
			m.applyExternal(*p)
		} else {
			m.pending = nil
		}
	}
	m.flushRootNotice()
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	defer m.afterUpdate()
	switch msg := msg.(type) {
	case watchMsg:
		m.watched(msg)
		return m, nil
	case noteMsg:
		return m, m.finishNote(msg)
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.ensureVisible()
		return m, nil
	case dayMsg:
		day := m.now().Format(time.DateOnly)
		if day != m.today {
			m.today = day
			m.refresh()
		}
		return m, tea.Batch(tick(), m.watch())
	case readMsg:
		m.busy = false
		exitPending := m.exitPending
		m.exitPending = false
		if msg.err != nil {
			m.warn(msg.err.Error())
			return m, nil
		}
		wasUncertain := m.uncertain
		m.pending = nil
		m.acceptDocument(msg.doc)
		if m.uncertainID != "" {
			// Only a query settles an uncertain request.
			m.mode = "list"
			m.refresh()
			m.notice = "再読込しました。保存結果が不明な操作はrで確認してください"
			return m, nil
		}
		m.uncertain = false
		m.mode = "list"
		m.refresh()
		m.notice = "再読込しました"
		if wasUncertain {
			m.notice += "。保存結果が不明だった操作は内容を確認してください"
		}
		if exitPending {
			return m, tea.Quit
		}
		return m, nil
	case resolveMsg:
		m.busy = false
		if msg.queryErr != nil {
			m.warn("結果を確認できません: " + msg.queryErr.Error() + " / 再送しません。rで再確認")
			return m, nil
		}
		var note string
		switch msg.status.State {
		case api.StatePending:
			m.notice = "前回の操作はまだ処理中です。少し待ってrで再確認してください"
			return m, nil
		case api.StateSucceeded:
			note = "前回の操作は保存されていました"
		case api.StateFailed:
			note = "前回の操作は保存されていません（失敗確定）"
			if msg.status.Error != nil {
				note += ": " + msg.status.Error.Message
			}
		case api.StateCancelled:
			note = "前回の操作はサーバーに届いていません。もう一度操作できます"
		default:
			note = "前回の操作の結果は確認できません（" + msg.status.State.Label() + "）。一覧で内容を確認してください"
		}
		m.uncertain, m.uncertainID = false, ""
		m.pending = nil
		m.mode = "list"
		if msg.readErr == nil {
			m.acceptDocument(msg.doc)
		} else {
			note += " / 再読込失敗: " + msg.readErr.Error()
			m.lastPoll = time.Time{}
		}
		m.refresh()
		m.notice = note
		return m, nil
	case resultMsg:
		m.busy = false
		var reloadFailed *model.Error
		if errors.As(msg.err, &reloadFailed) && reloadFailed.Kind == "ReloadFailed" {
			// Saved; only the reload failed. Leave the input so it is not
			// sent again, and let the next status check reload.
			m.noteSaved(true)
			m.mode = "list"
			m.input.set("")
			m.lastPoll = time.Time{}
			m.notice = fmt.Sprintf("#%d 保存済み。一覧の再読込に失敗: %s", msg.result.ID, reloadFailed.Message)
			if m.exitPending {
				return m, tea.Quit
			}
			return m, nil
		}
		if msg.err != nil {
			m.exitPending = false
			m.warn(msg.err.Error())
			var typed *model.Error
			if errors.As(msg.err, &typed) && typed.Kind == "CommitUncertain" {
				m.uncertain = true
				m.uncertainID = typed.RequestID
				m.notice += " / rで結果を確認。再送しません"
			}
			if msg.latest != nil {
				numbersChanged := m.acceptDocument(*msg.latest)
				m.refresh()
				m.revision = m.doc.Revision
				if m.noteFile != "" {
					// The note text is in the temporary file, not in the input line.
				} else if numbersChanged && m.mode != "search" {
					m.notice += " / 番号が変更されたため編集中止。入力案: " + m.input.text
					m.mode = "list"
				} else if _, ok := m.views[m.draftID]; !ok && m.mode != "add" && m.mode != "search" {
					m.notice += " / 対象が消えたため編集中止。入力案: " + m.input.text
					m.mode = "list"
				} else {
					m.notice += " / 最新値は下部詳細を確認。入力案を保持しています"
				}
			}
			if msg.reloadErr != nil {
				m.notice += " / 再読込失敗: " + msg.reloadErr.Error()
				m.uncertain = true
			}
			if msg.result.Changed && msg.result.Document.Tasks != nil {
				m.acceptDocument(msg.result.Document)
				m.refresh()
				m.mode = "list"
			}
			m.noteSaved(msg.result.Changed)
			return m, nil
		}
		m.noteSaved(true)
		oldIndex := m.index()
		id := msg.result.ID
		m.acceptDocument(msg.result.Document)
		m.mode = "list"
		m.input.set("")
		// Expand the new/changed task's ancestors before rebuilding the view.
		byID := engine.Views(m.doc)
		if v, ok := byID[id]; ok {
			for p := v.ParentID; p != nil; p = byID[*p].ParentID {
				delete(m.collapsed, *p)
			}
		}
		m.selected = id
		m.refresh()
		visible := false
		for _, r := range m.rows {
			if r.ID == id {
				visible = true
				break
			}
		}
		m.notice = fmt.Sprintf("#%d 保存済み", id)
		if len(msg.result.Renumbered) > 0 {
			m.notice = "番号変更: " + engine.FormatIDChanges(msg.result.Renumbered)
		}
		if !msg.result.Changed {
			m.notice = fmt.Sprintf("#%d 変更なし", id)
		}
		if !visible {
			m.notice += "（削除済み、または現在の条件では非表示）"
			if len(m.rows) > 0 {
				m.selected = m.rows[max(0, min(oldIndex, len(m.rows)-1))].ID
			}
			m.ensureVisible()
		}
		if m.exitPending {
			return m, tea.Quit
		}
		return m, nil
	case tea.PasteMsg:
		if !m.busy && !m.uncertain && m.width >= 40 && m.height >= 10 && m.editing() {
			m.input.insert(msg.Content)
			if m.mode == "search" {
				m.search = m.input.text
				m.refresh()
			}
		}
		return m, nil
	case tea.KeyPressMsg:
		k := msg.String()
		if m.busy {
			if k == "ctrl+c" {
				m.exitPending = true
				m.notice = "処理中。保存成功後に終了します"
			}
			return m, nil
		}
		if k == "ctrl+c" {
			return m, tea.Quit
		}
		if m.width < 40 || m.height < 10 {
			if k == "q" {
				return m, tea.Quit
			}
			return m, nil
		}
		if m.mode == "pick" {
			switch k {
			case "up", "k":
				m.pickIndex = max(0, m.pickIndex-1)
			case "down", "j":
				m.pickIndex = min(len(m.pick)-1, m.pickIndex+1)
			case "pgup":
				m.pickIndex = max(0, m.pickIndex-m.pickHeight())
			case "pgdown":
				m.pickIndex = min(len(m.pick)-1, m.pickIndex+m.pickHeight())
			case "enter":
				for _, t := range m.doc.Tasks {
					if t.ID == m.pick[m.pickIndex] {
						m.setRoot(t)
						break
					}
				}
			case "esc":
				m.mode = "list"
			case "q":
				return m, tea.Quit
			}
			return m, nil
		}
		if m.mode == "help" || m.mode == "detail" {
			if k == "esc" || m.mode == "help" && k == "?" {
				if m.mode == "help" {
					m.mode = m.helpReturn
				} else {
					m.mode = "list"
				}
				m.page = 0
				return m, nil
			}
			switch k {
			case "up", "k":
				m.page = max(0, m.page-1)
			case "down", "j":
				m.page = min(m.maxPage(), m.page+1)
			case "pgdown":
				m.page = min(m.maxPage(), m.page+max(1, m.height-3))
			case "pgup":
				m.page = max(0, m.page-max(1, m.height-3))
			case "q":
				return m, tea.Quit
			}
			return m, nil
		}
		if m.uncertain {
			switch k {
			case "r":
				if m.uncertainID != "" {
					return m, m.resolve()
				}
				return m, m.read()
			case "q":
				return m, tea.Quit
			case "?":
				m.helpReturn = m.mode
				m.mode = "help"
				m.page = 0
			case "enter":
				if m.selected != 0 {
					m.mode = "detail"
					m.page = 0
				}
			}
			return m, nil
		}
		if m.mode == "delete" {
			switch k {
			case "y":
				return m, m.save(engine.Request{Op: "rm", ID: m.draftID, Cascade: true})
			case "n", "q", "esc", "enter":
				m.mode = "list"
			case "?":
				m.helpReturn = m.mode
				m.mode = "help"
				m.page = 0
			}
			return m, nil
		}
		if m.editing() {
			if m.mode == "search" {
				switch k {
				case "up":
					m.move(-1)
					return m, nil
				case "down":
					m.move(1)
					return m, nil
				case "pgup":
					m.move(-m.listHeight())
					return m, nil
				case "pgdown":
					m.move(m.listHeight())
					return m, nil
				}
			}
			if k == "esc" {
				if m.mode == "search" {
					m.search = m.previousSearch
					m.refresh()
				}
				m.mode = "list"
				return m, nil
			}
			if k == "enter" {
				if m.mode == "goto" {
					m.goToID()
					return m, nil
				}
				if m.mode == "search" {
					m.mode = "list"
					return m, nil
				}
				r, e := m.request()
				if e != nil {
					m.warn(e.Error())
					return m, nil
				}
				return m, m.save(r)
			}
			switch k {
			case "left", "right", "home", "end", "backspace", "delete", "ctrl+a", "ctrl+e":
				m.input.key(k)
			default:
				if msg.Text != "" {
					m.input.insert(msg.Text)
				}
			}
			if m.mode == "search" {
				m.search = m.input.text
				m.refresh()
			}
			return m, nil
		}
		switch k {
		case "q":
			return m, tea.Quit
		case "up", "k":
			m.move(-1)
		case "down", "j":
			m.move(1)
		case "J", "shift+j", "shift+J":
			m.scrollFixed(1)
		case "K", "shift+k", "shift+K":
			m.scrollFixed(-1)
		case "pgup":
			m.move(-m.listHeight())
		case "pgdown":
			m.move(m.listHeight())
		case "?":
			m.helpReturn = m.mode
			m.mode = "help"
			m.page = 0
		case "r":
			return m, m.read()
		case "/":
			m.previousSearch = m.search
			m.begin("search", m.search)
		case "g":
			m.begin("goto", "")
		case "esc":
			m.search = ""
			m.refresh()
		case "f":
			m.filter = (m.filter + 1) % 5
			m.refresh()
		case "c":
			if m.filter == 0 {
				m.filter = 1
			} else {
				m.filter = 0
			}
			m.refresh()
		case "o":
			if m.sort == "id" {
				m.sort = "due"
			} else if m.sort == "due" {
				m.sort = "name"
			} else {
				m.sort = "id"
			}
			m.refresh()
		case "A":
			if m.rootID != 0 {
				// Under --root a new top-level task would be hidden at once.
				m.begin("child", "")
				m.draftID = m.rootID
			} else {
				m.begin("add", "")
			}
		default:
			v, ok := m.views[m.selected]
			if !ok {
				m.warn("対象タスクがありません")
				return m, nil
			}
			switch k {
			case "enter":
				m.mode = "detail"
				m.page = 0
			case "left":
				if !m.filtered() && !m.collapsed[v.ID] && len(m.children[v.ID]) > 0 {
					m.collapsed[v.ID] = true
					m.refresh()
				} else if v.ParentID != nil && v.ID != m.rootID {
					m.selected = *v.ParentID
					m.ensureVisible()
				}
			case "right":
				if !m.filtered() && m.collapsed[v.ID] {
					delete(m.collapsed, v.ID)
					m.refresh()
				} else {
					i := m.index()
					if i >= 0 && i+1 < len(m.rows) && m.rows[i+1].ParentID != nil && *m.rows[i+1].ParentID == v.ID {
						m.move(1)
					}
				}
			case "space":
				m.revision = m.doc.Revision
				op := "done"
				if v.Status == "done" {
					op = "undone"
				}
				return m, m.save(engine.Request{Op: op, ID: v.ID})
			case "+", "-":
				if v.Status == "done" {
					m.warn("先にSpaceで未完了に戻してください")
					return m, nil
				}
				n := 10
				if k == "-" {
					n = -10
				}
				p := strconv.Itoa(max(0, min(100, v.EffectiveProgress+n)))
				m.revision = m.doc.Revision
				return m, m.save(engine.Request{Op: "edit", ID: v.ID, Patch: engine.Patch{Progress: &p}})
			case "a":
				m.begin("child", "")
			case "e":
				m.begin("title", v.Title)
			case "i":
				m.begin("renumber", strconv.FormatInt(v.ID, 10))
			case "s":
				m.begin("start", v.StartDate)
			case "d":
				m.begin("due", v.DueDate)
			case "t":
				m.begin("startat", v.StartAt)
			case "R":
				m.begin("registrant", v.Registrant)
			case "w":
				m.begin("assignee", v.Assignee)
			case "p":
				value := v.ProgressMode
				if value == "manual" {
					value = strconv.Itoa(v.Progress)
				}
				m.begin("progress", value)
			case "l":
				ids := []string{}
				for _, id := range v.DependsOn {
					ids = append(ids, strconv.FormatInt(id, 10))
				}
				m.begin("deps", strings.Join(ids, ","))
			case "n":
				return m, m.startNote(v)
			case "x", "delete":
				ids, e := engine.Removal(m.doc, v.ID, true)
				if e != nil {
					m.warn(e.Error())
					return m, nil
				}
				m.begin("delete", "")
				m.notice = fmt.Sprintf("#%d と子孫を含む計%d件を削除（画面に出ていない子孫も対象）", v.ID, len(ids))
			}
		}
	}
	return m, nil
}
func (m *Model) editing() bool {
	switch m.mode {
	case "add", "child", "title", "start", "due", "startat", "registrant", "assignee", "progress", "deps", "search", "renumber", "goto":
		return true
	}
	return false
}

// goToID opens collapsed ancestors only when the target belongs to the current query.
func (m *Model) goToID() {
	id, err := engine.ID(m.input.text)
	if err != nil {
		m.warn("タスク番号は正の整数で入力してください")
		return
	}
	v, ok := m.views[id]
	if !ok {
		m.warn(fmt.Sprintf("#%d は存在しません", id))
		return
	}
	q := engine.Query{All: m.filter == 0, Tree: true, Search: m.search, Sort: m.sort, Today: m.today, DueToday: m.filter == 2, Overdue: m.filter == 3, Ready: m.filter == 4, Root: m.rootID}
	rows, _ := engine.Select(m.doc, q)
	for _, row := range rows {
		if row.ID != id {
			continue
		}
		for p := v.ParentID; p != nil; p = m.views[*p].ParentID {
			delete(m.collapsed, *p)
		}
		m.selected = id
		m.mode = "list"
		m.refresh()
		m.notice = fmt.Sprintf("#%d へ移動しました", id)
		return
	}
	m.warn(fmt.Sprintf("#%d は現在の表示条件・起点の範囲外です", id))
}

func (m *Model) request() (engine.Request, error) {
	r := engine.Request{Op: "edit", ID: m.draftID}
	s := m.input.text
	switch m.mode {
	case "renumber":
		id, err := engine.ID(s)
		if err != nil {
			return r, err
		}
		r.Op, r.NewID = "renumber", id
	case "add", "child":
		r.Op = "add"
		r.Patch.Title = &s
		if m.mode == "child" {
			p := m.draftID
			r.Patch.ParentSet = true
			r.Patch.Parent = &p
		}
	case "title":
		r.Patch.Title = &s
	case "start":
		r.Patch.Start = &s
	case "due":
		r.Patch.Due = &s
	case "startat":
		r.Patch.StartAt = &s
	case "registrant":
		r.Patch.Registrant = &s
	case "assignee":
		r.Patch.Assignee = &s
	case "progress":
		r.Patch.Progress = &s
	case "deps":
		r.Patch.DepsSet = true
		if s != "" {
			for _, v := range strings.Split(s, ",") {
				id, e := engine.ID(strings.TrimSpace(v))
				if e != nil {
					return r, e
				}
				r.Patch.Deps = append(r.Patch.Deps, id)
			}
		}
	}
	return r, nil
}

// acceptDocument preserves task identity across external or local renumbering.
// A removed task must not silently select a different task reusing its number.
func (m *Model) acceptDocument(next model.Document) bool {
	// A fresh read or save supersedes any previously deferred snapshot.
	m.pending = nil
	oldKeys := map[int64]string{}
	newIDs := map[string]int64{}
	changed := false
	for _, t := range m.doc.Tasks {
		oldKeys[t.ID] = t.InternalID
	}
	for _, t := range next.Tasks {
		if t.InternalID != "" {
			newIDs[t.InternalID] = t.ID
		}
	}
	translate := func(id int64) int64 {
		key := oldKeys[id]
		if key == "" {
			return id
		}
		return newIDs[key]
	}
	for id, key := range oldKeys {
		if key != "" && newIDs[key] != id {
			changed = true
		}
	}
	m.selected = translate(m.selected)
	m.draftID = translate(m.draftID)
	if m.rootKey == "" && m.rootID != 0 {
		m.rootID = translate(m.rootID)
	}
	collapsed := map[int64]bool{}
	for id, value := range m.collapsed {
		if newID := translate(id); newID != 0 {
			collapsed[newID] = value
		}
	}
	m.collapsed = collapsed
	m.doc = next
	return changed
}
