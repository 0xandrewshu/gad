// Package cache reconciles a plan's working cache (plans/<slug>.gad.json, which an agent edits)
// with the plan as stored, using the base copy (plans/<slug>.gad.base.json) written when the
// cache was last pulled or applied. It's a three-way merge per item and per field, as git does
// per line:
//
//	agent changed it? | SQLite changed it since? | result
//	no                | no                       | nothing to do
//	yes               | no                       | the agent's value
//	no                | yes                      | SQLite's value
//	yes               | yes, to the same value   | that value
//	yes               | yes, to different values | a conflict
//
// An item the base has but the cache leaves out is refused: to delete, the agent marks the item
// "deleted": true. An item without an id (or with an id nothing has) is new. The package is pure:
// it reads no files and no database.
package cache

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gad/internal/plan"
)

// entity describes one list of a plan document.
type entity struct {
	list     string   // the document key: phases, tasks, notes, blockers, links, artifacts
	fields   []string // the fields an edit may change, merged one by one
	fixed    []string // fields set once: kept from the stored row
	readOnly []string // fields gad writes on pull and ignores on apply
}

var (
	planFields = []string{"slug", "title", "objective", "created_at", "status", "tags", "priority"}
	entities   = []entity{
		{list: "phases", fields: []string{"slug", "title"}},
		{list: "tasks", fields: []string{
			"phase_id", "slug", "title", "kind", "status", "priority", "comments",
			"design", "relevant_files", "unknowns", "verification",
		}},
		{list: "notes", fields: []string{"task_id", "title", "kind", "body"}, fixed: []string{"slug"}},
		{
			list: "blockers", fields: []string{"task_id", "blocking_task_id", "title", "kind", "body", "relevant_files", "outcome", "resolved_at", "priority"},
			fixed: []string{"slug"}, readOnly: []string{"blocking_task_ref", "blocking_task_status"},
		},
		{
			list: "waits", fields: []string{"task_id", "blocker_id", "blocking_task_id", "blocking_blocker_id"},
			readOnly: []string{"blocking_ref", "blocking_open"},
		},
		{
			list: "links", fields: []string{"from_task_id", "to_plan_id", "to_task_id", "title", "kind", "orphan", "to_ref"},
			fixed: []string{"slug"},
		},
		{list: "artifacts", fields: []string{"slug", "title", "target", "task_ids"}, fixed: []string{"kind"}},
	}
)

// listNames is every list of a plan document, in document order.
var listNames = []string{"phases", "tasks", "notes", "blockers", "waits", "links", "artifacts"}

// item is one object of a list, as raw JSON fields.
type item map[string]json.RawMessage

func (it item) id() string {
	var s string
	if raw, ok := it["id"]; ok {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}

func (it item) deleted() bool {
	raw, ok := it["deleted"]
	return ok && bytes.Equal(bytes.TrimSpace(raw), []byte("true"))
}

// same reports whether two raw JSON values are equal, ignoring formatting.
func same(a, b json.RawMessage) bool {
	// A field left out is null: the plan document leaves out an empty Task Breakdown field.
	if a == nil {
		a = json.RawMessage("null")
	}
	if b == nil {
		b = json.RawMessage("null")
	}
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return bytes.Equal(a, b)
	}
	cx, _ := json.Marshal(x)
	cy, _ := json.Marshal(y)
	return bytes.Equal(cx, cy)
}

// doc is a plan document as raw items.
type doc struct {
	Plan  item
	Lists map[string][]item
}

func decodeDoc(data []byte, allowDeleted bool) (doc, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(plan.RenameOldFields(data), &top); err != nil {
		return doc{}, fmt.Errorf("not a JSON object: %w", err)
	}
	d := doc{Lists: map[string][]item{}}
	for k, raw := range top {
		switch k {
		case "plan":
			if err := json.Unmarshal(raw, &d.Plan); err != nil || d.Plan == nil {
				return doc{}, errors.New("plan: want an object")
			}
		case "phases", "tasks", "notes", "blockers", "waits", "links", "artifacts":
			var l []item
			if err := json.Unmarshal(raw, &l); err != nil {
				return doc{}, fmt.Errorf("%s: want an array of objects", k)
			}
			for i, it := range l {
				if it == nil {
					return doc{}, fmt.Errorf("%s[%d]: want an object", k, i)
				}
				if _, ok := it["deleted"]; ok && !allowDeleted {
					return doc{}, fmt.Errorf("%s[%d]: unknown field \"deleted\"", k, i)
				}
			}
			d.Lists[k] = l
		default:
			return doc{}, fmt.Errorf("unknown field %q (want plan, phases, tasks, notes, blockers, waits, links, artifacts)", k)
		}
	}
	if d.Plan == nil {
		return doc{}, errors.New("plan is required")
	}
	return d, nil
}

func encodeDoc(d plan.Document) doc {
	var buf bytes.Buffer
	_ = plan.Encode(&buf, d) // a failed encode fails decodeDoc below
	out, err := decodeDoc(buf.Bytes(), false)
	if err != nil {
		panic(err) // Encode always writes a valid document
	}
	return out
}

// Conflict is a field both the agent and SQLite changed, to different values, or an item one
// side deleted while the other changed it.
type Conflict struct {
	Where  string          // tasks[3] (<id>)
	List   string          // "plan", or the list: phases, tasks, notes, blockers, links, artifacts
	ID     string          // the item's ID; "" for the plan
	Field  string          // "" for a whole-item conflict
	Yours  json.RawMessage // the cache's value
	Stored json.RawMessage // SQLite's value
	Note   string          // for a whole-item conflict, what happened on each side and what each --resolve does
}

// conflictAt fills a conflict's List and ID from its Where, "plan" or "tasks[3] (<id>)".
func conflictAt(c Conflict) Conflict {
	c.List = c.Where
	if i := strings.IndexByte(c.Where, '['); i > 0 {
		c.List = c.Where[:i]
		if j := strings.LastIndex(c.Where, " ("); j > 0 {
			c.ID = strings.TrimSuffix(c.Where[j+2:], ")")
		}
	}
	return c
}

func (c Conflict) String() string {
	if c.Field == "" {
		return fmt.Sprintf("%s: %s", c.Where, c.Note)
	}
	return fmt.Sprintf("%s: %s differs: yours %s, stored %s", c.Where, c.Field, oneLine(c.Yours), oneLine(c.Stored))
}

func oneLine(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	b, _ := json.Marshal(v)
	s := string(b)
	if len(s) > 120 {
		s = s[:117] + "..."
	}
	return s
}

// Result is what Merge worked out.
type Result struct {
	// Doc is the merged plan, ready to save: decoded and validated. Unset when there are
	// conflicts and no Resolve side to settle them.
	Doc plan.Document
	// Conflicts lists every conflict. Without a Resolve side, nothing should be saved; with one,
	// Doc has each settled that way.
	Conflicts []Conflict
}

// Resolve is the side that settles every conflict of a merge:
// none (conflicts stop the merge), the file's values, or SQLite's.
type Resolve string

const (
	ResolveNone Resolve = ""
	ResolveFile Resolve = "file"
	ResolveDB   Resolve = "db"
)

// Options changes how Merge reads its inputs.
type Options struct {
	// Resolve settles every conflict one way; ResolveNone reports them and merges nothing.
	Resolve Resolve
	// NoBase says base isn't the plan as last pushed or pulled: the file has no base (a second
	// checkout), and base is the stored plan as its file would read, to compare with. Then
	// every difference is a conflict, since gad can't tell whose edit it is. A stored row the
	// cache leaves out (marked deleted) is a conflict too, and so is a cache row with an ID
	// SQLite doesn't have, unless Fresh has the ID: a row the file added, with no ID comment.
	NoBase bool
	// Fresh holds the IDs parsing made for rows with no ID comment.
	Fresh map[string]bool
}

// ProblemError lists problems with the cache that stop the merge outright: missing items, bad
// fields, IDs that don't belong.
type ProblemError struct{ Problems []string }

func (e *ProblemError) Error() string { return strings.Join(e.Problems, "\n  ") }

// Merge reconciles cache (the agent's draft) with stored (the plan as SQLite has it now), using
// base (the plan as it was when the cache was written). base and stored are nil when the plan
// isn't stored yet: then every item in the cache is new. newID makes IDs for new items.
func Merge(cache []byte, base, stored *plan.Document, newID plan.IDGen) (Result, error) {
	return MergeWith(cache, base, stored, newID, Options{})
}

// MergeWith is Merge with options: a side to settle conflicts, or no common base.
func MergeWith(cache []byte, base, stored *plan.Document, newID plan.IDGen, opts Options) (Result, error) {
	c, err := decodeDoc(cache, true)
	if err != nil {
		return Result{}, &ProblemError{[]string{err.Error()}}
	}
	var b, s doc
	if base != nil {
		b, s = encodeDoc(*base), encodeDoc(*stored)
	} else {
		b = doc{Plan: item{}, Lists: map[string][]item{}}
		s = b
	}
	m := &merger{newID: newID, resolve: opts.Resolve, noBase: opts.NoBase, fresh: opts.Fresh}

	planID := c.Plan.id()
	switch {
	case base != nil && planID != base.Plan.ID:
		m.problem("plan: id %s is not the plan this cache was pulled for (%s)", show(planID), base.Plan.ID)
	case base == nil && planID == "":
		planID = newID()
	case base == nil && !plan.ValidID(planID):
		m.problem("plan: id %q isn't a lowercase UUIDv7", planID)
	}
	m.planID = planID
	m.checkKeys("plan", c.Plan, append([]string{"id", "review"}, planFields...)) // review is read-only: never merged
	mergedPlan := m.mergeFields("plan", c.Plan, b.Plan, s.Plan, planFields, base != nil)
	mergedPlan["id"] = jsonString(planID)
	for _, f := range []string{"objective", "created_at"} {
		if _, ok := mergedPlan[f]; !ok {
			mergedPlan[f] = json.RawMessage("null")
		}
	}
	if base != nil && !same(mergedPlan["created_at"], s.Plan["created_at"]) {
		m.problem("plan: created_at can't be updated (stored %s, got %s)", oneLine(s.Plan["created_at"]), oneLine(mergedPlan["created_at"]))
	}

	out := map[string][]item{}
	for _, e := range entities {
		out[e.list] = m.mergeList(e, c.Lists[e.list], b.Lists[e.list], s.Lists[e.list])
	}
	if len(m.problems) > 0 {
		return Result{}, &ProblemError{m.problems}
	}
	m.resolveRefs(out)
	m.checkNumbers(out, s)
	if len(m.problems) > 0 {
		return Result{}, &ProblemError{m.problems}
	}
	if len(m.conflicts) > 0 && m.resolve == ResolveNone {
		return Result{Conflicts: m.conflicts}, nil
	}
	data, err := marshalDoc(mergedPlan, out, false)
	if err != nil {
		return Result{}, err
	}
	d, err := plan.Decode(bytes.NewReader(data))
	if err != nil {
		return Result{}, err
	}
	return Result{Doc: d, Conflicts: m.conflicts}, nil
}

type merger struct {
	newID     plan.IDGen
	planID    string
	resolve   Resolve
	noBase    bool
	fresh     map[string]bool
	problems  []string
	conflicts []Conflict
}

// pick is the value a field conflict takes: SQLite's with --resolve=db, else the file's (which
// is also what a conflict reports, when nothing is saved).
func (m *merger) pick(yours, stored json.RawMessage) json.RawMessage {
	if m.resolve == ResolveDB {
		return stored
	}
	return yours
}

func (m *merger) problem(format string, a ...any) {
	m.problems = append(m.problems, fmt.Sprintf(format, a...))
}

func show(id string) string {
	if id == "" {
		return "null"
	}
	return id
}

func where(list string, i int, id string) string {
	return fmt.Sprintf("%s[%d] (%s)", list, i, show(id))
}

func jsonString(s string) json.RawMessage { b, _ := json.Marshal(s); return b }

func (m *merger) checkKeys(where string, it item, allowed []string) {
	var bad []string
	for k := range it {
		if !slices.Contains(allowed, k) {
			bad = append(bad, k)
		}
	}
	sort.Strings(bad)
	for _, k := range bad {
		m.problem("%s: unknown field %q (want %s)", where, k, strings.Join(allowed, ", "))
	}
}

// mergeFields merges one item's fields three ways. A field the cache leaves out counts as
// unchanged by the agent. For a new item (no base), the cache's fields are taken as they are.
func (m *merger) mergeFields(w string, c, b, s item, fields []string, exists bool) item {
	out := item{}
	for _, f := range fields {
		cv, inC := c[f]
		bv, sv := b[f], s[f]
		switch {
		case !exists:
			if inC {
				out[f] = cv
			}
		case !inC || same(cv, bv):
			out[f] = sv
		case same(cv, sv) || (same(sv, bv) && !m.noBase):
			out[f] = cv
		default:
			// Both sides changed it, or (with no base) the file differs from SQLite.
			m.conflicts = append(m.conflicts, conflictAt(Conflict{Where: w, Field: f, Yours: cv, Stored: sv}))
			out[f] = m.pick(cv, sv)
		}
		if out[f] == nil {
			delete(out, f) // left out on every side
		}
	}
	return out
}

// mergeAdded merges an item that the base doesn't have and both sides do: every difference is a conflict.
func (m *merger) mergeAdded(w string, c, s item, fields []string) item {
	was := m.noBase
	m.noBase = true
	defer func() { m.noBase = was }()
	return m.mergeFields(w, c, s, s, fields, true)
}

// checkNumbers reports a new phase or task whose number SQLite has given to another one.
func (m *merger) checkNumbers(lists map[string][]item, stored doc) {
	text := func(raw json.RawMessage) string {
		var v string
		_ = json.Unmarshal(raw, &v)
		return v
	}
	for _, l := range []struct{ list, noun string }{{"phases", "phase"}, {"tasks", "task"}, {"blockers", "blocker"}} {
		was, taken := map[string]bool{}, map[string]item{}
		for _, si := range stored.Lists[l.list] {
			was[si.id()] = true
		}
		for _, it := range lists[l.list] {
			if was[it.id()] {
				taken[text(it["slug"])] = it
			}
		}
		for _, it := range lists[l.list] {
			slug := text(it["slug"])
			if l.list == "blockers" && !plan.ValidBlockerNumber(slug) {
				continue // gad makes up the others
			}
			if other, ok := taken[slug]; ok && !was[it.id()] {
				m.problem("%s %s (%s) is new in your file, but SQLite already has a %s %s (%s); give yours another number and push again",
					l.noun, slug, text(it["title"]), l.noun, slug, text(other["title"]))
			}
		}
	}
}

// mergeList merges one list, returning the merged list to save.
func (m *merger) mergeList(e entity, c, b, s []item) (merged []item) {
	allowed := slices.Concat([]string{"id", "plan_id"}, e.fields, e.fixed, e.readOnly, []string{"deleted"})
	byID := func(l []item) map[string]item {
		out := map[string]item{}
		for _, it := range l {
			out[it.id()] = it
		}
		return out
	}
	bm, sm := byID(b), byID(s)
	inCache := map[string]bool{}

	for i, it := range c {
		id := it.id()
		w := where(e.list, i, id)
		m.checkKeys(w, it, allowed)
		if raw, ok := it["id"]; ok && id == "" && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			m.problem("%s: id: want a string", w)
			continue
		}
		if raw, ok := it["plan_id"]; ok {
			var pid string
			_ = json.Unmarshal(raw, &pid)
			if pid != m.planID {
				m.problem("%s: plan_id %s is not the plan's id %s", w, show(pid), m.planID)
			}
		}
		if inCache[id] && id != "" {
			m.problem("%s: id %s appears twice", w, id)
			continue
		}
		inCache[id] = true
		bi, inBase := bm[id]
		si, inStored := sm[id]
		switch {
		case id != "" && !inBase && inStored:
			// Both sides gained it since the base: two branches' files merged by git, say. There's no
			// earlier value to tell whose edit a difference is, so each one is a conflict.
			n := m.mergeAdded(w, it, si, e.fields)
			for _, f := range e.fixed {
				n[f] = si[f]
			}
			n["id"], n["plan_id"] = jsonString(id), jsonString(m.planID)
			merged = append(merged, n)
		case !inBase && m.noBase && id != "" && !m.fresh[id] && !it.deleted():
			// The file has the row's ID comment, but SQLite doesn't have the row: deleted there.
			m.conflicts = append(m.conflicts, conflictAt(Conflict{
				Where: w,
				Note:  "in your file, but deleted in SQLite. --resolve=file creates it again; --resolve=db leaves it deleted",
			}))
			if m.resolve == ResolveFile {
				merged = append(merged, m.newItem(e, w, it, id))
			}
		case !inBase:
			// New.
			if it.deleted() {
				continue
			}
			if id == "" {
				id = m.newID()
			} else if !plan.ValidID(id) {
				m.problem("%s: id %q isn't a lowercase UUIDv7", w, id)
				continue
			}
			merged = append(merged, m.newItem(e, w, it, id))
		case it.deleted():
			if !inStored {
				continue // deleted on both sides
			}
			note := ""
			switch {
			case m.noBase:
				note = "stored, but not in your file. --resolve=file deletes it; --resolve=db keeps it"
			case !sameItem(e, bi, si):
				note = fmt.Sprintf("deleted in your file, but changed in SQLite since (gad %s get %s). --resolve=file deletes it; --resolve=db keeps it, with SQLite's values", e.list, show(id))
			}
			if note == "" {
				continue // deleted
			}
			m.conflicts = append(m.conflicts, conflictAt(Conflict{Where: w, Note: note}))
			if m.resolve != ResolveFile {
				merged = append(merged, si)
			}
		case !inStored:
			if sameFields(e, it, bi) {
				continue // unchanged in the draft: it stays deleted
			}
			m.conflicts = append(m.conflicts, conflictAt(Conflict{
				Where: w,
				Note:  "changed in your file, but deleted in SQLite since. --resolve=file creates it again with your values; --resolve=db leaves it deleted",
			}))
			if m.resolve == ResolveFile {
				merged = append(merged, m.newItem(e, w, it, id))
			}
		default:
			n := m.mergeFields(w, it, bi, si, e.fields, true)
			for _, f := range e.fixed {
				n[f] = si[f]
			}
			n["id"], n["plan_id"] = jsonString(id), jsonString(m.planID)
			merged = append(merged, n)
		}
	}

	// Items the base has that the cache dropped without marking them deleted.
	var missing []string
	for _, bi := range b {
		if !inCache[bi.id()] {
			missing = append(missing, bi.id())
		}
	}
	if len(missing) > 0 {
		m.problem("%s: the cache leaves out %d stored item(s): %s. Nothing was saved. To delete an item, keep it and add \"deleted\": true",
			e.list, len(missing), strings.Join(missing, ", "))
	}

	// Items SQLite gained since the pull: keep them, after the item before them in SQLite.
	for k, si := range s {
		id := si.id()
		if _, ok := bm[id]; ok || inCache[id] {
			continue
		}
		merged = insertAfter(merged, si, s, k)
	}
	return merged
}

// newItem is a cache row saved as new, with the given ID: its fields as the cache has them, plus
// defaults for what it leaves out.
func (m *merger) newItem(e entity, w string, it item, id string) item {
	n := m.mergeFields(w, it, nil, nil, slices.Concat(e.fields, e.fixed, e.readOnly), false)
	n["id"], n["plan_id"] = jsonString(id), jsonString(m.planID)
	m.defaults(e.list, n)
	return n
}

// insertAfter puts it into list after the nearest item that comes before it in order (or first).
func insertAfter(list []item, it item, order []item, k int) []item {
	for j := k - 1; j >= 0; j-- {
		prev := order[j].id()
		for i, x := range list {
			if x.id() == prev {
				return slices.Insert(list, i+1, it)
			}
		}
	}
	return slices.Insert(list, 0, it)
}

func sameFields(e entity, a, b item) bool {
	for _, f := range e.fields {
		if v, ok := a[f]; ok && !same(v, b[f]) {
			return false
		}
	}
	return true
}

func sameItem(e entity, a, b item) bool {
	for _, f := range e.fields {
		if !same(a[f], b[f]) {
			return false
		}
	}
	return true
}

// defaults fills what a new item may leave out.
func (m *merger) defaults(list string, n item) {
	set := func(k, v string) {
		if _, ok := n[k]; !ok {
			n[k] = json.RawMessage(v)
		}
	}
	switch list {
	case "tasks":
		set("kind", `"task"`)
		set("status", `"todo"`)
		set("priority", `"medium"`)
		set("comments", "null")
		var kind string
		_ = json.Unmarshal(n["kind"], &kind)
		if kind == string(plan.KindTodo) {
			set("phase_id", "null")
		}
	case "notes":
		set("task_id", "null")
		set("title", `""`)
		set("body", `""`)
		set("slug", `""`)
	case "blockers":
		for _, k := range []string{"task_id", "blocking_task_id", "outcome", "resolved_at"} {
			set(k, "null")
		}
		set("title", `""`)
		set("slug", `""`)
	case "waits":
		for _, k := range []string{"task_id", "blocker_id", "blocking_task_id", "blocking_blocker_id"} {
			set(k, "null")
		}
	case "links":
		// Only a target as text: an orphan, which the store links if the text names a stored
		// plan or task ("plan-b", "plan-b:2.1").
		var ref, toPlan, toTask *string
		_ = json.Unmarshal(n["to_ref"], &ref)
		_ = json.Unmarshal(n["to_plan_id"], &toPlan)
		_ = json.Unmarshal(n["to_task_id"], &toTask)
		set("orphan", strconv.FormatBool(ref != nil && toPlan == nil && toTask == nil))
		for _, k := range []string{"from_task_id", "to_plan_id", "to_task_id", "to_ref"} {
			set(k, "null")
		}
		set("title", `""`)
		set("slug", `""`)
	case "artifacts":
		set("slug", `""`)
		set("task_ids", "[]")
	}
}

// resolveRefs lets items point to a phase or task by its slug ("2", "1.1") instead of its ID, and
// gives new to-dos without a slug the next todo-<n>. New notes, blockers and links need no slug:
// the store derives theirs at every save. A blocker's blocking_task_id may also name a task in
// another plan, "plan-b:1.1": it becomes blocking_task_ref, which the store looks up.
func (m *merger) resolveRefs(lists map[string][]item) {
	phaseBySlug, taskBySlug := map[string]string{}, map[string]string{}
	for _, it := range lists["phases"] {
		var slug string
		_ = json.Unmarshal(it["slug"], &slug)
		phaseBySlug[slug] = it.id()
	}
	maxTodo := 0
	for _, it := range lists["tasks"] {
		var slug string
		_ = json.Unmarshal(it["slug"], &slug)
		var n int
		if _, err := fmt.Sscanf(slug, "todo-%d", &n); err == nil && n > maxTodo {
			maxTodo = n
		}
	}
	ref := func(list string, i int, it item, key string, bySlug map[string]string) {
		var v string
		if json.Unmarshal(it[key], &v) != nil || v == "" || plan.ValidID(v) {
			return
		}
		id, ok := bySlug[v]
		if !ok {
			m.problem("%s: %s %q is neither an ID nor the slug of one in this plan", where(list, i, it.id()), key, v)
			return
		}
		it[key] = jsonString(id)
	}
	phaseSlug := map[string]string{} // phase id -> slug
	for slug, id := range phaseBySlug {
		phaseSlug[id] = slug
	}
	for i, it := range lists["tasks"] {
		ref("tasks", i, it, "phase_id", phaseBySlug)
		var kind, slug, phaseID string
		_ = json.Unmarshal(it["kind"], &kind)
		_ = json.Unmarshal(it["slug"], &slug)
		_ = json.Unmarshal(it["phase_id"], &phaseID)
		switch {
		case slug != "":
		case kind == string(plan.KindTodo):
			maxTodo++
			it["slug"] = jsonString(fmt.Sprintf("todo-%d", maxTodo))
		case phaseSlug[phaseID] != "":
			s := nextSlug(lists["tasks"], phaseSlug[phaseID])
			it["slug"] = jsonString(s)
		}
	}
	// Built after new tasks get their slugs, so notes, blockers and links added in the same
	// cache can name a new task by the slug it was just given.
	for _, it := range lists["tasks"] {
		var slug string
		_ = json.Unmarshal(it["slug"], &slug)
		taskBySlug[slug] = it.id()
	}
	for i, it := range lists["notes"] {
		ref("notes", i, it, "task_id", taskBySlug)
	}

	for i, it := range lists["blockers"] {
		ref("blockers", i, it, "task_id", taskBySlug)
		var on string
		if json.Unmarshal(it["blocking_task_id"], &on) == nil && on != "" && !plan.ValidID(on) {
			if id, ok := taskBySlug[on]; ok {
				it["blocking_task_id"] = jsonString(id)
			} else if p, t, ok := plan.SplitTaskRef(on); ok {
				it["blocking_task_id"] = json.RawMessage("null")
				it["blocking_task_ref"] = jsonString(plan.TaskRef(p, t))
			} else {
				m.problem("%s: blocking_task_id %q is neither an ID, a task slug in this plan, nor \"<plan-slug>:<task-slug>\"",
					where("blockers", i, it.id()), on)
			}
		}
	}
	for i, it := range lists["links"] {
		ref("links", i, it, "from_task_id", taskBySlug)
		var to, toPlan string
		if json.Unmarshal(it["to_task_id"], &to) == nil && to != "" && !plan.ValidID(to) {
			ref("links", i, it, "to_task_id", taskBySlug)
			if _ = json.Unmarshal(it["to_plan_id"], &toPlan); toPlan == "" {
				it["to_plan_id"] = jsonString(m.planID) // a slug names a task in this plan
			}
		}
	}
}

// nextSlug returns <phase>.<n+1> for the highest task number n in the phase.
func nextSlug(tasks []item, phase string) string {
	max := 0
	for _, it := range tasks {
		var slug string
		_ = json.Unmarshal(it["slug"], &slug)
		rest, ok := strings.CutPrefix(slug, phase+".")
		if !ok {
			continue
		}
		var n int
		_, _ = fmt.Sscanf(rest, "%d", &n) // a non-number leaves 0
		if n > max {
			max = n
		}
	}
	return fmt.Sprintf("%s.%d", phase, max+1)
}

// marshalDoc writes a merged document in the document's field order. withDeleted keeps deleted
// markers, for writing a conflicted draft back to the cache.
func marshalDoc(p item, lists map[string][]item, withDeleted bool) ([]byte, error) {
	order := map[string][]string{
		"plan":   {"id", "slug", "title", "objective", "created_at", "tags", "priority"},
		"phases": {"id", "plan_id", "slug", "title"},
		"tasks": {
			"id", "plan_id", "phase_id", "slug", "title", "kind", "status", "priority", "comments",
			"design", "relevant_files", "unknowns", "verification",
		},
		"notes": {"id", "plan_id", "task_id", "slug", "title", "kind", "body"},
		"blockers": {
			"id", "plan_id", "task_id", "blocking_task_id", "slug", "title", "kind", "body", "relevant_files",
			"outcome", "resolved_at", "priority", "blocking_task_ref", "blocking_task_status",
		},
		"waits":     {"id", "plan_id", "task_id", "blocker_id", "blocking_task_id", "blocking_blocker_id", "blocking_ref", "blocking_open"},
		"links":     {"id", "plan_id", "from_task_id", "to_plan_id", "to_task_id", "slug", "title", "kind", "orphan", "to_ref"},
		"artifacts": {"id", "plan_id", "slug", "title", "kind", "target", "task_ids"},
	}
	var b bytes.Buffer
	writeItem := func(it item, keys []string, ind string) error {
		if withDeleted && it.deleted() {
			keys = append(slices.Clone(keys), "deleted")
		}
		b.WriteString("{")
		first := true
		for _, k := range keys {
			v, ok := it[k]
			if !ok {
				continue
			}
			var compact bytes.Buffer
			if err := json.Compact(&compact, v); err != nil {
				return err
			}
			if !first {
				b.WriteString(",")
			}
			first = false
			kb, _ := json.Marshal(k)
			b.WriteString("\n" + ind + "  " + string(kb) + ": " + compact.String())
		}
		b.WriteString("\n" + ind + "}")
		return nil
	}
	b.WriteString("{\n  \"plan\": ")
	if err := writeItem(p, order["plan"], "  "); err != nil {
		return nil, err
	}
	for _, l := range listNames {
		b.WriteString(",\n  \"" + l + "\": [")
		for i, it := range lists[l] {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString("\n    ")
			if err := writeItem(it, order[l], "    "); err != nil {
				return nil, err
			}
		}
		if len(lists[l]) > 0 {
			b.WriteString("\n  ")
		}
		b.WriteString("]")
	}
	b.WriteString("\n}\n")
	return b.Bytes(), nil
}
