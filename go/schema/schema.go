// Package schema embeds the JSON Schema for the plan document, the contract shared by the CLI and
// the web app.
package schema

import (
	"bytes"
	_ "embed"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

// PlanV1 is schema/plan.v1.json.
//
//go:embed plan.v1.json
var PlanV1 []byte

// PlansV1 is schema/plans.v1.json, the output of `gad plans list`. It refers to PlanV1's plan
// definition.
//
//go:embed plans.v1.json
var PlansV1 []byte

// TaskV1 is schema/task.v1.json, the output of `gad tasks get`, `create` and `update`.
//
//go:embed task.v1.json
var TaskV1 []byte

// TasksV1 is schema/tasks.v1.json, the output of `gad tasks list`.
//
//go:embed tasks.v1.json
var TasksV1 []byte

// TasksCreateV1, TasksUpdateV1 and TasksDeleteV1 are the bulk input bodies of `gad tasks create`,
// `update` and `delete`: a {"tasks": […]} wrapper whose items are
// $defs/item. A single-object input is validated against that item definition.
//
//go:embed tasks-create.v1.json
var TasksCreateV1 []byte

//go:embed tasks-update.v1.json
var TasksUpdateV1 []byte

//go:embed tasks-delete.v1.json
var TasksDeleteV1 []byte

// PlansValidateV1 is schema/plans-validate.v1.json, the output of `gad plans validate`.
//
//go:embed plans-validate.v1.json
var PlansValidateV1 []byte

// PlanFilesV1 is schema/plan-files.v1.json, the output of `gad sync pull` and `push`.
//
//go:embed plan-files.v1.json
var PlanFilesV1 []byte

// PlanFilesAllV1 is schema/plan-files-all.v1.json, the output of `gad sync pull --all` and `push --all`.
//
//go:embed plan-files-all.v1.json
var PlanFilesAllV1 []byte

// ChangesV1 is schema/changes.v1.json, the output of `gad changes list`.
//
//go:embed changes.v1.json
var ChangesV1 []byte

// PhaseV1 and PhasesV1 are the outputs of `gad phases get` (one phase) and `gad phases list` (and
// the bulk phases commands); PhasesCreateV1, PhasesUpdateV1 and PhasesDeleteV1 are the bulk input
// bodies, like the tasks ones.
//
//go:embed phase.v1.json
var PhaseV1 []byte

//go:embed phases.v1.json
var PhasesV1 []byte

//go:embed phases-create.v1.json
var PhasesCreateV1 []byte

//go:embed phases-update.v1.json
var PhasesUpdateV1 []byte

//go:embed phases-delete.v1.json
var PhasesDeleteV1 []byte

// NoteV1 and NotesV1 are the outputs of `gad notes get` (one note) and `gad notes list` (and the
// bulk notes commands); NotesCreateV1, NotesUpdateV1 and NotesDeleteV1 are the bulk input
// bodies, like the tasks ones.
//
//go:embed note.v1.json
var NoteV1 []byte

//go:embed notes.v1.json
var NotesV1 []byte

//go:embed notes-create.v1.json
var NotesCreateV1 []byte

//go:embed notes-update.v1.json
var NotesUpdateV1 []byte

//go:embed notes-delete.v1.json
var NotesDeleteV1 []byte

// BlockerV1 and BlockersV1 are the outputs of `gad blockers get` and `gad blockers list` (and the bulk blockers
// commands); BlockersCreateV1, BlockersUpdateV1 and BlockersDeleteV1 are the bulk input bodies.
//
//go:embed blocker.v1.json
var BlockerV1 []byte

//go:embed blockers.v1.json
var BlockersV1 []byte

//go:embed blockers-create.v1.json
var BlockersCreateV1 []byte

//go:embed blockers-update.v1.json
var BlockersUpdateV1 []byte

//go:embed blockers-delete.v1.json
var BlockersDeleteV1 []byte

// LinkV1 and LinksV1 are the outputs of `gad links get` and `gad links list` (and the bulk links
// commands); LinksCreateV1, LinksUpdateV1 and LinksDeleteV1 are the bulk input bodies.
//
//go:embed link.v1.json
var LinkV1 []byte

//go:embed links.v1.json
var LinksV1 []byte

//go:embed links-create.v1.json
var LinksCreateV1 []byte

//go:embed links-update.v1.json
var LinksUpdateV1 []byte

//go:embed links-delete.v1.json
var LinksDeleteV1 []byte

// ArtifactV1 and ArtifactsV1 are the outputs of `gad artifacts get` and `gad artifacts list` (and
// the bulk artifacts commands); ArtifactsCreateV1, ArtifactsUpdateV1 and ArtifactsDeleteV1 are the
// bulk input bodies.
//
//go:embed artifact.v1.json
var ArtifactV1 []byte

//go:embed artifacts.v1.json
var ArtifactsV1 []byte

//go:embed artifacts-create.v1.json
var ArtifactsCreateV1 []byte

//go:embed artifacts-update.v1.json
var ArtifactsUpdateV1 []byte

//go:embed artifacts-delete.v1.json
var ArtifactsDeleteV1 []byte

// CommentV1 and CommentsV1 are the outputs of `gad comments get` and `gad comments list` (and the bulk
// comments commands); CommentsCreateV1, CommentsUpdateV1 and CommentsDeleteV1 are the bulk input bodies.
// A comment isn't part of a plan document, so its definition is in CommentV1.
//
//go:embed comment.v1.json
var CommentV1 []byte

//go:embed comments.v1.json
var CommentsV1 []byte

//go:embed comments-create.v1.json
var CommentsCreateV1 []byte

//go:embed comments-update.v1.json
var CommentsUpdateV1 []byte

//go:embed comments-delete.v1.json
var CommentsDeleteV1 []byte

// TasksMoveV1 is the body of `gad tasks move` with several tasks; a single object is its
// $defs/item, less the required id.
//
//go:embed tasks-move.v1.json
var TasksMoveV1 []byte

// PlansFilesV1 is the output of `gad plans files <plan-id>`; PlansFilesAllV1, with no plan ID.
//
//go:embed plans-files.v1.json
var PlansFilesV1 []byte

//go:embed plans-files-all.v1.json
var PlansFilesAllV1 []byte

// NextV1 is the output of `gad tasks next`; NextAllV1, of `gad tasks next` with no plan ID.
//
//go:embed next.v1.json
var NextV1 []byte

//go:embed next-all.v1.json
var NextAllV1 []byte

// Base is the URL the schemas' $id and relative $refs resolve against.
const Base = "https://gad.local/schema/"

// Compile compiles one of the embedded schemas by file name ("plan.v1.json", "plans.v1.json",
// "task.v1.json", "tasks.v1.json", "tasks-create.v1.json", …), optionally with a "#/$defs/…"
// fragment, with every embedded schema registered so cross-file $refs
// resolve.
func Compile(name string) (*jsonschema.Schema, error) {
	c := jsonschema.NewCompiler()
	for file, data := range map[string][]byte{
		"plan.v1.json": PlanV1, "plans.v1.json": PlansV1, "task.v1.json": TaskV1, "tasks.v1.json": TasksV1,
		"tasks-create.v1.json": TasksCreateV1, "tasks-update.v1.json": TasksUpdateV1, "tasks-delete.v1.json": TasksDeleteV1,
		"tasks-move.v1.json": TasksMoveV1, "plans-files.v1.json": PlansFilesV1, "plans-files-all.v1.json": PlansFilesAllV1,
		"plan-files.v1.json": PlanFilesV1, "plan-files-all.v1.json": PlanFilesAllV1, "changes.v1.json": ChangesV1, "plans-validate.v1.json": PlansValidateV1,
		"phase.v1.json": PhaseV1, "phases.v1.json": PhasesV1, "phases-create.v1.json": PhasesCreateV1,
		"phases-update.v1.json": PhasesUpdateV1, "phases-delete.v1.json": PhasesDeleteV1,
		"note.v1.json": NoteV1, "notes.v1.json": NotesV1, "notes-create.v1.json": NotesCreateV1,
		"notes-update.v1.json": NotesUpdateV1, "notes-delete.v1.json": NotesDeleteV1,
		"blocker.v1.json": BlockerV1, "blockers.v1.json": BlockersV1, "blockers-create.v1.json": BlockersCreateV1,
		"blockers-update.v1.json": BlockersUpdateV1, "blockers-delete.v1.json": BlockersDeleteV1,
		"link.v1.json": LinkV1, "links.v1.json": LinksV1, "links-create.v1.json": LinksCreateV1,
		"links-update.v1.json": LinksUpdateV1, "links-delete.v1.json": LinksDeleteV1,
		"artifact.v1.json": ArtifactV1, "artifacts.v1.json": ArtifactsV1, "artifacts-create.v1.json": ArtifactsCreateV1,
		"artifacts-update.v1.json": ArtifactsUpdateV1, "artifacts-delete.v1.json": ArtifactsDeleteV1,
		"comment.v1.json": CommentV1, "comments.v1.json": CommentsV1, "comments-create.v1.json": CommentsCreateV1,
		"comments-update.v1.json": CommentsUpdateV1, "comments-delete.v1.json": CommentsDeleteV1,
		"next.v1.json": NextV1, "next-all.v1.json": NextAllV1,
	} {
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		if err := c.AddResource(Base+file, doc); err != nil {
			return nil, err
		}
	}
	return c.Compile(Base + name)
}
