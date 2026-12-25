package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"tque/internal/engine"
)

// formFields are the attributes on the edit screen (e), in display order.
var formFields = [...]struct{ label, hint string }{
	{"タイトル", "1〜200文字"},
	{"開始日", "YYYY-MM-DD / today / +Nd / 空欄で解除"},
	{"開始日時", "RFC3339形式 / 空欄で解除"},
	{"期日", "YYYY-MM-DD / today / +Nd / 空欄で解除"},
	{"進捗", "0..100:手動固定 / auto:自動集計"},
	{"依存先", "カンマ区切りID / 空欄で解除"},
	{"登録者", "空欄で解除"},
	{"担当者", "空欄で解除"},
}

const formLabelWidth = 10

// form is the draft of the edit screen. The selected field is edited in
// Model.input, so that all text entry shares one path.
type form struct {
	fields [len(formFields)]editor
	// before holds the values the draft is compared with; only changed fields
	// are saved.
	before [len(formFields)]string
	index  int
}

func formValues(v engine.View) [len(formFields)]string {
	progress := v.ProgressMode
	if progress == "manual" {
		progress = strconv.Itoa(v.Progress)
	}
	deps := []string{}
	for _, id := range v.DependsOn {
		deps = append(deps, strconv.FormatInt(id, 10))
	}
	return [...]string{v.Title, v.StartDate, v.StartAt, v.DueDate, progress, strings.Join(deps, ","), v.Registrant, v.Assignee}
}

func (m *Model) startForm(v engine.View) {
	m.form = form{before: formValues(v)}
	for i, s := range m.form.before {
		m.form.fields[i].set(s)
	}
	m.begin("form", v.Title)
}

func (m *Model) selectField(i int) {
	m.form.fields[m.form.index] = m.input
	m.form.index = max(0, min(len(formFields)-1, i))
	m.input = m.form.fields[m.form.index]
}

// draft returns the current text of every field.
func (m *Model) draft() [len(formFields)]string {
	var out [len(formFields)]string
	for i, f := range m.form.fields {
		out[i] = f.text
	}
	out[m.form.index] = m.input.text
	return out
}

// draftText is the unsaved input shown when editing has to be abandoned.
func (m *Model) draftText() string {
	if m.mode != "form" {
		return m.input.text
	}
	changed := []string{}
	for i, s := range m.draft() {
		if s != m.form.before[i] {
			changed = append(changed, formFields[i].label+"="+s)
		}
	}
	return strings.Join(changed, " / ")
}

// rebaseForm takes over the latest values after a conflict: untouched fields
// show them, and drafts are compared with them.
func (m *Model) rebaseForm() {
	v, ok := m.views[m.draftID]
	if m.mode != "form" || !ok {
		return
	}
	draft, latest := m.draft(), formValues(v)
	for i := range formFields {
		if draft[i] != m.form.before[i] {
			continue
		}
		m.form.fields[i].set(latest[i])
		if i == m.form.index {
			m.input.set(latest[i])
		}
	}
	m.form.before = latest
}

// fieldPatch adds one field of the draft to p.
func fieldPatch(p *engine.Patch, i int, s string) error {
	switch i {
	case 0:
		p.Title = &s
	case 1:
		p.Start = &s
	case 2:
		p.StartAt = &s
	case 3:
		p.Due = &s
	case 4:
		p.Progress = &s
	case 5:
		p.DepsSet = true
		if strings.TrimSpace(s) == "" {
			return nil
		}
		for _, part := range strings.Split(s, ",") {
			id, e := engine.ID(strings.TrimSpace(part))
			if e != nil {
				return e
			}
			p.Deps = append(p.Deps, id)
		}
	case 6:
		p.Registrant = &s
	case 7:
		p.Assignee = &s
	}
	return nil
}

// formPatch holds the changed fields only.
func (m *Model) formPatch() (engine.Patch, error) {
	var p engine.Patch
	for i, s := range m.draft() {
		if s == m.form.before[i] {
			continue
		}
		if e := fieldPatch(&p, i, s); e != nil {
			m.selectField(i)
			return p, fmt.Errorf("%s: %w", formFields[i].label, e)
		}
	}
	return p, nil
}

// selectRejected moves to the field that made the server refuse the save, if
// one changed field is invalid on its own, and returns its label.
func (m *Model) selectRejected() string {
	if m.mode != "form" {
		return ""
	}
	for i, s := range m.draft() {
		if s == m.form.before[i] {
			continue
		}
		r := engine.Request{Op: "edit", ID: m.draftID}
		if fieldPatch(&r.Patch, i, s) != nil {
			continue
		}
		d := m.doc
		d.Tasks = slices.Clone(m.doc.Tasks)
		if _, _, e := engine.Apply(&d, r, m.now()); e != nil {
			m.selectField(i)
			return formFields[i].label
		}
	}
	return ""
}

// inputLine shows the text being typed with its cursor, within width w.
func (m *Model) inputLine(w int) string {
	head := safe(m.input.text[:m.input.pos])
	left := max(0, ansi.StringWidth(head)-(w-4))
	return ansi.Cut(head+"|"+safe(m.input.text[m.input.pos:]), left, left+w)
}

// formLines is the edit screen without the notice and footer lines.
func (m *Model) formLines() []string {
	lines := []string{fmt.Sprintf("#%d の編集", m.draftID)}
	if v, ok := m.views[m.draftID]; ok {
		lines[0] += "  " + safe(v.Title)
	}
	draft := m.draft()
	count := m.height - 4
	start := max(0, m.form.index-count+1)
	for i := start; i < start+count; i++ {
		if i >= len(formFields) {
			lines = append(lines, "")
			continue
		}
		mark, value := " ", safe(draft[i])
		if i == m.form.index {
			mark, value = ">", m.inputLine(m.width-formLabelWidth-4)
		}
		changed := " "
		if draft[i] != m.form.before[i] {
			changed = "*"
		}
		lines = append(lines, mark+changed+pad(formFields[i].label, formLabelWidth)+"  "+value)
	}
	hint := formFields[m.form.index].hint
	if i := m.form.index; draft[i] != m.form.before[i] {
		before := safe(m.form.before[i])
		if before == "" {
			before = "なし"
		}
		hint += "  変更前: " + before
	}
	return append(lines, hint)
}
