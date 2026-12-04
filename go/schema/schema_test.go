package schema

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

func compile(t *testing.T) *jsonschema.Schema {
	t.Helper()
	s, err := Compile("plan.v1.json")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func load(t *testing.T, path string) any {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() //nolint:errcheck // test cleanup after reads
	v, err := jsonschema.UnmarshalJSON(f)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestValidFixtures(t *testing.T) {
	s := compile(t)
	files, _ := filepath.Glob("../testdata/plans/*.json")
	if len(files) == 0 {
		t.Fatal("no fixtures in testdata/plans")
	}
	for _, f := range files {
		if err := s.Validate(load(t, f)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}

func TestInvalidFixtures(t *testing.T) {
	s := compile(t)
	for _, name := range []string{
		"bad-status", "unknown-field", "uuidv4", "old-field-name", "missing-plan-id", "nested",
		"blocker-bad-kind", "link-unknown-field",
	} {
		if err := s.Validate(load(t, "../testdata/invalid/"+name+".json")); err == nil {
			t.Errorf("%s: want a validation error, got none", name)
		}
	}
}

func TestSchemaIsJSON(t *testing.T) {
	if !json.Valid(PlanV1) || !json.Valid(PlansV1) || !json.Valid(TaskV1) || !json.Valid(TasksV1) ||
		!json.Valid(TasksCreateV1) || !json.Valid(TasksUpdateV1) || !json.Valid(TasksDeleteV1) {
		t.Fatal("a schema is not valid JSON")
	}
}

func TestPlansList(t *testing.T) {
	s, err := Compile("plans.v1.json")
	if err != nil {
		t.Fatal(err)
	}
	const extra = `, "repo": "github.com/acme/shop", "branch": null, "worktree": "~/code/shop", "updated_at": "2026-12-02T08:00:00.123456Z", "stale": false, "open_blockers": 0, "counts": {"todo": 1,
		"in_progress": 0, "completed": 1, "skipped": 0, "paused": 0, "blocked": 0, "total": 2, "done": 1}`
	ok := `{"plans": [{"id": "00000000-0000-7000-8000-000000000001",
		"slug": "a", "title": "A", "objective": null, "created_at": "2026-11-01"` + extra + `}]}`
	bad := map[string]string{
		"no read-only fields": `{"plans": [{"id": "00000000-0000-7000-8000-000000000001",
			"slug": "a", "title": "A", "objective": null, "created_at": "2026-11-01"}]}`,
		"unknown count": `{"plans": [{"id": "00000000-0000-7000-8000-000000000001",
			"slug": "a", "title": "A", "objective": null, "created_at": null` +
			strings.Replace(extra, `"done": 1}`, `"done": 1, "later": 0}`, 1) + `}]}`,
		"plan with phases": `{"plans": [{"id": "00000000-0000-7000-8000-000000000001",
			"slug": "a", "title": "A", "objective": null, "created_at": null, "phases": []` + extra + `}]}`,
		"no plans": `{}`,
		"bad id":   `{"plans": [{"id": "x", "slug": "a", "title": "A", "objective": null, "created_at": null}]}`,
	}
	check := func(doc string) error {
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(doc))
		if err != nil {
			t.Fatal(err)
		}
		return s.Validate(v)
	}
	if err := check(ok); err != nil {
		t.Errorf("valid list rejected: %v", err)
	}
	for name, doc := range bad {
		if check(doc) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestTaskSchemas(t *testing.T) {
	const fields = `{"id": "00000000-0000-7000-8000-000000000003", "plan_id": "00000000-0000-7000-8000-000000000001",
		"phase_id": "00000000-0000-7000-8000-000000000002", "slug": "1.1", "title": "T", "status": "todo",
		"priority": "high", "comments": null`
	const stamps = `, "created_at": "2026-11-28T12:00:00.123456Z", "updated_at": "2026-11-28T12:00:00Z"}`
	const task = fields + stamps
	for _, tc := range []struct {
		schema, doc string
		ok          bool
	}{
		{"task.v1.json", `{"task": ` + task + `}`, true},
		{"task.v1.json", `{}`, false},
		{"task.v1.json", `{"task": {"id": "x"}}`, false},
		{"tasks.v1.json", `{"tasks": [` + task + `]}`, true},
		{"tasks.v1.json", `{"tasks": []}`, true},
		{"tasks.v1.json", `{"tasks": [` + task + `], "plan": {}}`, false},
		// Stored tasks carry both timestamps; plan documents' tasks carry none.
		{"task.v1.json", `{"task": ` + fields + `}}`, false},
		{"task.v1.json", `{"task": ` + fields + `, "updated_at": "2026-11-28T12:00:00Z"}}`, false},
		{"task.v1.json", `{"task": ` + fields + `, "created_at": "2026-11-28", "updated_at": "2026-11-28T12:00:00Z"}}`, false},
		{"tasks.v1.json", `{"tasks": [` + fields + stamps[:len(stamps)-1] + `, "extra": 1}]}`, false},
		{"plan.v1.json", `{"plan": {"id": "00000000-0000-7000-8000-000000000001", "slug": "a", "title": "A",
			"objective": null, "created_at": null}, "phases": [{"id": "00000000-0000-7000-8000-000000000002",
			"plan_id": "00000000-0000-7000-8000-000000000001", "slug": "1", "title": "P"}], "tasks": [` + task + `]}`, false},
		{"plan.v1.json", `{"plan": {"id": "00000000-0000-7000-8000-000000000001", "slug": "a", "title": "A",
			"objective": null, "created_at": null}, "phases": [{"id": "00000000-0000-7000-8000-000000000002",
			"plan_id": "00000000-0000-7000-8000-000000000001", "slug": "1", "title": "P"}], "tasks": [` + fields + `}]}`, true},
		// Task Breakdown fields: optional, string or null, never empty.
		{"task.v1.json", `{"task": ` + fields + `, "design": "D", "relevant_files": null, "verification": "V"` + stamps + `}`, true},
		{"task.v1.json", `{"task": ` + fields + `, "verification": ""` + stamps + `}`, false},
		{"task.v1.json", `{"task": ` + fields + `, "verification": 1` + stamps + `}`, false},
		{"plan.v1.json", `{"plan": {"id": "00000000-0000-7000-8000-000000000001", "slug": "a", "title": "A",
			"objective": null, "created_at": null}, "phases": [{"id": "00000000-0000-7000-8000-000000000002",
			"plan_id": "00000000-0000-7000-8000-000000000001", "slug": "1", "title": "P"}], "tasks": [` + fields + `, "unknowns": "None."}]}`, true},
		{"tasks-update.v1.json", `{"tasks": [{"id": "00000000-0000-7000-8000-000000000003", "design": null, "verification": "V"}]}`, true},
		{"tasks-create.v1.json", `{"tasks": [{"phase_id": "00000000-0000-7000-8000-000000000002", "title": "T", "design": ""}]}`, false},
	} {
		s, err := Compile(tc.schema)
		if err != nil {
			t.Fatal(err)
		}
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(tc.doc))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Validate(v); (err == nil) != tc.ok {
			t.Errorf("%s %s: valid %v, want %v (%v)", tc.schema, tc.doc, err == nil, tc.ok, err)
		}
	}
}

func TestBulkInputSchemas(t *testing.T) {
	const (
		id    = `"00000000-0000-7000-8000-000000000003"`
		plan  = `"00000000-0000-7000-8000-000000000001"`
		phase = `"00000000-0000-7000-8000-000000000002"`
		ts    = `"2026-11-28T12:00:00.123456Z"`
	)
	// A task as `tasks list` prints it, with the timestamps Task 3.7 adds.
	stored := `{"id": ` + id + `, "plan_id": ` + plan + `, "phase_id": ` + phase + `, "slug": "1.1", "title": "T",
		"status": "todo", "priority": "high", "comments": null, "created_at": ` + ts + `, "updated_at": ` + ts + `}`
	wrap := func(items ...string) string {
		return `{"tasks": [` + strings.Join(items, ", ") + `]}`
	}
	for _, tc := range []struct {
		schema, name, doc string
		ok                bool
	}{
		{"tasks-create.v1.json", "minimal", wrap(`{"phase_id": ` + phase + `, "title": "New"}`), true},
		{"tasks-create.v1.json", "every field", wrap(`{"id": ` + id + `, "plan_id": ` + plan + `, "phase_id": ` + phase + `,
			"slug": "1.1B", "title": "New", "status": "blocked", "priority": "low", "comments": "c"}`), true},
		{"tasks-create.v1.json", "delete output restores", wrap(stored), true},
		{"tasks-create.v1.json", "empty list", wrap(), true},
		{"tasks-create.v1.json", "no title", wrap(`{"phase_id": ` + phase + `}`), false},
		{"tasks-create.v1.json", "no phase", wrap(`{"title": "New"}`), false},
		{"tasks-create.v1.json", "unknown field", wrap(`{"phase_id": ` + phase + `, "title": "New", "where": "1=1"}`), false},
		{"tasks-create.v1.json", "bad status", wrap(`{"phase_id": ` + phase + `, "title": "New", "status": "done"}`), false},
		{"tasks-create.v1.json", "bare array", `[{"phase_id": ` + phase + `, "title": "New"}]`, false},
		{"tasks-create.v1.json", "schema_version, now dropped", `{"schema_version": 1, "tasks": []}`, false},
		{"tasks-update.v1.json", "one field", wrap(`{"id": ` + id + `, "status": "completed"}`), true},
		{"tasks-update.v1.json", "get output", wrap(stored), true},
		{"tasks-update.v1.json", "no id", wrap(`{"status": "completed"}`), false},
		{"tasks-update.v1.json", "bad id", wrap(`{"id": "x", "status": "completed"}`), false},
		{"tasks-update.v1.json", "comments wrong type", wrap(`{"id": ` + id + `, "comments": 3}`), false},
		{"tasks-update.v1.json", "bad updated_at", wrap(`{"id": ` + id + `, "updated_at": "yesterday"}`), false},
		{"tasks-update.v1.json", "unknown field", wrap(`{"id": ` + id + `, "sql": "DROP TABLE tasks"}`), false},
		{"tasks-delete.v1.json", "ids only", wrap(`{"id": `+id+`}`, `{"id": "00000000-0000-7000-8000-000000000004"}`), true},
		{"tasks-delete.v1.json", "list output", wrap(stored), true},
		{"tasks-delete.v1.json", "no id", wrap(`{"plan_id": ` + plan + `}`), false},
		{"tasks-delete.v1.json", "unknown field", wrap(`{"id": ` + id + `, "force": true}`), false},
		{"tasks-delete.v1.json", "extra top-level key", `{"tasks": [], "where": "x"}`, false},
		{"tasks-move.v1.json", "minimal", wrap(`{"id": ` + id + `, "phase_id": ` + phase + `}`), true},
		{"tasks-move.v1.json", "with slug", wrap(`{"id": ` + id + `, "phase_id": ` + phase + `, "slug": "2B.3"}`), true},
		{"tasks-move.v1.json", "no phase", wrap(`{"id": ` + id + `}`), false},
		{"tasks-move.v1.json", "no id", wrap(`{"phase_id": ` + phase + `}`), false},
		{"tasks-move.v1.json", "a task field", wrap(`{"id": ` + id + `, "phase_id": ` + phase + `, "title": "T"}`), false},
	} {
		s, err := Compile(tc.schema)
		if err != nil {
			t.Fatal(err)
		}
		v, err := jsonschema.UnmarshalJSON(strings.NewReader(tc.doc))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Validate(v); (err == nil) != tc.ok {
			t.Errorf("%s %s: valid %v, want %v (%v)", tc.schema, tc.name, err == nil, tc.ok, err)
		}
	}
	// The item definitions compile on their own, for single-object input.
	for _, name := range []string{"tasks-create.v1.json", "tasks-update.v1.json", "tasks-delete.v1.json", "tasks-move.v1.json"} {
		if _, err := Compile(name + "#/$defs/item"); err != nil {
			t.Errorf("%s#/$defs/item: %v", name, err)
		}
	}
}

// TestFieldTitles: every property of a definition has a one-line title, which `gad schema` prints
// beside the field. description stays the long form.
func TestFieldTitles(t *testing.T) {
	for name, raw := range map[string][]byte{"plan.v1.json": PlanV1, "changes.v1.json": ChangesV1} {
		var doc struct {
			Defs map[string]struct {
				Properties map[string]struct {
					Title string `json:"title"`
				} `json:"properties"`
			} `json:"$defs"`
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		for def, d := range doc.Defs {
			for field, p := range d.Properties {
				if p.Title == "" {
					t.Errorf("%s: $defs/%s/properties/%s has no title", name, def, field)
				}
				if len(p.Title) > 70 {
					t.Errorf("%s: $defs/%s/properties/%s: title is %d bytes, want a short line", name, def, field, len(p.Title))
				}
			}
		}
	}
}
