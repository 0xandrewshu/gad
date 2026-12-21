package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// The artifacts commands list, add, change and remove a
// plan's files and web pages. They mirror the links commands, and are the only way to add one: gad
// stores where a file is, never what it says, and gives it its label.

// runListArtifacts prints a plan's artifacts, in label order.
func runListArtifacts(env Env, args []string) int {
	fs := newFlagSet(env, "gad artifacts list")
	dbPath := dbFlag(env, fs)
	kind := fs.String("kind", "", "only artifacts of this kind")
	task := fs.String("task", "", "only artifacts of the task with this ID")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return usageError(env, "artifacts list: want exactly one <plan-id>")
	}
	if *kind != "" && !plan.ArtifactKind(*kind).Valid() {
		return usageError(env, "artifacts list: %v", ops.BadKind(plan.ArtifactKinds, *kind))
	}
	if env.remoteFor(*dbPath) {
		return env.callServer(call{method: http.MethodGet, path: "/api/v1/plans/" + url.PathEscape(pos[0]) + "/artifacts", query: url.Values{"kind": {*kind}, "task": {*task}}})
	}
	out, code, ok := viewOp(env, *dbPath, "plan", pos[0], ops.ListArtifacts, ops.ArtifactsListInput{PlanID: pos[0], Kind: *kind, Task: *task})
	if !ok {
		return code
	}
	return output(env, func(w io.Writer) error { return plan.EncodeArtifacts(w, out, true) })
}

// runGetArtifact prints one artifact, or several as a list, in argument order.
func runGetArtifact(env Env, args []string) int {
	fs := newFlagSet(env, "gad artifacts get")
	dbPath := dbFlag(env, fs)
	withText := fs.Bool("text", false, "with the file's text and file_version, from the database, else from --dir")
	dir := fs.String("dir", "plans", "the plans directory")
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) < 1 {
		return usageError(env, "artifacts get: want one or more <artifact-id>")
	}
	if _, _, ok := requestArtifactRef(pos[0]); ok {
		return getRequestArtifact(env, *dbPath, pos, *withText)
	}
	in, err := idsInputFor(pos, "artifacts", "artifact")
	if err != nil {
		return fail(env, "%v", err)
	}
	if env.remoteFor(*dbPath) {
		if !*withText {
			return env.remoteGet("artifacts", pos)
		}
		out, code, ok := env.remoteArtifactTexts(pos, *dir)
		if !ok {
			return code
		}
		return output(env, func(w io.Writer) error { return ops.EncodeArtifactTexts(w, out, in.List, true) })
	}
	out, code, ok := viewOp(env, *dbPath, "artifact", pos[0], ops.GetArtifacts, ops.ArtifactsGetInput{IDs: pos, Text: *withText, Dir: *dir})
	if !ok {
		return code
	}
	return output(env, func(w io.Writer) error { return ops.EncodeArtifactTexts(w, out, in.List, *withText) })
}

const artifactDirUsage = "the plans directory, to check that a new target's file is there"

// runCreateArtifact adds one artifact, or every one in an {"artifacts": […]} body, and prints them.
func runCreateArtifact(env Env, args []string) int {
	fs := newFlagSet(env, "gad artifacts create")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	dir := fs.String("dir", "plans", artifactDirUsage)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if len(pos) > 1 {
		return usageError(env, "artifacts create: want at most one JSON object")
	}
	in, err := readItems(env, argAt(pos, 0), "artifacts", "artifact")
	if err != nil {
		return failInput(env, err, wantJSON)
	}
	if len(in.Items) > 0 {
		if _, ok := in.Items[0]["request_id"]; ok {
			return createRequestArtifacts(env, *dbPath, *dryRun, in)
		}
	}
	id := ""
	if len(in.Items) > 0 {
		id, _, _ = in.Items[0].Str("plan_id")
	}
	if env.remoteFor(*dbPath) {
		return env.remoteArtifactWrite(http.MethodPost, "", in, *dir, *dryRun)
	}
	return env.artifactBatch(*dbPath, *dryRun, "plan", id, "to see the result: gad artifacts list <plan-id>", in, *dir,
		func(b *ops.ArtifactBatch) ([]plan.StoredArtifact, error) { return ops.CreateArtifacts(b, *dryRun) })
}

// runUpdateArtifact changes the fields given for one artifact or a body of them.
func runUpdateArtifact(env Env, args []string) int {
	fs := newFlagSet(env, "gad artifacts update")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	dir := fs.String("dir", "plans", artifactDirUsage)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	in, id, code := updateArgs(env, pos, "artifacts", "artifact")
	if code != ExitOK {
		return code
	}
	if env.remoteFor(*dbPath) {
		return env.remoteArtifactWrite(http.MethodPatch, id, in, *dir, *dryRun)
	}
	return env.artifactBatch(*dbPath, *dryRun, "artifact", id, "to see the result: gad artifacts get "+id, in, *dir,
		func(b *ops.ArtifactBatch) ([]plan.StoredArtifact, error) { return ops.UpdateArtifacts(b, *dryRun) })
}

// runDeleteArtifact deletes artifacts and prints them as they were. The files themselves stay.
func runDeleteArtifact(env Env, args []string) int {
	fs := newFlagSet(env, "gad artifacts delete")
	dbPath := dbFlag(env, fs)
	dryRun := dryRunFlag(fs)
	pos, code, done := env.parseFlags(fs, args)
	if done {
		return code
	}
	if env.remoteFor(*dbPath) {
		return env.remoteDelete(pos, "artifacts", "artifact", *dryRun)
	}
	in, first, code := deleteArgs(env, pos, "artifacts", "artifact")
	if code != ExitOK {
		return code
	}
	return env.artifactBatch(*dbPath, *dryRun, "artifact", first, lostDeletes, in, "", ops.DeleteArtifacts)
}

// artifactBatch runs fn on an artifact batch of in, and prints the artifacts it returns. dir is the plans directory new
// targets are looked for in.
func (env Env) artifactBatch(dbPath string, dryRun bool, what, id, hint string, in ops.BulkInput, dir string,
	fn func(*ops.ArtifactBatch) ([]plan.StoredArtifact, error),
) int {
	return refsCommand(env, dbPath, dryRun, what, id, hint, func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
		warn := func(format string, a ...any) { warnf(env, format, a...) }
		out, err := fn(ops.NewArtifactBatch(ctx, tx, in, env.newID, warn, dir))
		if err != nil {
			return nil, err
		}
		return func(w io.Writer) error { return plan.EncodeArtifacts(w, out, in.List) }, nil
	})
}

// requestArtifactRef splits a request's artifact as people name it, "r16:note-1", into the request and the artifact.
func requestArtifactRef(ref string) (request, artifact string, ok bool) {
	request, artifact, ok = strings.Cut(ref, ":")
	if !ok || len(request) < 2 || request[0] != 'r' || strings.Trim(request[1:], "0123456789") != "" || artifact == "" {
		return "", "", false
	}
	return request, artifact, true
}

// getRequestArtifact prints one artifact of a request (r16:note-1), with its text when withText.
func getRequestArtifact(env Env, dbPath string, pos []string, withText bool) int {
	if len(pos) > 1 {
		return usageError(env, "artifacts get: one request's artifact at a time")
	}
	request, artifact, _ := requestArtifactRef(pos[0])
	st, code := openFor(env, dbPath, "request", request)
	if st == nil {
		return code
	}
	defer st.Close() //nolint:errcheck // read-only
	ctx := context.Background()
	var out struct {
		store.RequestArtifact
		Text *string `json:"text,omitempty"`
	}
	err := st.View(ctx, func(tx *store.Tx) (err error) {
		if out.RequestArtifact, err = tx.RequestArtifact(ctx, request, artifact); err != nil {
			return err
		}
		if withText {
			out.Text, err = tx.ArtifactText(ctx, out.ID)
		}
		return err
	})
	if err != nil {
		return fail(env, "%v", err)
	}
	return output(env, encodeIndented(map[string]any{"artifact": out}))
}

// createRequestArtifacts adds notes or links to a request: every item names it, with request_id ("16", "r16" or its
// ID). It prints the request, with its artifacts.
func createRequestArtifacts(env Env, dbPath string, dryRun bool, in ops.BulkInput) int {
	first, _, _ := in.Items[0].Str("request_id")
	return refsCommand(env, dbPath, dryRun, "request", first, "to see it: gad requests get "+first,
		func(ctx context.Context, tx *store.Tx) (func(io.Writer) error, error) {
			var r store.Request
			for i, obj := range in.Items {
				if err := obj.CheckKeys("request_id", "kind", "title", "target", "text"); err != nil {
					return nil, in.ItemErr(i, err)
				}
				ref, ok, err := obj.Str("request_id")
				if err != nil || !ok || ref == "" {
					return nil, in.ItemErr(i, errors.Join(err, errors.New("request_id is required in each, or in none")))
				}
				var a store.NewRequestArtifact
				kind, _, err := obj.Str("kind")
				if err != nil {
					return nil, in.ItemErr(i, err)
				}
				a.Kind = plan.ArtifactKind(kind)
				if a.Title, _, err = obj.Str("title"); err != nil {
					return nil, in.ItemErr(i, err)
				}
				if a.Target, _, err = obj.Str("target"); err != nil {
					return nil, in.ItemErr(i, err)
				}
				if a.Text, _, err = obj.Nullable("text"); err != nil {
					return nil, in.ItemErr(i, err)
				}
				made, err := tx.AddRequestArtifact(ctx, ref, a)
				if err != nil {
					return nil, in.ItemErr(i, err)
				}
				if r.ID != "" && made.RequestID != r.ID { // the output is the one request
					return nil, in.ItemErr(i, fmt.Errorf("request %s isn't request %s, which the first item names: one request at a time", ref, r.Slug))
				}
				if r, err = tx.Request(ctx, made.RequestID); err != nil {
					return nil, err
				}
			}
			return encodeIndented(map[string]any{"request": r}), nil
		})
}

// Through a server, the plans directory stays this machine's: the server
// reads no paths. The client reads an artifact's file where the database has no text of it, and checks a new target
// against its directory, before it sends the call.

// remoteArtifactTexts gets the artifacts with their texts from the server, and reads from dir the file of each that
// the database has no text of.
func (env Env) remoteArtifactTexts(refs []string, dir string) ([]ops.ArtifactText, int, bool) {
	got, code, ok := fetchServer[struct {
		Artifacts []ops.ArtifactText `json:"artifacts"`
		Artifact  *ops.ArtifactText  `json:"artifact"`
	}](env, call{method: http.MethodGet, path: "/api/v1/artifacts/" + joinRefs(refs), query: url.Values{"text": {"1"}}})
	if !ok {
		return nil, code, false
	}
	out := got.Artifacts
	if got.Artifact != nil {
		out = []ops.ArtifactText{*got.Artifact}
	}
	for i, a := range out {
		if a.Text != nil || plan.IsURL(a.Target) || dir == "" {
			continue
		}
		text, where, err := ops.ReadDirFile(dir, a.Target)
		if err != nil {
			return nil, fail(env, "%s: %v", a.Target, err), false
		}
		out[i].File, out[i].FileVersion = where, plan.FileVersion(text)
		if text != nil {
			t := string(text)
			out[i].Text = &t
		}
	}
	return out, ExitOK, true
}

// remoteArtifactWrite sends artifacts create (POST) or update (PATCH, id the one an update names before its input),
// after doing what needs this machine's plans directory: a new target is checked against it, and a text for a file
// the database has no text of is checked against the file there, then sent as written for the database's version.
func (env Env) remoteArtifactWrite(method, id string, in ops.BulkInput, dir string, dryRun bool) int {
	var stored []ops.ArtifactText // update: each item's artifact as it is, for its target and where its text is
	if method == http.MethodPatch {
		needed := slices.ContainsFunc(in.Items, func(obj ops.Object) bool {
			_, text := obj["text"]
			_, target := obj["target"]
			return text || target
		})
		if needed {
			// Each with its item's plan_id, as the server resolves it: note-1 in plan demo is demo:note-1.
			refs := slices.Clone(in.IDs)
			for i, ref := range refs {
				if p, ok, _ := in.Items[i].Str("plan_id"); ok && p != "" && !plan.ValidID(ref) && !strings.Contains(ref, ":") {
					refs[i] = p + ":" + ref
				}
			}
			var code int
			var ok bool
			if stored, code, ok = env.remoteArtifactTexts(refs, ""); !ok {
				return code
			}
		}
	}
	warn := func(format string, a ...any) { warnf(env, format, a...) }
	for i, obj := range in.Items {
		target, hasTarget, err := obj.Str("target")
		if err != nil {
			return fail(env, "%v", in.ItemErr(i, err))
		}
		var was *ops.ArtifactText
		if stored != nil {
			was = &stored[i]
			if !hasTarget {
				target = was.Target
			}
		}
		_, hasText := obj["text"]
		if !hasText {
			if hasTarget && (was == nil || target != was.Target) {
				if err := ops.CheckTargetFile(dir, target, warn); err != nil {
					return fail(env, "%v", in.ItemErr(i, err))
				}
			}
			continue
		}
		if was != nil && was.Text != nil || plan.IsURL(target) {
			continue // the database has its text, or it's a web page: the server checks it
		}
		// As the save checks it, once every item has run: the error names the file, not the item.
		now, _, err := ops.ReadDirFile(dir, target)
		if err != nil {
			return fail(env, "%s: %v", target, err)
		}
		if now == nil {
			continue
		}
		text, _, _ := obj.Str("text")
		base, err := ops.TextVersion(obj, method == http.MethodPatch) // an update's text needs a file_version, "" included
		if err != nil {
			return fail(env, "%v", in.ItemErr(i, err))
		}
		if err := ops.CheckFileVersion(target, now, []byte(text), base); err != nil {
			return fail(env, "%v", err)
		}
		obj["file_version"] = json.RawMessage(strconv.Quote(plan.FileVersion(nil)))
	}
	var body []byte
	var err error
	if in.Wrapped {
		body, err = json.Marshal(map[string][]ops.Object{"artifacts": in.Items})
	} else {
		body, err = json.Marshal(in.Items[0])
	}
	if err != nil {
		return fail(env, "%v", err)
	}
	c := call{method: method, path: "/api/v1/artifacts", body: body, dryRun: dryRun, hint: "to see the result: gad artifacts list <plan-id>"}
	if in.Name == "<argument>" {
		c.argument = true
	}
	if method == http.MethodPatch && !in.Wrapped {
		c.path += "/" + url.PathEscape(id)
		c.hint = "to see the result: gad artifacts get " + id
	}
	return env.callServer(c)
}
