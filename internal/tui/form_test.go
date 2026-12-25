package tui

import (
	"context"
	"strings"
	"testing"

	"tque/internal/engine"
)

func fill(m *Model, field int, text string) {
	m.selectField(field)
	m.input.set(text)
}

func TestFormSavesChangedFieldsAtOnce(t *testing.T) {
	m := testModel(t)
	revision := m.doc.Revision
	press(m, "e")
	press(m, "down")
	m.input.set("2026-10-21")
	press(m, "down")
	press(m, "down")
	press(m, "+")
	if m.form.index != 3 || m.input.text != m.form.before[3]+"+" {
		t.Fatal(m.form.index, m.input.text)
	}
	m.input.set("2026-10-30")
	fill(m, 4, "40")
	fill(m, 7, "担当")
	if v := m.View().Content; !strings.Contains(v, "*期日") || !strings.Contains(v, " *進捗") || strings.Contains(v, "*タイトル") {
		t.Fatal(v)
	}
	r, e := m.request()
	if e != nil || r.Patch.Title != nil || r.Patch.StartAt != nil || r.Patch.DepsSet || r.Patch.Registrant != nil {
		t.Fatal("untouched fields must not be sent", r.Patch, e)
	}
	m.Update(press(m, "enter")())
	v := m.views[1]
	if m.mode != "list" || v.StartDate != "2026-10-21" || v.DueDate != "2026-10-30" || v.Progress != 40 || v.Assignee != "担当" || m.doc.Revision != revision+1 {
		t.Fatal(m.mode, m.notice, v, m.doc.Revision, revision)
	}
	// Nothing changed: nothing is sent. Esc drops the draft.
	press(m, "e")
	if press(m, "enter") != nil || m.mode != "list" || !strings.Contains(m.notice, "変更なし") {
		t.Fatal(m.mode, m.notice)
	}
	press(m, "e")
	m.input.set("dropped")
	press(m, "esc")
	press(m, "e")
	if m.input.text == "dropped" || m.form.index != 0 {
		t.Fatal("draft kept after Esc")
	}
}

func TestFormPointsAtRejectedField(t *testing.T) {
	for field, text := range map[int]string{0: "", 1: "bad", 2: "bad", 3: "bad", 4: "101", 5: "x", 6: "a\tb"} {
		m := testModel(t)
		press(m, "e")
		fill(m, 7, "valid")
		fill(m, field, text)
		m.selectField(7)
		if c := press(m, "enter"); c != nil {
			m.Update(c())
		}
		if m.mode != "form" || m.form.index != field || !m.warning() || !strings.HasPrefix(m.notice, formFields[field].label) || m.form.fields[7].text != "valid" {
			t.Fatal(field, m.mode, m.form.index, m.notice)
		}
		if d, _ := m.service.Read(context.Background()); d.Tasks[0].Assignee != "" {
			t.Fatal("part of a rejected form was saved")
		}
	}
}

func TestFormConflictKeepsBothChanges(t *testing.T) {
	m := testModel(t)
	press(m, "e")
	fill(m, 7, "mine")
	title, due := "external", "2026-11-01"
	if _, e := m.service.Execute(context.Background(), nil, engine.Request{Op: "edit", ID: 1, Patch: engine.Patch{Title: &title, Due: &due}}); e != nil {
		t.Fatal(e)
	}
	m.Update(press(m, "enter")())
	if m.mode != "form" || !strings.Contains(m.notice, "Conflict") || m.draft()[0] != title || m.draft()[3] != due || m.draft()[7] != "mine" {
		t.Fatal(m.mode, m.notice, m.draft())
	}
	m.Update(press(m, "enter")())
	if v := m.views[1]; v.Title != title || v.DueDate != due || v.Assignee != "mine" {
		t.Fatal(v)
	}
}

// The former keys for single attributes do nothing.
func TestRemovedEditKeys(t *testing.T) {
	m := testModel(t)
	for _, k := range []string{"s", "t", "d", "p", "l", "R", "w", "n"} {
		if c := press(m, k); c != nil || m.mode != "list" || m.busy {
			t.Fatal(k, m.mode)
		}
	}
}
