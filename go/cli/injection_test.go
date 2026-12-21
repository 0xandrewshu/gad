package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// Every value is a bound parameter, and every JSON input is decoded into Go
// types and written field by field. Hostile strings are stored and read back literally.

var hostile = []string{
	`'; DROP TABLE tasks; --`,
	`1) OR 1=1`,
	`" OR ""="`,
	`{"tasks": []}`,
	`%s %d %v`,
	`\x00 NUL and   line separator`,
	`Robert'); DELETE FROM plans WHERE ('1'='1`,
}

func TestHostileValuesStoredLiterally(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	for _, v := range hostile {
		js, _ := json.Marshal(v)
		in := body(`{"phase_id": "`+phase1ID+`", "title": `+string(js)+`, "comments": `+string(js)+`}`,
			`{"phase_id": "`+phase2BID+`", "title": `+string(js)+`}`)
		created := decodeTasks(t, mustRunIn(t, in, "tasks", "create", "--db", db))
		upd := body(`{"id": "` + created[1].ID + `", "comments": ` + string(js) + `}`)
		mustRunIn(t, upd, "tasks", "update", "--db", db)
		got := decodeTasks(t, mustRun(t, "tasks", "get", "--db", db, created[0].ID, created[1].ID))
		for i, task := range got {
			if task.Title != v || task.Comments == nil || *task.Comments != v {
				t.Errorf("%q: task %d read back as title %q, comments %v", v, i, task.Title, task.Comments)
			}
		}
	}
	// Every table is still there, with the rows it should have.
	if n := len(strings.Fields(taskSlugs(t, mustRun(t, "tasks", "list", basicID, "--db", db)))); n != 4+2*len(hostile) {
		t.Errorf("tasks: got %d, want %d", n, 4+2*len(hostile))
	}
	if !strings.Contains(mustRun(t, "plans", "list", "--db", db), basicID) {
		t.Error("plan missing after hostile writes")
	}
}

func TestHostileKeysRejected(t *testing.T) {
	t.Parallel()
	db := basicDB(t)
	before := mustRun(t, "plans", "get", "--json", basicID, "--db", db)
	for _, tc := range []struct {
		name  string
		stdin string
		args  []string
		want  string
	}{
		{
			"slug", body(`{"phase_id": "` + phase1ID + `", "title": "x", "slug": "1.1'; DROP TABLE tasks; --"}`),
			[]string{"tasks", "create"},
			`tasks[0] (null): slug "1.1'; DROP TABLE tasks; --" doesn't look like 1.1`,
		},
		{
			"single slug", `{"phase_id": "` + phase1ID + `", "title": "x", "slug": "1) OR 1=1"}`,
			[]string{"tasks", "create"},
			"doesn't look like 1.1",
		},
		{
			"non-UUID id on create", body(`{"id": "1 OR 1=1", "phase_id": "` + phase1ID + `", "title": "x"}`),
			[]string{"tasks", "create"},
			`tasks[0] (1 OR 1=1): id "1 OR 1=1" isn't a lowercase UUIDv7`,
		},
		{
			"non-UUID id on update", body(`{"id": "' OR '1'='1", "title": "x"}`),
			[]string{"tasks", "update"},
			"isn't a lowercase UUIDv7",
		},
		{"non-UUID id on delete", body(`{"id": "*"}`), []string{"tasks", "delete"}, "isn't a lowercase UUIDv7"},
		{"id as argument", "", []string{"tasks", "delete", "' OR 1=1 --"}, "task not found: ' OR 1=1 --"},
		{"id as argument to get", "", []string{"tasks", "get", "%"}, "task not found: %"},
		{"plan id as argument", "", []string{"plans", "delete", "' OR 1=1 --"}, "plan not found: ' OR 1=1 --"},
		{"SQL-looking key", body(`{"id": "` + task12ID + `", "where": "1=1"}`), []string{"tasks", "update"}, `unknown field "where"`},
		{"status", body(`{"id": "` + task12ID + `", "status": "todo' OR '1'='1"}`), []string{"tasks", "update"}, "unknown status"},
	} {
		code, out, stderr := runWith(tc.stdin, append(tc.args, "--db", db)...)
		if code != ExitError || out != "" || !strings.Contains(stderr, tc.want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q, want %q", tc.name, code, out, stderr, tc.want)
		}
	}
	if got := mustRun(t, "plans", "get", "--json", basicID, "--db", db); got != before {
		t.Error("a rejected input changed the plan")
	}
}
