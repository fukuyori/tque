package storage

import (
	"bytes"
	"fmt"
	"testing"
)

const legacyTasks = `{"schema_version":2,"revision":5,"tasks":[{"id":6,"title":"six","status":"todo","progress":0,"progress_mode":"auto","created_at":"2026-10-21T00:00:00Z"},{"id":7,"title":"seven","status":"todo","progress":0,"progress_mode":"auto","created_at":"2026-10-21T00:00:00Z"},{"id":8,"title":"eight","status":"todo","progress":0,"progress_mode":"auto","created_at":"2026-10-21T00:00:00Z"},{"id":9,"title":"child","status":"todo","progress":0,"progress_mode":"auto","created_at":"2026-10-21T00:00:00Z","parent_id":8,"depends_on":[6,7]}]}`

// current returns the legacy tasks encoded as schema 6.
func current(t *testing.T) []byte {
	t.Helper()
	d, err := Decode([]byte(legacyTasks))
	if err != nil {
		t.Fatal(err)
	}
	b, err := encode(d)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestDecodeSchemas(t *testing.T) {
	b := current(t)
	d, err := Decode(b)
	if err != nil || len(d.Tasks) != 4 || *d.Tasks[3].ParentID != 8 || d.Tasks[3].InternalID != "legacy-9" {
		t.Fatal(d, err)
	}
	for v := 3; v <= 5; v++ {
		old := bytes.Replace(b, []byte(`"schema_version": 6`), []byte(fmt.Sprintf(`"schema_version": %d`, v)), 1)
		if _, err := Decode(old); err != nil {
			t.Fatal(v, err)
		}
	}
	for _, v := range []int{1, 7} {
		other := bytes.Replace(b, []byte(`"schema_version": 6`), []byte(fmt.Sprintf(`"schema_version": %d`, v)), 1)
		if _, err := Decode(other); kind(err) != "UnsupportedSchema" {
			t.Fatal(v, err)
		}
	}
}

func TestDecodeRejectsInvalidReferences(t *testing.T) {
	b := current(t)
	for _, corrupt := range [][]byte{
		bytes.Replace(b, []byte(`"internal_id": "legacy-7"`), []byte(`"internal_id": "legacy-6"`), 1),
		bytes.Replace(b, []byte(`"internal_id": "legacy-7"`), []byte(`"internal_id": ""`), 1),
		bytes.Replace(b, []byte(`"parent_internal_id": "legacy-8"`), []byte(`"parent_internal_id": "missing"`), 1),
		bytes.Replace(b, []byte(`"parent_internal_id": "legacy-8"`), []byte(`"parent_id": 8`), 1),
		bytes.Replace(b, []byte(`"title": "six",`), []byte(`"title": "six", "unknown": 1,`), 1),
	} {
		if bytes.Equal(corrupt, b) {
			t.Fatal("fixture text not found")
		}
		if _, err := Decode(corrupt); err == nil {
			t.Fatal("invalid data accepted", string(corrupt))
		}
	}
}

func TestDecodeNotes(t *testing.T) {
	b := current(t)
	withNote := func(v int, note string) []byte {
		out := bytes.Replace(b, []byte(`"schema_version": 6`), []byte(fmt.Sprintf(`"schema_version": %d`, v)), 1)
		out = bytes.Replace(out, []byte(`"title": "six",`), []byte(`"title": "six", "note": `+note+`,`), 1)
		return out
	}
	if d, err := Decode(withNote(4, `"a\nb"`)); err != nil || d.Tasks[0].Note != "a\nb" {
		t.Fatal(d, err)
	}
	for name, data := range map[string][]byte{
		"note in schema 3":    withNote(3, `"a"`),
		"trailing whitespace": withNote(4, `"a\n"`),
		"carriage return":     withNote(4, `"a\r\nb"`),
		"control character":   withNote(4, `"a\u0007b"`),
		"null":                withNote(4, `null`),
	} {
		if _, err := Decode(data); kind(err) != "CorruptData" {
			t.Fatal(name, err)
		}
	}
}

func TestDecodeDatesMustBeAbsolute(t *testing.T) {
	for _, field := range []string{"start_date", "due_date"} {
		for _, date := range []string{"+00000001d", "today", "0000-01-01", "2026-02-30", "2026-1-01"} {
			input := fmt.Sprintf(`{"schema_version":2,"revision":1,"tasks":[{"id":1,"title":"test","status":"todo","progress":0,"progress_mode":"auto","created_at":"2026-10-21T00:00:00Z","%s":"%s"}]}`, field, date)
			if _, err := Decode([]byte(input)); kind(err) != "CorruptData" {
				t.Fatalf("%s=%s: %v", field, date, err)
			}
		}
	}
}
