package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/store"
)

// `gad plans files` lists a plan's
// supporting files: the files in the plans directory's subfolders (research/, tasks/, notes/, …)
// whose names start with the plan's slug, the conventions' "Plan artifacts", and whether each is an
// artifact: linked to a plan with `gad artifacts`. With
// no plan it also lists the orphans, which a push counts. It scans the disk and stores nothing.
// Paths are relative to the git root holding the directory, so the output is the same in every
// checkout.

// artifactFolders are the conventions' artifact folders. A link into one of them counts even
// when the folder doesn't exist yet; any other subfolder of the plans directory counts too.
var artifactFolders = []string{"research", "tasks", "logs", "notes", "todos", "mocks"}

// PlanFile is one supporting file of a plan.
type PlanFile struct {
	Path   string `json:"path"`   // relative to the repo root: plans/research/<slug>-research-x.md
	Folder string `json:"folder"` // the subfolder: research, tasks, …
	Linked bool   `json:"linked"` // it's one of the plan's artifacts
}

// MissingFile is a link from the plan's markdown into an artifact folder whose file isn't there.
type MissingFile struct {
	Path string `json:"path"` // as a path relative to the repo root
	From string `json:"from"` // where the link is: <plan file>:<line>
}

// PlanFiles is the output of `gad plans files`.
type PlanFiles struct {
	PlanID   string        `json:"plan_id"`
	Slug     string        `json:"slug"`
	Dir      string        `json:"dir"`       // the plans directory, relative to the repo root
	PlanFile *string       `json:"plan_file"` // <dir>/<slug>.md, null when it isn't there
	Files    []PlanFile    `json:"files"`
	Missing  []MissingFile `json:"missing"`
}

// Orphan is a file in an artifact folder that isn't an artifact of any plan.
type Orphan struct {
	Path   string `json:"path"`
	Folder string `json:"folder"`
	Plan   string `json:"plan"`   // the slug it's named after, "" when it matches none
	Reason string `json:"reason"` // no_plan, plan_not_in_dir or unlinked
}

// AllPlanFiles is the output of `gad plans files` with no <plan-id>.
type AllPlanFiles struct {
	Dir     string      `json:"dir"`
	Plans   []PlanFiles `json:"plans"`
	Orphans []Orphan    `json:"orphans"`
}

// runPlanFiles prints a plan's supporting files; with no <plan-id>, every plan's in the
// directory, and the files no plan accounts for, which it also reports on stderr.
func runPlanFiles(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans files")
	dbPath := dbFlag(env, fs)
	dir := fs.String("dir", "plans", "the plans directory: <slug>.md and the artifact folders under it")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "plans files: want at most one <plan-id>")
	}
	d, err := readPlanDir(*dir)
	if err != nil {
		return fail(env, "%v", err)
	}
	if len(pos) == 0 {
		return allPlanFiles(env, *dbPath, d)
	}
	st, doc, code := loadPlan(env, *dbPath, pos[0])
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // read-only
	stored, err := storedSlugs(st)
	if err != nil {
		return fail(env, "%v", err)
	}
	linked := map[string]bool{}
	for _, a := range doc.Artifacts {
		linked[path.Clean(a.Target)] = true
	}
	inFile, err := d.targetsIn(doc.Plan.Slug)
	if err != nil {
		return fail(env, "%v", err)
	}
	for _, t := range inFile {
		linked[t] = true
	}
	out, err := d.planFiles(doc.Plan.Slug, append(stored, d.plans...), linked)
	if err != nil {
		return fail(env, "%v", err)
	}
	out.PlanID = doc.Plan.ID
	if out.PlanFile == nil {
		warnf(env, "%s isn't there: links not checked (a closed plan: pass --dir with the folder its file moved to)", d.rel(d.planPath(doc.Plan.Slug)))
	}
	warnMissing(env, out.Missing)
	return output(env, encodeIndented(out))
}

// allPlanFiles is `plans files` with no <plan-id>: each plan in the directory (a <slug>.md), and
// the orphans, with a warning on stderr for each orphan and each missing file. The database is
// optional: it adds the stored plans' slugs, IDs and artifacts.
func allPlanFiles(env Env, dbPath string, d planDir) int {
	ids := map[string]string{}
	var stored []string
	st, err := openExisting(env, dbPath)
	if err == nil {
		defer st.Close() //nolint:errcheck // read-only
		list, err := st.List(context.Background())
		if err != nil {
			return fail(env, "%v", err)
		}
		for _, p := range list {
			ids[p.Slug] = p.ID
			stored = append(stored, p.Slug)
		}
	} else if !errors.Is(err, errNoDB) {
		return fail(env, "%v", err)
	}
	slugs := append(slices.Clone(d.plans), stored...)
	out := AllPlanFiles{Dir: d.relDir, Plans: []PlanFiles{}, Orphans: []Orphan{}}
	linked, err := d.linked(env, storedTargets(st))
	if err != nil {
		return fail(env, "%v", err)
	}
	for _, slug := range d.plans {
		pf, err := d.planFiles(slug, slugs, linked[slug])
		if err != nil {
			return fail(env, "%v", err)
		}
		pf.PlanID = ids[slug]
		out.Plans = append(out.Plans, pf)
		warnMissing(env, pf.Missing)
	}
	orphans, err := d.orphans(linked)
	if err != nil {
		return fail(env, "%v", err)
	}
	for _, f := range orphans {
		o := Orphan{Path: d.rel(filepath.Join(d.abs, f.folder, f.name)), Folder: f.folder, Plan: owner(f.name, slugs)}
		switch {
		case o.Plan == "":
			o.Reason = "no_plan"
			warnf(env, "%s: not linked to a plan, and no plan's slug starts its name", o.Path)
		case !slices.Contains(d.plans, o.Plan):
			o.Reason = "plan_not_in_dir"
			warnf(env, "%s: not linked to a plan, and its plan %s has no %s (closed? move the file with it)", o.Path, o.Plan, d.rel(d.planPath(o.Plan)))
		default:
			o.Reason = "unlinked"
			warnf(env, "%s: not linked to a plan; it's named after %s", o.Path, o.Plan)
		}
		out.Orphans = append(out.Orphans, o)
	}
	return output(env, encodeIndented(out))
}

// linked is the files that are artifacts, by the slug of the plan they're of: as folder/name, relative
// to the plans directory. It reads the stored plans of this repo, unless st is nil, and the plan files
// in the directory, which may be from a branch this database hasn't seen.
func (d planDir) linked(env Env, stored func(repos []string) (map[string][]string, error)) (map[string]map[string]bool, error) {
	out := map[string]map[string]bool{}
	add := func(slug string, targets []string) {
		if out[slug] == nil {
			out[slug] = map[string]bool{}
		}
		for _, t := range targets {
			out[slug][path.Clean(t)] = true
		}
	}
	if stored != nil {
		targets, err := stored(d.repos(env))
		if err != nil {
			return nil, err
		}
		for slug, targets := range targets {
			add(slug, targets)
		}
	}
	for _, slug := range d.plans {
		targets, err := d.targetsIn(slug)
		if err != nil {
			return nil, err
		}
		add(slug, targets)
	}
	return out, nil
}

// repos is what the repo of the directory may be called, for store.InRepo: none outside a repo.
func (d planDir) repos(env Env) []string {
	if r := env.repoAt(d.abs); r.Name != "" {
		return []string{r.Name, r.Folder}
	}
	return nil
}

// targetsIn lists the artifacts in the plan file of slug; none when it isn't there.
func (d planDir) targetsIn(slug string) ([]string, error) {
	src, err := os.ReadFile(d.planPath(slug)) //nolint:gosec // a plan file in the directory the user named
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return mdplan.ArtifactTargets(src), nil
}

// noPlanMark, in a note's or research file's first five lines, says it belongs to no plan.
const noPlanMark = "gad:no-plan"

// orphans lists the files in the artifact folders that aren't an artifact of any plan. Only notes and
// research may belong to none, and say so. The folders' own instructions aren't a
// plan's files.
func (d planDir) orphans(linked map[string]map[string]bool) ([]dirEntry, error) {
	var out []dirEntry
	for _, f := range d.files {
		if !slices.Contains(artifactFolders, f.folder) || slices.Contains([]string{"AGENTS.md", "CLAUDE.md", "README.md"}, f.name) {
			continue
		}
		taken := false
		for _, targets := range linked {
			taken = taken || targets[f.folder+"/"+f.name]
		}
		if taken {
			continue
		}
		if f.folder == "notes" || f.folder == "research" {
			exempt, err := hasNoPlanMark(filepath.Join(d.abs, f.folder, f.name))
			if err != nil {
				return nil, err
			}
			if exempt {
				continue
			}
		}
		out = append(out, f)
	}
	return out, nil
}

func hasNoPlanMark(p string) (bool, error) {
	f, err := os.Open(p) //nolint:gosec // a file in the directory the user named
	if err != nil {
		return false, err
	}
	defer f.Close()                                  //nolint:errcheck // opened for reading
	head, err := io.ReadAll(io.LimitReader(f, 4096)) // five lines, whatever the file is
	lines := strings.SplitN(string(head), "\n", 6)
	return strings.Contains(strings.Join(lines[:min(5, len(lines))], "\n"), noPlanMark), err
}

// warnUnlinked warns after a push of the plans pushed, in dir, of the files there that no plan links, and
// of the Claude Artifacts that those plans only mention. It only reports: a problem finding them never
// fails the push.
func warnUnlinked(env Env, stored func([]string) (map[string][]string, error), dir string, pushed []Files) {
	d, err := readPlanDir(dir)
	var linked map[string]map[string]bool
	if err == nil {
		linked, err = d.linked(env, stored)
	}
	var files []dirEntry
	if err == nil {
		files, err = d.orphans(linked)
	}
	if err != nil {
		warnf(env, "couldn't look for files no plan links: %v", err)
		return
	}
	if len(files) > 0 {
		warnOrphans(env, d, dir, files)
	}
	for _, f := range pushed {
		if err := warnPages(env, d, dir, f, linked); err != nil {
			warnf(env, "couldn't look for Claude Artifacts no plan links: %v", err)
		}
	}
}

// claudeArtifactRe is the address of a Claude Artifact, and its ID. It starts after https://, where
// path.Clean has taken a slash out of the linked ones. A real ID is longer than one in an example
// (https://claude.ai/artifact/abc).
var claudeArtifactRe = regexp.MustCompile(`\bclaude\.ai/(?:[a-z]+/)*artifacts?/([A-Za-z0-9-]{20,})`)

// warnPages warns of the Claude Artifacts in a plan's text that aren't an artifact of any plan. Other web
// pages may only be mentioned.
func warnPages(env Env, d planDir, dir string, f Files, linked map[string]map[string]bool) error {
	src, err := os.ReadFile(f.Markdown)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, targets := range linked {
		for t := range targets {
			if m := claudeArtifactRe.FindStringSubmatch(t); m != nil {
				seen[m[1]] = true
			}
		}
	}
	var found []string
	first := ""
	for n, line := range strings.Split(string(src), "\n") {
		for _, m := range claudeArtifactRe.FindAllStringSubmatch(line, -1) {
			if seen[m[1]] {
				continue
			}
			seen[m[1]] = true
			found = append(found, fmt.Sprintf("  line %d: https://%s", n+1, m[0]))
			if first == "" {
				first = "https://" + m[0]
			}
		}
	}
	if len(found) == 0 {
		return nil
	}
	what, link := fmt.Sprintf("%d Claude Artifacts are", len(found)), "Link each one"
	if len(found) == 1 {
		what, link = "1 Claude Artifact is", "Link it"
	}
	pull := "gad sync pull " + f.Slug
	if filepath.Clean(dir) != "plans" {
		pull += " --dir " + dir
	}
	name := f.Markdown
	if abs, err := filepath.Abs(name); err == nil {
		name = d.rel(abs)
	}
	warnf(env, `%s: %s only in the text, not linked to a plan:
%s
  %s to the tasks it matters to (leave out "kind" if it isn't a mockup), then %s:
    gad artifacts create '{"plan_id": "%s", "target": "%s", "kind": "mock", "title": "…", "task_ids": ["1.1"]}'`,
		name, what, strings.Join(found, "\n"), link, pull, f.Slug, first)
	return nil
}

// warnOrphans says how many files no plan links, and what to do about them.
func warnOrphans(env Env, d planDir, dir string, files []dirEntry) {
	counts := map[string]int{}
	for _, f := range files {
		counts[f.folder]++
	}
	var per []string
	for _, folder := range slices.Sorted(maps.Keys(counts)) {
		per = append(per, fmt.Sprintf("%s %d", folder, counts[folder]))
	}
	what, them, list := fmt.Sprintf("%d files under %s/ aren't", len(files), d.relDir), "Research each one", "gad plans files"
	if len(files) == 1 {
		what, them = fmt.Sprintf("1 file under %s/ isn't", d.relDir), "Research it"
	}
	if filepath.Clean(dir) != "plans" {
		list += " --dir " + dir
	}
	warnf(env, `%s linked to a plan: %s
  %s: read it, find the plan and the tasks it belongs to, and link it:
    gad artifacts create '{"plan_id": "<plan>", "target": "%s/<file>", "title": "…", "task_ids": ["1.1"]}'
  To list them: %s
  Only notes and research may stay without a plan. If none fits, write %s in the file's
  first five lines, and it's no longer counted. Ask the user before you delete a file.`,
		what, strings.Join(per, ", "), them, files[0].folder, list, noPlanMark)
}

// warnMissing warns on stderr of each link to a file that isn't there.
func warnMissing(env Env, missing []MissingFile) {
	for _, m := range missing {
		warnf(env, "%s: links to %s, which isn't there", m.From, m.Path)
	}
}

// warnf prints "gad: warning: …" on stderr.
func warnf(env Env, format string, a ...any) {
	fmt.Fprintf(env.Stderr, "gad: warning: "+format+"\n", a...) //nolint:errcheck // stderr: nowhere left to report a failed write
}

// encodeIndented encodes v as gad prints JSON: indented, HTML characters as-is.
func encodeIndented(v any) func(io.Writer) error {
	return func(w io.Writer) error {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(v)
	}
}

// storedSlugs returns the slugs of every stored plan.
func storedSlugs(st *store.Store) ([]string, error) {
	list, err := st.List(context.Background())
	if err != nil {
		return nil, err
	}
	slugs := make([]string, len(list))
	for i, p := range list {
		slugs[i] = p.Slug
	}
	return slugs, nil
}

// planDir is a plans directory as read from the disk.
type planDir struct {
	abs, root, relDir string     // the directory, the git root holding it, and the one relative to the other
	plans             []string   // the slugs of the <slug>.md files in it, by name
	folders           []string   // the artifact folders: the conventions' and every subfolder
	files             []dirEntry // the regular files in its subfolders, by folder then name
}

type dirEntry struct{ folder, name string }

// readPlanDir reads dir: its plan files, its subfolders and their files. Hidden files and
// folders, symlinks and anything else that isn't a regular file are left out.
func readPlanDir(dir string) (planDir, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return planDir{}, err
	}
	if info, err := os.Stat(abs); err != nil {
		return planDir{}, fmt.Errorf("--dir %s: %w", dir, err)
	} else if !info.IsDir() {
		return planDir{}, fmt.Errorf("--dir %s: not a directory", dir)
	}
	d := planDir{abs: abs, root: gitRoot(abs), folders: slices.Clone(artifactFolders)}
	d.relDir = d.rel(abs)
	entries, err := os.ReadDir(abs)
	if err != nil {
		return planDir{}, err
	}
	for _, e := range entries {
		name := e.Name()
		switch {
		case strings.HasPrefix(name, "."):
		case e.Type().IsDir():
			if !slices.Contains(d.folders, name) {
				d.folders = append(d.folders, name)
			}
			files, err := os.ReadDir(filepath.Join(abs, name))
			if err != nil {
				return planDir{}, err
			}
			for _, f := range files {
				if f.Type().IsRegular() && !strings.HasPrefix(f.Name(), ".") {
					d.files = append(d.files, dirEntry{name, f.Name()})
				}
			}
		case e.Type().IsRegular() && strings.HasSuffix(name, ".md"):
			d.plans = append(d.plans, strings.TrimSuffix(name, ".md"))
		}
	}
	return d, nil
}

// rel is p relative to the git root, with forward slashes.
func (d planDir) rel(p string) string {
	r, err := filepath.Rel(d.root, p)
	if err != nil {
		return filepath.ToSlash(p)
	}
	return filepath.ToSlash(r)
}

func (d planDir) planPath(slug string) string { return filepath.Join(d.abs, slug+".md") }

// planFiles lists the files in d's subfolders that belong to the plan slug, and the links in
// <dir>/<slug>.md into those folders. A file belongs to the plan whose slug is the longest
// prefix of its name followed by "-", among slug and slugs, so plan-x's scan leaves out
// plan-x-2's files. linked is the plan's artifacts; one that's named after no plan is the plan's too.
// With no plan file, PlanFile is nil and no link is read.
func (d planDir) planFiles(slug string, slugs []string, linked map[string]bool) (PlanFiles, error) {
	out := PlanFiles{Slug: slug, Dir: d.relDir, Files: []PlanFile{}, Missing: []MissingFile{}}
	slugs = append([]string{slug}, slugs...)

	// The plan's links into the artifact folders: folder/name relative to dir.
	links := map[string]string{} // folder/name -> where the first link to it is
	var linkOrder []string
	planFile := d.planPath(slug)
	if src, err := os.ReadFile(planFile); err == nil { //nolint:gosec // <dir>/<slug>.md, the plan file in the directory the user named
		p := d.rel(planFile)
		out.PlanFile = &p
		for _, l := range artifactLinks(string(src), d.relDir, "", d.folders) {
			if _, err := os.Lstat(filepath.Join(d.abs, filepath.FromSlash(l.path))); l.loose && os.IsNotExist(err) {
				continue
			}
			if _, ok := links[l.path]; !ok {
				links[l.path] = fmt.Sprintf("%s:%d", p, l.line)
				linkOrder = append(linkOrder, l.path)
			}
		}
	} else if !os.IsNotExist(err) {
		return PlanFiles{}, err
	}

	for _, f := range d.files {
		isLinked := linked[f.folder+"/"+f.name]
		if o := owner(f.name, slugs); o != slug && (o != "" || !isLinked) {
			continue
		}
		out.Files = append(out.Files, PlanFile{Path: d.rel(filepath.Join(d.abs, f.folder, f.name)), Folder: f.folder, Linked: isLinked})
	}
	for _, l := range linkOrder {
		p := filepath.Join(d.abs, filepath.FromSlash(l))
		if _, err := os.Lstat(p); os.IsNotExist(err) {
			out.Missing = append(out.Missing, MissingFile{Path: d.rel(p), From: links[l]})
		}
	}
	return out, nil
}

// owner returns the slug among slugs that is the longest prefix of name followed by "-", or "".
func owner(name string, slugs []string) string {
	best := ""
	for _, s := range slugs {
		if len(s) > len(best) && strings.HasPrefix(name, s+"-") {
			best = s
		}
	}
	return best
}

type artifactLink struct {
	path string // folder/name, relative to the plans directory
	line int
	// loose is a path in prose with no extension. It may be a pattern's start
	// (plans/research/x-*), so it's a link only when the file is there.
	loose bool
}

// linkPathRe is a relative path of two or more segments. The first has no "+", so a path on an
// added line of a diff (+plans/research/x.md) is still found.
var linkPathRe = regexp.MustCompile(`[\pL\pN_.-]+(?:/[\pL\pN_.+-]+)+`)

// linkTargetRe is a markdown link's target, without its #fragment or ?query. It stops at
// "<", so a placeholder (research/<file>.md) is left as its folder, which isn't a link.
var linkTargetRe = regexp.MustCompile(`\]\(<?([^)\s#?<>]+)`)

// artifactLinks finds the paths in a markdown file that point into an artifact folder: written
// from the repo root (plans/research/x.md, where dir is "plans"), or as a markdown link target
// relative to the file ([note](research/x.md)). from is the folder holding the file, relative to
// dir: "" for a plan, "research" for a research note. A bare research/x.md in prose isn't a link:
// it could be anything's (logs/gad.log).
func artifactLinks(src, dir, from string, folders []string) []artifactLink {
	var out []artifactLink
	add := func(p string, line int, target bool) {
		if dir != "." {
			var ok bool
			if p, ok = strings.CutPrefix(p, dir+"/"); !ok {
				return
			}
		}
		folder, name, ok := strings.Cut(p, "/")
		if !ok || name == "" || strings.Contains(name, "/") || !slices.Contains(folders, folder) {
			return
		}
		out = append(out, artifactLink{path: p, line: line, loose: !target && !strings.Contains(name, ".")})
	}
	for n, line := range strings.Split(src, "\n") {
		for _, m := range linkTargetRe.FindAllStringSubmatch(line, -1) {
			p := strings.TrimPrefix(m[1], "./")
			switch {
			case strings.HasPrefix(p, "/"): // an absolute path
			case dir != "." && strings.HasPrefix(p, dir+"/"):
				add(path.Clean(p), n+1, true)
			default:
				add(path.Join(dir, from, p), n+1, true)
			}
		}
		if dir == "." {
			continue // only link targets count: see above
		}
		prose := linkTargetRe.ReplaceAllString(line, "](")
		for _, m := range linkPathRe.FindAllStringIndex(prose, -1) {
			if m[0] > 0 && prose[m[0]-1] == '/' {
				continue // the tail of a longer path (an absolute path, a URL)
			}
			add(strings.TrimPrefix(strings.TrimRight(prose[m[0]:m[1]], "."), "./"), n+1, false)
		}
	}
	return out
}

// storedTargets gives the targets of st's artifacts, for planDir.linked; nil when there's no database.
func storedTargets(st *store.Store) func([]string) (map[string][]string, error) {
	if st == nil {
		return nil
	}
	return func(repos []string) (map[string][]string, error) {
		return st.ArtifactTargets(context.Background(), repos)
	}
}
