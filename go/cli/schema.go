package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"gad/schema"
)

// `gad schema <name>` shows the fields of what gad stores and prints: name, type and a one-line
// title, read from the embedded JSON Schemas so it can't drift from what's validated.
// Text goes to stderr like help; --json prints the definition, with
// its field sets merged in, on stdout.

// schemaObject is one object `gad schema` can show: a definition in one of the schema files.
type schemaObject struct {
	name string
	file []byte // schema.PlanV1, schema.CommentV1 or schema.ChangesV1
	def  string // its name under $defs
}

var schemaObjects = []schemaObject{
	{"plan", schema.PlanV1, "plan"},
	{"phase", schema.PlanV1, "storedPhase"},
	{"task", schema.PlanV1, "storedTask"},
	{"note", schema.PlanV1, "storedNote"},
	{"blocker", schema.PlanV1, "storedBlocker"},
	{"link", schema.PlanV1, "storedLink"},
	{"artifact", schema.PlanV1, "storedArtifact"},
	{"comment", schema.CommentV1, "comment"},
	{"change", schema.ChangesV1, "change"},
	{"change_item", schema.ChangesV1, "change_item"},
	{"workspace", schema.WorkspaceV1, "workspace"},
	{"machine", schema.MachineV1, "machine"},
	{"run", schema.RunV1, "run"},
	{"request", schema.RequestV1, "request"},
}

func schemaNames() []string {
	names := make([]string, 0, len(schemaObjects)+1)
	for _, o := range schemaObjects {
		names = append(names, o.name)
	}
	return append(names, "all")
}

// jsonDef is a JSON Schema object, as decoded: {"type": …, "properties": …}.
type jsonDef = map[string]any

// schemaField is one property of a definition, in the order the schema lists it.
type schemaField struct {
	name string
	prop jsonDef
}

// flatDef is a definition with the field set its $ref names merged in, so it stands alone.
type flatDef struct {
	title, description string
	required           []string
	fields             []schemaField
}

// loadDef reads o's definition, merging a "$ref": "#/$defs/<x>Fields" into it (the stored
// definitions add created_at and updated_at to their field set).
func loadDef(o schemaObject) (flatDef, error) {
	var doc struct {
		Defs map[string]json.RawMessage `json:"$defs"`
	}
	if err := json.Unmarshal(o.file, &doc); err != nil {
		return flatDef{}, err
	}
	raw, ok := doc.Defs[o.def]
	if !ok {
		return flatDef{}, fmt.Errorf("schema has no $defs/%s", o.def)
	}
	var out flatDef
	var d struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		Ref         string `json:"$ref"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return flatDef{}, err
	}
	out.title, out.description = d.Title, d.Description
	if d.Ref != "" {
		base, ok := doc.Defs[strings.TrimPrefix(d.Ref, "#/$defs/")]
		if !ok {
			return flatDef{}, fmt.Errorf("$defs/%s: unknown $ref %s", o.def, d.Ref)
		}
		if err := addFields(&out, base); err != nil {
			return flatDef{}, err
		}
	}
	return out, addFields(&out, raw)
}

// addFields appends a definition's required names and its properties, in the file's order.
func addFields(out *flatDef, raw json.RawMessage) error {
	var d struct {
		Required   []string        `json:"required"`
		Properties json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return err
	}
	out.required = append(out.required, d.Required...)
	if len(d.Properties) == 0 {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(string(d.Properties)))
	if _, err := dec.Token(); err != nil { // {
		return err
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return err
		}
		var p jsonDef
		if err := dec.Decode(&p); err != nil {
			return err
		}
		out.fields = append(out.fields, schemaField{fmt.Sprint(key), p})
	}
	return nil
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

// fieldType names a property's type for people: uuid, string, date, timestamp, enum, boolean,
// integer, object, array; "?" when it may be null.
func fieldType(p jsonDef) string {
	base, nullable := "", false
	add := func(t string) {
		if t == "null" {
			nullable = true
		} else if base == "" {
			base = t
		}
	}
	switch {
	case p["$ref"] != nil:
		add(refType(p["$ref"].(string)))
	case p["oneOf"] != nil:
		for _, alt := range asSlice(p["oneOf"]) {
			a, _ := alt.(map[string]any)
			if a["type"] == "null" {
				nullable = true
				continue
			}
			add(fieldType(a))
		}
	case p["enum"] != nil:
		add("enum")
		for _, v := range asSlice(p["enum"]) {
			if v == nil {
				nullable = true
			}
		}
	default:
		switch t := p["type"].(type) {
		case string:
			add(t)
		case []any:
			for _, x := range t {
				add(fmt.Sprint(x))
			}
		}
		if base == "string" {
			switch p["format"] {
			case "date":
				base = "date"
			case "date-time":
				base = "timestamp"
			}
		}
	}
	base = strings.TrimSuffix(base, "?")
	if base == "" {
		base = "any"
	}
	if nullable {
		return base + "?"
	}
	return base
}

// inlineRefs returns v with each {"$ref": ".../$defs/<name>"} to a shared definition replaced by
// that definition's keywords; v's own keywords (title, description) win.
func inlineRefs(v any, shared map[string]jsonDef) any {
	switch t := v.(type) {
	case map[string]any:
		out := map[string]any{}
		if ref, ok := t["$ref"].(string); ok {
			if def, ok := shared[ref[strings.LastIndex(ref, "/")+1:]]; ok {
				for k, x := range def {
					out[k] = x
				}
			}
		}
		for k, x := range t {
			if k == "$ref" && out["type"] != nil {
				continue
			}
			out[k] = inlineRefs(x, shared)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = inlineRefs(x, shared)
		}
		return out
	}
	return v
}

// sharedDefs reads the uuidv7 and timestamp definitions every schema refers to.
func sharedDefs() (map[string]jsonDef, error) {
	var doc struct {
		Defs map[string]jsonDef `json:"$defs"`
	}
	if err := json.Unmarshal(schema.PlanV1, &doc); err != nil {
		return nil, err
	}
	return map[string]jsonDef{"uuidv7": doc.Defs["uuidv7"], "timestamp": doc.Defs["timestamp"]}, nil
}

func refType(ref string) string {
	switch {
	case strings.HasSuffix(ref, "/uuidv7"):
		return "uuid"
	case strings.HasSuffix(ref, "/timestamp"):
		return "timestamp"
	}
	return ref[strings.LastIndex(ref, "/")+1:]
}

// enumValues lists an enum's values, a|b|c, leaving out null (the type's "?" says it).
func enumValues(p jsonDef) string {
	var vals []string
	for _, v := range asSlice(p["enum"]) {
		if v != nil {
			vals = append(vals, fmt.Sprint(v))
		}
	}
	return strings.Join(vals, "|")
}

// schemaText is the table for one object: a heading, then field, type and title per row. An
// enum's values follow its title, or go on the next line when the row would pass 100 columns.
func schemaText(name string, d flatDef) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s\n", name, d.title)
	nameW, typeW := len("field"), len("type")
	for _, f := range d.fields {
		nameW = max(nameW, len(f.name))
		typeW = max(typeW, len(fieldType(f.prop)))
	}
	indent := 2 + nameW + 2 + typeW + 2
	for _, f := range d.fields {
		title, _ := f.prop["title"].(string)
		row := fmt.Sprintf("  %-*s  %-*s  %s", nameW, f.name, typeW, fieldType(f.prop), title)
		if vals := enumValues(f.prop); vals != "" {
			if len([]rune(row))+len(vals)+3 <= 100 {
				row += " (" + vals + ")"
			} else {
				row += wrapValues(vals, indent)
			}
		}
		b.WriteString(strings.TrimRight(row, " ") + "\n")
	}
	return b.String()
}

// wrapValues puts an enum's values on their own lines at indent, breaking after a "|" so no line
// passes 100 columns.
func wrapValues(vals string, indent int) string {
	var b strings.Builder
	line := strings.Repeat(" ", indent) + "("
	for i, v := range strings.Split(vals, "|") {
		piece := v
		if i > 0 {
			piece = "|" + v
		}
		if len(line)+len(piece)+1 > 100 {
			b.WriteString("\n" + line)
			line = strings.Repeat(" ", indent+1)
			piece = strings.TrimPrefix(piece, "|")
			line += "|" + piece
			continue
		}
		line += piece
	}
	b.WriteString("\n" + line + ")")
	return b.String()
}

// schemaJSON is the definition as a standalone JSON Schema object: its references to the
// shared uuidv7 and timestamp definitions are written out in place.
func schemaJSON(d flatDef, shared map[string]jsonDef) map[string]any {
	props := map[string]any{}
	for _, f := range d.fields {
		props[f.name] = inlineRefs(f.prop, shared)
	}
	out := map[string]any{"title": d.title, "type": "object", "properties": props}
	if d.description != "" {
		out["description"] = d.description
	}
	if len(d.required) > 0 {
		out["required"] = d.required
	}
	return out
}

// runSchema is `gad schema [<name>|all] [--json]`.
func runSchema(env Env, args []string) int {
	env.cmd = "schema"
	if wantsHelp(args) {
		text, _ := helpText(nounHelpPath("schema"))
		return printHelp(env, text, ExitOK)
	}
	fs := newFlagSet(env, "gad schema")
	asJSON := fs.Bool("json", false, "print the definition as JSON Schema on stdout")
	pos, code, done := parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) == 0 {
		text, _ := helpText(nounHelpPath("schema"))
		return printHelp(env, text, ExitOK)
	}
	if len(pos) > 1 {
		return usageError(env, "schema: want one name (%s)", strings.Join(schemaNames(), ", "))
	}
	var objs []schemaObject
	for _, o := range schemaObjects {
		if pos[0] == o.name || pos[0] == "all" {
			objs = append(objs, o)
		}
	}
	if len(objs) == 0 {
		return usageError(env, "schema: unknown name %q (want %s)", pos[0], strings.Join(schemaNames(), ", "))
	}
	shared, err := sharedDefs()
	if err != nil {
		return fail(env, "schema: %v", err)
	}
	var text strings.Builder
	all := map[string]any{}
	for i, o := range objs {
		d, err := loadDef(o)
		if err != nil {
			return fail(env, "schema %s: %v", o.name, err)
		}
		if i > 0 {
			text.WriteString("\n")
		}
		text.WriteString(schemaText(o.name, d))
		all[o.name] = schemaJSON(d, shared)
	}
	if !*asJSON {
		return printHelp(env, text.String(), ExitOK)
	}
	var out any = all
	if len(objs) == 1 {
		out = all[objs[0].name]
	}
	enc := json.NewEncoder(env.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(out); err != nil {
		return fail(env, "schema: %v", err)
	}
	return ExitOK
}
