package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"

	"gad/internal/ops"
	"gad/internal/plan"
	"gad/internal/store"
)

// The nouns whose five verbs take the same shapes (Note 1: blockers, notes, phases, links, comments): get, create, update and delete are the same for each; list is each
// noun's own.

// rowNoun is one such noun's operations. T is what a command prints: the rows, or for phases a phase list.
type rowNoun[T any] struct {
	noun, one string // "blockers", "blocker": the wrapper key and the name in errors
	table     string // what a reference to one names
	encode    func(w io.Writer, out T, list bool) error
	get       func(context.Context, *store.Tx, ops.Deps, ops.IDsGetInput) (T, error)
	// create, update and delete run on the parsed, resolved input.
	create, update, remove func(ctx context.Context, tx *store.Tx, r *http.Request, in ops.BulkInput) (T, error)
	// markdown, if set, is get with ?markdown=1; part, if set, is an update whose body is markdown: it saves the part,
	// writes what the command prints to out, and returns its stderr lines. id is the row the path names, or "".
	markdown func(context.Context, *store.Tx, ops.Deps, ops.IDsGetInput) ([]byte, error)
	part     func(ctx context.Context, tx *store.Tx, d ops.Deps, id string, body []byte, out *bytes.Buffer) ([]string, error)
	// getRoute, if set, answers GET /api/v1/<noun>/{ids} in place of get.
	getRoute http.HandlerFunc
	// listWith is a delete option that makes it print a list, even of one (phases' with_tasks, whose output may carry
	// tasks).
	listWith string
}

// routes adds GET /api/v1/<noun>/{ids}, POST /api/v1/<noun>, PATCH /api/v1/<noun>[/{id}] and
// DELETE /api/v1/<noun>[/{ids}], several references joined with commas.
func (n rowNoun[T]) routes(c Config, mux *http.ServeMux) {
	base := "/api/v1/" + n.noun
	mux.HandleFunc("GET "+base+"/{ids}", func(w http.ResponseWriter, r *http.Request) {
		if n.getRoute != nil {
			n.getRoute(w, r)
			return
		}
		refs := refList(r, "ids")
		in := func(lk *ops.Lookup) (ops.IDsGetInput, error) {
			ids, err := resolveAll(lk, n.table, refs)
			return ops.IDsGetInput{IDs: ids}, err
		}
		if n.markdown != nil && r.FormValue("markdown") == "1" {
			w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
			viewV1(c, w, r, in, n.markdown, func(w io.Writer, md []byte) error { _, err := w.Write(md); return err })
			return
		}
		viewV1(c, w, r, in, n.get, func(w io.Writer, out T) error { return n.encode(w, out, len(refs) > 1) })
	})
	mux.HandleFunc("POST "+base, func(w http.ResponseWriter, r *http.Request) {
		c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, lk *ops.Lookup, body []byte, out *bytes.Buffer) ([]string, error) {
			in, err := n.items(r, lk, body, "")
			if err != nil {
				return nil, err
			}
			return nil, n.run(ctx, tx, r, in, n.create, out)
		})
	})
	update := func(w http.ResponseWriter, r *http.Request) {
		c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, lk *ops.Lookup, body []byte, out *bytes.Buffer) ([]string, error) {
			var id string
			if ref := r.PathValue("id"); ref != "" {
				table := n.table
				if n.part != nil && isMarkdown(r) && table == "note" && !strings.Contains(ref, ":") && ops.IsRef("plan", ref) {
					table = "plan" // a section sent by its name goes to its plan: a note's ref has the plan before a colon
				}
				var err error
				if id, err = lk.Ref(table, ref); err != nil {
					return nil, err
				}
			}
			if n.part != nil && isMarkdown(r) {
				return n.part(ctx, tx, c.deps(), id, body, out)
			}
			in, err := n.items(r, lk, body, id)
			if err != nil {
				return nil, err
			}
			if _, err := ops.UpdateItems(&in, id, n.noun, n.one); err != nil {
				return nil, err
			}
			return nil, n.run(ctx, tx, r, in, n.update, out)
		})
	}
	mux.HandleFunc("PATCH "+base, update)
	mux.HandleFunc("PATCH "+base+"/{id}", update)
	remove := func(w http.ResponseWriter, r *http.Request) {
		c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, lk *ops.Lookup, body []byte, out *bytes.Buffer) ([]string, error) {
			var in ops.BulkInput
			if refs := refList(r, "ids"); refs != nil {
				ids, err := resolveAll(lk, n.table, refs)
				if err != nil {
					return nil, err
				}
				if in, err = ops.IDsInput(ids, n.noun, n.one); err != nil {
					return nil, err
				}
			} else {
				var err error
				if in, err = n.items(r, lk, body, ""); err != nil {
					return nil, err
				}
				if !in.Wrapped {
					return nil, ops.Usage(n.noun + " delete: want <" + n.one + "-id>…, or a body with a " + n.noun + " list on stdin")
				}
			}
			in.List = in.List || n.listWith != "" && r.FormValue(n.listWith) == "1"
			return nil, n.run(ctx, tx, r, in, n.remove, out)
		})
	}
	mux.HandleFunc(http.MethodDelete+" "+base, remove)
	mux.HandleFunc(http.MethodDelete+" "+base+"/{ids}", remove)
}

// items parses a body of the noun's items and resolves the references in them; item is the row an update names.
func (n rowNoun[T]) items(r *http.Request, lk *ops.Lookup, body []byte, item string) (ops.BulkInput, error) {
	in, err := ops.ParseItems(body, inputName(r), n.noun, n.one)
	if err != nil {
		return in, err
	}
	return in, ops.ResolveItems(&in, item, func() (*ops.Lookup, error) { return lk, nil })
}

// run runs op on in and writes the rows it returns as the command prints them.
func (n rowNoun[T]) run(ctx context.Context, tx *store.Tx, r *http.Request, in ops.BulkInput,
	op func(context.Context, *store.Tx, *http.Request, ops.BulkInput) (T, error), out *bytes.Buffer,
) error {
	res, err := op(ctx, tx, r, in)
	if err != nil {
		return err
	}
	return n.encode(out, res, in.List)
}

// person reports whether the call says the user runs it, not an agent (GAD_SESSION=human).
func person(r *http.Request) bool {
	where, _ := WhereOf(r)
	return where.Session == "human"
}

// blockersNoun is the blockers' operations.
var blockersNoun = rowNoun[[]plan.StoredBlocker]{
	noun: "blockers", one: "blocker", table: "blocker", encode: plan.EncodeBlockers, get: ops.GetBlockers,
	create: func(ctx context.Context, tx *store.Tx, r *http.Request, in ops.BulkInput) ([]plan.StoredBlocker, error) {
		if len(in.Items) > 0 {
			if _, ok := in.Items[0]["request_id"]; ok {
				return nil, errNotServed("blockers create on a request")
			}
		}
		return ops.CreateBlockers(ops.NewBlockerBatch(ctx, tx, in, plan.NewID, person(r)))
	},
	update: func(ctx context.Context, tx *store.Tx, r *http.Request, in ops.BulkInput) ([]plan.StoredBlocker, error) {
		return ops.UpdateBlockers(ops.NewBlockerBatch(ctx, tx, in, plan.NewID, person(r)))
	},
	remove: func(ctx context.Context, tx *store.Tx, r *http.Request, in ops.BulkInput) ([]plan.StoredBlocker, error) {
		return ops.DeleteBlockers(ops.NewBlockerBatch(ctx, tx, in, plan.NewID, person(r)))
	},
}

// commentsNoun is the comments' operations. Who posts a comment is who the call says runs it.
var commentsNoun = rowNoun[[]plan.Comment]{
	noun: "comments", one: "comment", table: "comment", encode: plan.EncodeComments, get: ops.GetComments,
	create: func(ctx context.Context, tx *store.Tx, r *http.Request, in ops.BulkInput) ([]plan.Comment, error) {
		where, _ := WhereOf(r)
		by := ops.Poster{Actor: where.Actor, Agent: where.Agent, Session: where.Session, Host: where.Host, Cwd: where.Cwd, Repo: where.Repo}
		return ops.CreateComments(ctx, tx, in, by)
	},
	update: func(ctx context.Context, tx *store.Tx, _ *http.Request, in ops.BulkInput) ([]plan.Comment, error) {
		return ops.UpdateComments(ctx, tx, in)
	},
	remove: func(ctx context.Context, tx *store.Tx, _ *http.Request, in ops.BulkInput) ([]plan.Comment, error) {
		return ops.DeleteComments(ctx, tx, in)
	},
}

// notesNoun is the notes' operations; a note or a section also goes as markdown.
var notesNoun = rowNoun[[]plan.StoredNote]{
	noun: "notes", one: "note", table: "note", encode: ops.EncodeNotes, get: ops.GetNotes, markdown: ops.NotesMarkdown,
	create: func(ctx context.Context, tx *store.Tx, _ *http.Request, in ops.BulkInput) ([]plan.StoredNote, error) {
		return ops.CreateNotes(ops.NewNoteBatch(ctx, tx, in, plan.NewID))
	},
	update: func(ctx context.Context, tx *store.Tx, _ *http.Request, in ops.BulkInput) ([]plan.StoredNote, error) {
		return ops.UpdateNotes(ops.NewNoteBatch(ctx, tx, in, plan.NewID))
	},
	remove: func(ctx context.Context, tx *store.Tx, _ *http.Request, in ops.BulkInput) ([]plan.StoredNote, error) {
		return ops.DeleteNotes(ops.NewNoteBatch(ctx, tx, in, plan.NewID))
	},
	part: func(ctx context.Context, tx *store.Tx, d ops.Deps, id string, body []byte, out *bytes.Buffer) ([]string, error) {
		return saveNotePart(ctx, tx, d, id, body, false, out)
	},
}

// saveNotePart saves a markdown note or section (with add, text for the end of a section of plan id), and writes the
// notes it changed to out, as gad notes update and gad notes create <plan> do.
func saveNotePart(ctx context.Context, tx *store.Tx, d ops.Deps, id string, body []byte, add bool, out *bytes.Buffer) ([]string, error) {
	in, err := ops.ParseNotePart(body, id, "<stdin>", add)
	if err != nil {
		return nil, err
	}
	res, err := ops.SaveNotePart(ctx, tx, d, in, "<stdin>", plan.NewID)
	if err != nil {
		return nil, err
	}
	return []string{res.Summary}, ops.EncodeNotes(out, res.Notes, true)
}

// phasesNoun is the phases' operations. ?with_tasks=1 is phases delete --force: a phase's tasks go with it.
var phasesNoun = rowNoun[plan.PhaseList]{
	noun: "phases", one: "phase", table: "phase", encode: ops.EncodePhases, get: ops.GetPhases, listWith: "with_tasks",
	create: func(ctx context.Context, tx *store.Tx, _ *http.Request, in ops.BulkInput) (plan.PhaseList, error) {
		return ops.CreatePhases(ops.NewPhaseBatch(ctx, tx, in, plan.NewID))
	},
	update: func(ctx context.Context, tx *store.Tx, _ *http.Request, in ops.BulkInput) (plan.PhaseList, error) {
		return ops.UpdatePhases(ops.NewPhaseBatch(ctx, tx, in, plan.NewID))
	},
	remove: func(ctx context.Context, tx *store.Tx, r *http.Request, in ops.BulkInput) (plan.PhaseList, error) {
		return ops.DeletePhases(ops.NewPhaseBatch(ctx, tx, in, plan.NewID), r.FormValue("with_tasks") == "1")
	},
}

// linksNoun is the links' operations.
var linksNoun = rowNoun[[]plan.StoredLink]{
	noun: "links", one: "link", table: "link", encode: plan.EncodeLinks, get: ops.GetLinks,
	create: func(ctx context.Context, tx *store.Tx, _ *http.Request, in ops.BulkInput) ([]plan.StoredLink, error) {
		return ops.CreateLinks(ops.NewLinkBatch(ctx, tx, in, plan.NewID))
	},
	update: func(ctx context.Context, tx *store.Tx, _ *http.Request, in ops.BulkInput) ([]plan.StoredLink, error) {
		return ops.UpdateLinks(ops.NewLinkBatch(ctx, tx, in, plan.NewID))
	},
	remove: func(ctx context.Context, tx *store.Tx, _ *http.Request, in ops.BulkInput) ([]plan.StoredLink, error) {
		return ops.DeleteLinks(ops.NewLinkBatch(ctx, tx, in, plan.NewID))
	},
}

// artifactsNoun is the artifacts' operations. A server reads no paths: its batch looks for targets in no directory,
// and a file's text is the database's only (the client reads its own plans directory for the rest).
func (c Config) artifactsNoun() rowNoun[[]plan.StoredArtifact] {
	batch := func(ctx context.Context, tx *store.Tx, in ops.BulkInput) *ops.ArtifactBatch {
		return ops.NewArtifactBatch(ctx, tx, in, plan.NewID, func(string, ...any) {}, "")
	}
	return rowNoun[[]plan.StoredArtifact]{
		noun: "artifacts", one: "artifact", table: "artifact", encode: plan.EncodeArtifacts,
		create: func(ctx context.Context, tx *store.Tx, r *http.Request, in ops.BulkInput) ([]plan.StoredArtifact, error) {
			if len(in.Items) > 0 {
				if _, ok := in.Items[0]["request_id"]; ok {
					return nil, errNotServed("artifacts create on a request")
				}
			}
			return ops.CreateArtifacts(batch(ctx, tx, in), r.FormValue("dry_run") == "1")
		},
		update: func(ctx context.Context, tx *store.Tx, r *http.Request, in ops.BulkInput) ([]plan.StoredArtifact, error) {
			return ops.UpdateArtifacts(batch(ctx, tx, in), r.FormValue("dry_run") == "1")
		},
		remove: func(ctx context.Context, tx *store.Tx, _ *http.Request, in ops.BulkInput) ([]plan.StoredArtifact, error) {
			return ops.DeleteArtifacts(batch(ctx, tx, in))
		},
		// GET /api/v1/artifacts/{ids}?text=1: gad artifacts get, with --text.
		getRoute: func(w http.ResponseWriter, r *http.Request) {
			refs := refList(r, "ids")
			text := r.FormValue("text") == "1"
			viewV1(c, w, r, func(lk *ops.Lookup) (ops.ArtifactsGetInput, error) {
				ids, err := resolveAll(lk, "artifact", refs)
				return ops.ArtifactsGetInput{IDs: ids, Text: text}, err
			}, ops.GetArtifacts, func(w io.Writer, as []ops.ArtifactText) error {
				return ops.EncodeArtifactTexts(w, as, len(refs) > 1, text)
			})
		},
	}
}

// v1RefRoutes adds the blockers, comments, notes, phases, links and artifacts endpoints to mux.
func (c Config) v1RefRoutes(mux *http.ServeMux) {
	c.artifactsNoun().routes(c, mux)
	mux.HandleFunc("GET /api/v1/plans/{plan}/artifacts", func(w http.ResponseWriter, r *http.Request) {
		viewV1(c, w, r, func(lk *ops.Lookup) (in ops.ArtifactsListInput, err error) {
			if in.PlanID, err = lk.Ref("plan", r.PathValue("plan")); err != nil {
				return in, err
			}
			in.Kind = r.FormValue("kind")
			if task := r.FormValue("task"); task != "" {
				in.Task, err = lk.FlagRef("task", "task", task, in.PlanID)
			}
			return in, err
		}, ops.ListArtifacts, func(w io.Writer, as []plan.StoredArtifact) error { return plan.EncodeArtifacts(w, as, true) })
	})
	blockersNoun.routes(c, mux)
	commentsNoun.routes(c, mux)
	notesNoun.routes(c, mux)
	phasesNoun.routes(c, mux)
	linksNoun.routes(c, mux)
	mux.HandleFunc("GET /api/v1/plans/{plan}/notes", func(w http.ResponseWriter, r *http.Request) {
		viewV1(c, w, r, func(lk *ops.Lookup) (in ops.NotesListInput, err error) {
			if in.PlanID, err = lk.Ref("plan", r.PathValue("plan")); err != nil {
				return in, err
			}
			in.Kind = r.FormValue("kind")
			if task := r.FormValue("task"); task != "" {
				in.Task, err = lk.FlagRef("task", "task", task, in.PlanID)
			}
			return in, err
		}, ops.ListNotes, func(w io.Writer, rows []plan.StoredNote) error {
			return plan.EncodeNoteList(w, plan.NoteList{Notes: rows})
		})
	})
	// POST /api/v1/plans/{plan}/notes, with markdown: gad notes create <plan>, text for the end of a section.
	mux.HandleFunc("POST /api/v1/plans/{plan}/notes", func(w http.ResponseWriter, r *http.Request) {
		c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, lk *ops.Lookup, body []byte, out *bytes.Buffer) ([]string, error) {
			id, err := lk.Ref("plan", r.PathValue("plan"))
			if err != nil {
				return nil, err
			}
			return saveNotePart(ctx, tx, c.deps(), id, body, true, out)
		})
	})
	// POST /api/v1/plans/{plan}/log, with {"task", "title", "body"}: gad log create <plan>, a Work Log entry.
	mux.HandleFunc("POST /api/v1/plans/{plan}/log", func(w http.ResponseWriter, r *http.Request) {
		c.writeV1(w, r, func(ctx context.Context, tx *store.Tx, lk *ops.Lookup, body []byte, out *bytes.Buffer) ([]string, error) {
			in, err := ops.LogItem(r.PathValue("plan"), body, inputName(r))
			if err != nil {
				return nil, err
			}
			if err := ops.ResolveItems(&in, "", func() (*ops.Lookup, error) { return lk, nil }); err != nil {
				return nil, err
			}
			notes, err := ops.CreateNotes(ops.NewNoteBatch(ctx, tx, in, plan.NewID))
			if err != nil {
				return nil, err
			}
			return nil, ops.EncodeNotes(out, notes, false)
		})
	})
	mux.HandleFunc("GET /api/v1/plans/{plan}/phases", func(w http.ResponseWriter, r *http.Request) {
		viewV1(c, w, r, func(lk *ops.Lookup) (ops.PlanGetInput, error) {
			id, err := lk.Ref("plan", r.PathValue("plan"))
			return ops.PlanGetInput{ID: id}, err
		}, ops.ListPhases, func(w io.Writer, l plan.PhaseList) error { return plan.EncodePhaseList(w, l) })
	})
	mux.HandleFunc("GET /api/v1/plans/{plan}/links", func(w http.ResponseWriter, r *http.Request) {
		viewV1(c, w, r, func(lk *ops.Lookup) (in ops.LinksListInput, err error) {
			if in.PlanID, err = lk.Ref("plan", r.PathValue("plan")); err != nil {
				return in, err
			}
			in.Kind = r.FormValue("kind")
			if task := r.FormValue("task"); task != "" {
				in.Task, err = lk.FlagRef("task", "task", task, in.PlanID) // a bare number is in the plan, as locally
			}
			return in, err
		}, ops.ListLinks, func(w io.Writer, rows []plan.StoredLink) error { return plan.EncodeLinks(w, rows, true) })
	})
	mux.HandleFunc("GET /api/v1/blockers", c.v1ListBlockers)
	mux.HandleFunc("GET /api/v1/plans/{plan}/blockers", c.v1ListBlockers)
	mux.HandleFunc("GET /api/v1/plans/{plan}/comments", func(w http.ResponseWriter, r *http.Request) {
		viewV1(c, w, r, func(lk *ops.Lookup) (ops.PlanGetInput, error) {
			id, err := lk.Ref("plan", r.PathValue("plan"))
			return ops.PlanGetInput{ID: id}, err
		}, ops.ListComments, func(w io.Writer, rows []plan.Comment) error { return plan.EncodeComments(w, rows, true) })
	})
	mux.HandleFunc("GET /api/v1/blockers/{blocker}/comments", func(w http.ResponseWriter, r *http.Request) {
		viewV1(c, w, r, func(*ops.Lookup) (ops.BlockerCommentsInput, error) {
			return ops.BlockerCommentsInput{Ref: r.PathValue("blocker")}, nil
		}, ops.ListBlockerComments, func(w io.Writer, rows []plan.Comment) error { return plan.EncodeComments(w, rows, true) })
	})
}

// GET /api/v1/plans/{plan}/blockers, or /api/v1/blockers across plans with repo: gad blockers list, with kind, open
// and task.
func (c Config) v1ListBlockers(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeValue(w, http.StatusBadRequest, V1Error{Error: err.Error(), Exit: 2})
		return
	}
	viewV1(c, w, r, func(lk *ops.Lookup) (ops.BlockersListInput, error) {
		in := ops.BlockersListInput{Kind: r.Form.Get("kind"), Open: r.Form.Get("open") == "1", Repos: r.Form["repo"]}
		var err error
		if ref := r.PathValue("plan"); ref != "" {
			if in.PlanID, err = lk.Ref("plan", ref); err != nil {
				return in, err
			}
		}
		if task := r.Form.Get("task"); task != "" {
			in.Task, err = lk.FlagRef("task", "task", task, in.PlanID)
		}
		return in, err
	}, ops.ListBlockers, func(w io.Writer, rows []plan.StoredBlocker) error { return plan.EncodeBlockers(w, rows, true) })
}

// errNotServed is the error for what a server doesn't do yet (Note 1's "later").
func errNotServed(what string) error {
	return errors.New(what + " isn't available through a server yet; run it on the server's machine")
}
