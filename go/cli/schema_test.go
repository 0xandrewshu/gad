package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestSchemaText: every object prints a row for each of its fields, with a type and a title.
func TestSchemaText(t *testing.T) {
	t.Parallel()
	for _, o := range schemaObjects {
		d, err := loadDef(o)
		if err != nil {
			t.Fatalf("%s: %v", o.name, err)
		}
		if d.title == "" || len(d.fields) == 0 {
			t.Errorf("%s: title %q, %d fields; want both", o.name, d.title, len(d.fields))
		}
		code, stdout, stderr := run(t, nil, "schema", o.name)
		if code != ExitOK || stdout != "" || !strings.HasPrefix(stderr, o.name+": "+d.title+"\n") {
			t.Fatalf("gad schema %s: exit %d, stdout %q, stderr %q", o.name, code, stdout, stderr)
		}
		for _, f := range d.fields {
			if !strings.Contains(stderr, "\n  "+f.name+" ") {
				t.Errorf("gad schema %s: no row for %s:\n%s", o.name, f.name, stderr)
			}
			if typ := fieldType(f.prop); typ == "any" || typ == "" {
				t.Errorf("%s.%s: type %q, want a named type", o.name, f.name, typ)
			}
		}
		for i, line := range strings.Split(stderr, "\n") {
			if n := len([]rune(line)); n > 100 {
				t.Errorf("gad schema %s: line %d is %d characters, want at most 100", o.name, i+1, n)
			}
		}
	}
}

// TestSchemaTypes pins the type names agents read.
func TestSchemaTypes(t *testing.T) {
	t.Parallel()
	want := map[string]map[string]string{
		"plan":    {"id": "uuid", "slug": "string", "objective": "string?", "created_at": "date?", "status": "enum"},
		"task":    {"phase_id": "uuid?", "status": "enum", "created_at": "timestamp", "design": "string?"},
		"blocker": {"resolved_at": "timestamp?", "not_before": "date?", "open": "boolean", "blocking_task_status": "enum?"},
		"change":  {"created_at": "timestamp"},
	}
	for _, o := range schemaObjects {
		d, err := loadDef(o)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range d.fields {
			if w, ok := want[o.name][f.name]; ok && fieldType(f.prop) != w {
				t.Errorf("%s.%s: type %q, want %q", o.name, f.name, fieldType(f.prop), w)
			}
		}
	}
}

// TestSchemaJSON: --json prints standalone JSON Schema on stdout, with the same fields as the text.
func TestSchemaJSON(t *testing.T) {
	t.Parallel()
	code, stdout, _ := run(t, nil, "schema", "task", "--json")
	if code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	var got struct {
		Title      string                    `json:"title"`
		Required   []string                  `json:"required"`
		Properties map[string]map[string]any `json:"properties"`
	}
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, stdout)
	}
	d, _ := loadDef(schemaObjects[2])
	if len(got.Properties) != len(d.fields) || got.Title != d.title {
		t.Errorf("--json: %d properties, title %q; want %d, %q", len(got.Properties), got.Title, len(d.fields), d.title)
	}
	if !strings.Contains(strings.Join(got.Required, " "), "updated_at") {
		t.Errorf("--json: required %v lacks the stored fields", got.Required)
	}
	if strings.Contains(stdout, "$ref") {
		t.Errorf("--json output still has a $ref, so it isn't standalone:\n%s", stdout)
	}
	code, _, _ = run(t, nil, "--json", "schema", "all")
	if code == ExitOK {
		t.Errorf("gad --json schema all: exit 0, want a usage error (flags come after the noun)")
	}
	code, stdout, _ = run(t, nil, "schema", "--json", "all")
	var all map[string]any
	if code != ExitOK || json.Unmarshal([]byte(stdout), &all) != nil || len(all) != len(schemaObjects) {
		t.Errorf("gad schema --json all: exit %d, %d objects; want %d", code, len(all), len(schemaObjects))
	}
}

func TestSchemaUsage(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"schema"}, ExitOK, "gad schema <name> [--json]"},
		{[]string{"schema", "--help"}, ExitOK, "gad schema <name> [--json]"},
		{[]string{"help", "schema"}, ExitOK, "gad schema <name> [--json]"},
		{[]string{"schema", "nope"}, ExitUsage, "unknown name \"nope\""},
		{[]string{"schema", "task", "plan"}, ExitUsage, "want one name"},
		{[]string{"schema", "task", "--bogus"}, ExitUsage, "see: gad schema --help"},
	} {
		code, _, stderr := run(t, nil, tc.args...)
		if code != tc.code || !strings.Contains(stderr, tc.want) {
			t.Errorf("gad %v: exit %d, stderr %q; want exit %d and %q", tc.args, code, stderr, tc.code, tc.want)
		}
	}
}
