package plan

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Artifact is a file or web page that belongs to a plan: a note, a mockup, a Claude artifact. gad
// stores where it is, never what it says. It shows as a short link, its label ("Note 1"), in the
// Brief comments of its tasks. Fields are in the artifacts table's column order, then its tasks,
// which are rows of artifact_tasks.
type Artifact struct {
	ID     string       `json:"id"`
	PlanID string       `json:"plan_id"`
	Slug   string       `json:"slug"` // its label: "note-1" shows as "Note 1". "" when new: the store gives it the next number
	Title  string       `json:"title"`
	Kind   ArtifactKind `json:"kind"`
	Target string       `json:"target"` // a path relative to the plan's file ("notes/x.md"), or an http(s) URL
	// TaskIDs are the tasks it matters to, in this document; none means the plan as a whole.
	TaskIDs []string `json:"task_ids"`
}

// ArtifactKind says what an artifact is. It's the first part of its label, so it never changes.
type ArtifactKind string

const (
	ArtifactLink     ArtifactKind = "link" // a web page that isn't one of the others
	ArtifactLog      ArtifactKind = "log"
	ArtifactMock     ArtifactKind = "mock"
	ArtifactNote     ArtifactKind = "note"
	ArtifactResearch ArtifactKind = "research"
	ArtifactTaskDoc  ArtifactKind = "task_doc" // a file in plans/tasks/; "Task 1" would read as a task number
	ArtifactTodoDoc  ArtifactKind = "todo_doc" // a file in plans/todos/
)

// ArtifactKinds lists the artifact kinds.
var ArtifactKinds = []ArtifactKind{ArtifactLink, ArtifactLog, ArtifactMock, ArtifactNote, ArtifactResearch, ArtifactTaskDoc, ArtifactTodoDoc}

// Valid reports whether k is one of the ArtifactKind constants.
func (k ArtifactKind) Valid() bool { return slices.Contains(ArtifactKinds, k) }

// folderKinds is the kind of the files in each of the plans directory's artifact folders.
var folderKinds = map[string]ArtifactKind{
	"logs": ArtifactLog, "mocks": ArtifactMock, "notes": ArtifactNote, "research": ArtifactResearch,
	"tasks": ArtifactTaskDoc, "todos": ArtifactTodoDoc,
}

// KindOfTarget is the kind an artifact has when none is given: link for a URL, or the kind of the
// folder a file is in. It's "" for a file anywhere else.
func KindOfTarget(target string) ArtifactKind {
	if IsURL(target) {
		return ArtifactLink
	}
	folder, _, ok := strings.Cut(target, "/")
	if !ok {
		return ""
	}
	return folderKinds[folder]
}

// IsURL reports whether an artifact's target is a web page rather than a file.
func IsURL(target string) bool {
	l := strings.ToLower(target)
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

var (
	artifactSlugRe = regexp.MustCompile(`^([a-z]+(?:_[a-z]+)*)-([1-9][0-9]*)$`)
	// schemeRe is how a URL that isn't http(s) starts: "javascript:", "file:", "mailto:".
	schemeRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
	// artifactLabelRe is a label as ArtifactLabel writes it.
	artifactLabelRe = regexp.MustCompile(`^[A-Z][a-z]*(?: [a-z]+)* [1-9][0-9]*$`)
)

// ArtifactNumber is the number in an artifact's slug: 2 for "note-2". ok is false unless it's a
// slug of that kind.
func ArtifactNumber(slug string, kind ArtifactKind) (n int, ok bool) {
	m := artifactSlugRe.FindStringSubmatch(slug)
	if m == nil || m[1] != string(kind) {
		return 0, false
	}
	n, err := strconv.Atoi(m[2])
	return n, err == nil
}

// ValidArtifactSlug reports whether s is an artifact's slug: note-1, task_doc-2.
func ValidArtifactSlug(s string) bool {
	m := artifactSlugRe.FindStringSubmatch(s)
	return m != nil && ArtifactKind(m[1]).Valid()
}

// Label is the artifact's short link text: "Note 1", "Task doc 2".
func (a Artifact) Label() string {
	s := strings.NewReplacer("_", " ", "-", " ").Replace(a.Slug)
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// ArtifactSlug is the slug and kind of a label: "Task doc 2" is "task_doc-2". ok is false for
// anything that isn't a label.
func ArtifactSlug(label string) (slug string, kind ArtifactKind, ok bool) {
	if !artifactLabelRe.MatchString(label) {
		return "", "", false
	}
	i := strings.LastIndexByte(label, ' ')
	kind = ArtifactKind(strings.ReplaceAll(strings.ToLower(label[:i]), " ", "_"))
	return string(kind) + "-" + label[i+1:], kind, kind.Valid()
}

// CheckTarget says what's wrong with an artifact's target, or returns "". Targets are written as
// markdown link targets in a table, and become links on a web page, so the characters that would
// break a link are refused, and so is every scheme but http and https.
func CheckTarget(target string) string {
	if target == "" {
		return "is empty; give a path relative to the plan's file (notes/x.md) or an http(s) URL"
	}
	if strings.ContainsFunc(target, func(r rune) bool { return r <= ' ' || r == 0x7f || strings.ContainsRune("()<>|\\`\"", r) }) {
		if IsURL(target) {
			return `has a space or one of ()<>|\` + "`" + `", which break a markdown link; percent-encode it (%28 for a parenthesis)`
		}
		return `has a space or one of ()<>|\` + "`" + `", which break a markdown link; rename the file`
	}
	if IsURL(target) {
		u, err := url.Parse(target)
		switch {
		case err != nil || u.Host == "":
			return "isn't a valid URL"
		case u.User != nil:
			return "has a user name or password in it; leave that out, since plans are committed"
		}
		return ""
	}
	switch {
	case schemeRe.MatchString(target):
		return "must be a file's path or an http(s) URL"
	case strings.HasPrefix(target, "/") || strings.HasPrefix(target, "~"):
		return "is an absolute path; make it relative to the plan's file (notes/x.md)"
	case strings.ContainsAny(target, "#?"):
		return "has a # or ?, which a link cuts the path at; leave out the section, or rename the file"
	case path.Clean(target) != target || target == "." || target == ".." || strings.HasSuffix(target, "/.."):
		return fmt.Sprintf("isn't a clean path to a file; write it as %s", path.Clean(target))
	}
	return ""
}

// SortArtifacts puts artifacts in label order, and each one's tasks in document order.
func (d *Document) SortArtifacts() {
	at := make(map[string]int, len(d.Tasks))
	for i, t := range d.Tasks {
		at[t.ID] = i
	}
	slices.SortStableFunc(d.Artifacts, func(a, b Artifact) int { return CompareSlugs(a.Slug, b.Slug) })
	for i := range d.Artifacts {
		ids := slices.Clone(d.Artifacts[i].TaskIDs)
		slices.SortStableFunc(ids, func(a, b string) int { return at[a] - at[b] })
		d.Artifacts[i].TaskIDs = ids
	}
}

// artifacts checks the document's artifacts.
func (d Document) artifacts(add func(string, ...any), checkID func(where, id string), tasks map[string]Task) {
	slugs, targets := map[string]bool{}, map[string]string{}
	for i, a := range d.Artifacts {
		where := fmt.Sprintf("artifact %d (%q)", i, a.Slug)
		checkID(where, a.ID)
		if a.PlanID != d.Plan.ID {
			add("%s: plan_id %q is not the plan's id %q", where, a.PlanID, d.Plan.ID)
		}
		if !a.Kind.Valid() {
			add("%s: unknown kind %q (want link, log, mock, note, research, task_doc or todo_doc)", where, a.Kind)
		} else if _, ok := ArtifactNumber(a.Slug, a.Kind); a.Slug != "" && !ok {
			add("%s: slug isn't %s-<number>", where, a.Kind)
		}
		if a.Slug != "" && slugs[a.Slug] {
			add("%s: duplicate artifact slug %q; give one of them the next free number in the plan file", where, a.Slug)
		}
		slugs[a.Slug] = true
		for _, msg := range a.check(tasks) {
			add("%s: %s", where, msg)
		}
		if first, ok := targets[a.Target]; ok {
			add("%s: target %q is already %s", where, a.Target, first)
		}
		targets[a.Target] = fmt.Sprintf("artifact %d (%q)", i, a.Slug)
	}
}

// CheckArtifact says what's wrong with one artifact's own fields, or returns "": its title, its
// target, and its tasks, which must be in d's Task List.
func (d Document) CheckArtifact(a Artifact) string {
	tasks := make(map[string]Task, len(d.Tasks))
	for _, t := range d.Tasks {
		tasks[t.ID] = t
	}
	return strings.Join(a.check(tasks), "; ")
}

func (a Artifact) check(tasks map[string]Task) (problems []string) {
	if strings.TrimSpace(a.Title) == "" {
		problems = append(problems, "title is empty; say what it is")
	} else if strings.Contains(a.Title, "\n") {
		problems = append(problems, "title has a line break; it's one line")
	}
	if msg := CheckTarget(a.Target); msg != "" {
		problems = append(problems, fmt.Sprintf("target %q %s", a.Target, msg))
	}
	seen := map[string]bool{}
	for _, id := range a.TaskIDs {
		t, ok := tasks[id]
		switch {
		case !ok:
			problems = append(problems, fmt.Sprintf("task_ids: %q is not a task in this document", id))
		case !t.Kind.InTaskList():
			problems = append(problems, fmt.Sprintf("task_ids: %q is a to-do, which has no Brief comments to show it in", t.Slug))
		case seen[id]:
			problems = append(problems, fmt.Sprintf("task_ids: %q appears twice", id))
		}
		seen[id] = true
	}
	return problems
}
