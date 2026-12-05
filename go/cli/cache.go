package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"gad/internal/mdplan"
	"gad/internal/plan"
	"gad/internal/store"
)

// Shared by `plans render` and the sync commands (sync.go): the summary of the files a sync writes,
// and writing them. The sync commands are the only ones that write files, an exception
// docs/guidelines/cli-interface.md records; stdout still carries only JSON.

const (
	cacheSuffix = ".gad.json"
	baseSuffix  = ".gad.base.json"
)

// Files is the summary `sync push` and `sync pull` print (schema/plan-files.v1.json).
type Files struct {
	PlanID   string `json:"plan_id"`
	Slug     string `json:"slug"`
	Cache    string `json:"cache"`
	Base     string `json:"base"`
	Markdown string `json:"markdown"`
	Created  int    `json:"created"` // phases, tasks, notes, blockers, links and artifacts the apply added
	Updated  int    `json:"updated"`
	Deleted  int    `json:"deleted"`
	DryRun   bool   `json:"dry_run"`
}

// runRenderPlan prints a plan as markdown: a stored plan by ID, or a plan document given inline
// or on stdin. It's the one command whose stdout isn't JSON.
func runRenderPlan(env Env, args []string) int {
	fs := newFlagSet(env, "gad plans render")
	dbPath := dbFlag(env, fs)
	section := fs.String("section", "", "only the section with this title, to edit and send back to gad notes update")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "plans render: want a <plan-id>, or a plan document inline or on stdin")
	}
	var doc plan.Document
	version := "" // a stored plan's, so the output is the file a pull writes
	if len(pos) == 1 && pos[0] != "-" && !strings.HasPrefix(strings.TrimSpace(pos[0]), "{") {
		st, d, code := loadPlan(env, *dbPath, pos[0])
		if st == nil {
			return code
		}
		err := st.View(context.Background(), func(tx *store.Tx) (err error) {
			if doc, err = tx.LoadByID(context.Background(), d.Plan.ID); err == nil {
				version, err = tx.PlanVersion(context.Background(), d.Plan.ID)
			}
			return err
		})
		st.Close() //nolint:errcheck // only read from: nothing to lose
		if err != nil {
			return fail(env, "%v", err)
		}
		if *section != "" {
			text, titles := mdplan.RenderSection(doc, *section, version)
			if text == nil {
				return fail(env, "plan %s has no section %q; it has %s", doc.Plan.Slug, *section, strings.Join(titles, ", "))
			}
			return writeSaved(env, bytes.NewBuffer(text), false, "")
		}
	} else if *section != "" {
		return usageError(env, "plans render: --section is for a stored plan: want <plan>")
	} else {
		data, _, d, code := readDocument(env, pos, 0)
		if data == nil {
			return code
		}
		doc = d
	}
	return writeSaved(env, bytes.NewBuffer(mdplan.RenderAt(doc, version)), false, "")
}

// writeFiles writes each file through a temporary file and a rename, in the order given, so a
// reader never sees half a file.
func writeFiles(data map[string][]byte, order ...string) error {
	for _, path := range order {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // plan files the user edits: normal dir permissions
			return err
		}
		// A new temporary file with a random name, created exclusively: a fixed name could be a
		// symlink planted to redirect the write.
		f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
		if err != nil {
			return err
		}
		tmp := f.Name()
		_, err = f.Write(data[path])
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Chmod(tmp, 0o644) //nolint:gosec // plan files the user edits: normal file permissions
		}
		if err == nil {
			err = os.Rename(tmp, path)
		}
		if err != nil {
			os.Remove(tmp) //nolint:errcheck // cleanup; already returning the write error
			return err
		}
	}
	return nil
}

func printFiles(env Env, f Files, saved bool) int {
	return printSynced(env, f, saved, "to see the result: gad plans get "+f.PlanID)
}

// printAllFiles prints what `sync push --all` and `sync pull --all` did (schema/plan-files-all.v1.json).
func printAllFiles(env Env, fs []Files, saved bool) int {
	return printSynced(env, map[string][]Files{"plans": fs}, saved, "to see the result: gad plans list")
}

func printSynced(env Env, v any, saved bool, hint string) int {
	out, err := encoded(encodeIndented(v))
	if err != nil {
		return fail(env, "%v", err)
	}
	return writeSaved(env, out, saved, hint)
}

// countChanges counts the phases, tasks, notes, blockers, links and artifacts a push created,
// changed and deleted.
func countChanges(before *plan.Document, after plan.Document) (created, updated, deleted int) {
	key := func(d plan.Document) map[string]string {
		m := map[string]string{}
		add := func(id string, v any) { b, _ := json.Marshal(v); m[id] = string(b) }
		for _, x := range d.Phases {
			add(x.ID, x)
		}
		for _, x := range d.Tasks {
			add(x.ID, x)
		}
		for _, x := range d.Notes {
			add(x.ID, x)
		}
		for _, x := range d.Blockers {
			add(x.ID, x)
		}
		for _, x := range d.Links {
			add(x.ID, x)
		}
		for _, x := range d.Artifacts {
			add(x.ID, x)
		}
		return m
	}
	a := key(after)
	b := map[string]string{}
	if before != nil {
		b = key(*before)
	}
	for id, v := range a {
		old, ok := b[id]
		switch {
		case !ok:
			created++
		case old != v:
			updated++
		}
	}
	for id := range b {
		if _, ok := a[id]; !ok {
			deleted++
		}
	}
	return created, updated, deleted
}
