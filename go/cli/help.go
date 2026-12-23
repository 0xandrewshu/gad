package cli

import (
	"embed"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Help comes in levels, so an agent reads only as much as it needs:
//
//  1. gad, gad --help: the nouns, each with a description and its verbs (built here).
//  2. gad <noun> --help: one line per verb, with its arguments (help/nouns/<noun>.txt).
//  3. gad <noun> <verb> --help: everything about one command (help/commands/<noun>-<verb>.txt).
//
// and topics, the rules every command shares (help/topics/<topic>.txt). Usage errors print one
// line and the help to read next, never the whole help.
//
//go:embed help
var helpFiles embed.FS

// helpGroup is a heading of the top-level help and the nouns under it, in order.
type helpGroup struct {
	title string
	nouns []string
}

var helpGroups = []helpGroup{
	{"whole plans", []string{"plans", "requests", "sync", "changes", "workspaces", "machines", "runs", "inbox"}},
	{"parts of a plan", []string{"phases", "tasks", "log", "blockers", "links", "artifacts", "comments"}},
	{"gad itself", []string{"config", "db", "daemon", "skills"}},
}

// nounDescriptions is each noun's line in the top-level help.
var nounDescriptions = map[string]string{
	"plans":      "A plan as one document.",
	"skills":     "Agent skills.",
	"sync":       "Plan files to and from the DB.",
	"phases":     "Groups of tasks.",
	"tasks":      "Work items, to-dos.",
	"log":        "Work Log entries.",
	"blockers":   "What a task waits on.",
	"links":      "Origins, successors.",
	"artifacts":  "Files, web pages.",
	"comments":   "Talk on a blocker.",
	"changes":    "Every write, who.",
	"workspaces": "Where gad ran.",
	"machines":   "Computers gad ran on.",
	"runs":       "What agents began.",
	"inbox":      "Queued for you.",
	"requests":   "Close, merge, split.",
	"config":     "Settings.",
	"db":         "Migrate, back up.",
	"daemon":     "Runs gad serve.",
}

// helpTopics are the shared rules, in the order the top-level help lists them.
var helpTopics = []string{"refs", "json-input", "markdown", "bulk", "session", "concurrency", "exit-codes"}

// verbless are the commands that take no verb, each with a help/nouns file: not in commands.
var verbless = []string{"respond", "schema", "serve", "uninstall", "update", "version"}

// oldNouns still run, each with a warning naming its replacement, but the top-level help doesn't list them: they go in
// a later release. Their own help still works.
var oldNouns = map[string]bool{"notes": true}

// retiredCommands are registered only to name their replacement; help doesn't list them.
var retiredCommands = map[string]string{
	"plans apply": "sync push",
	"plans pull":  "sync pull",
}

// crudVerbs come first in a verb list, in this order; a noun's own verbs follow, sorted, unless
// ownVerbOrder gives their order.
var crudVerbs = []string{"list", "get", "create", "update", "delete"}

var ownVerbOrder = map[string][]string{"sync": {"push", "pull", "copy"}, "config": {"show", "init", "logs"}, "tasks": {"next", "start", "finish", "check", "move"}, "daemon": {"start", "restart", "stop", "status"}, "db": {"migrate", "backup", "backup-ls", "backup-restore", "copy-global", "set-config", "clear-repo"}}

// nounVerbs lists a noun's verbs for help: CRUD verbs first, then its own, without retired ones.
func nounVerbs(noun string) []string {
	var crud, own []string
	for _, v := range slices.Sorted(maps.Keys(commands[noun])) {
		if _, gone := retiredCommands[noun+" "+v]; gone {
			continue
		}
		if slices.Contains(crudVerbs, v) {
			continue
		}
		own = append(own, v)
	}
	for _, v := range crudVerbs {
		if _, ok := commands[noun][v]; ok {
			crud = append(crud, v)
		}
	}
	if order, ok := ownVerbOrder[noun]; ok {
		slices.SortStableFunc(own, func(a, b string) int {
			return slices.Index(order, a) - slices.Index(order, b)
		})
	}
	return append(crud, own...)
}

// helpNouns lists every noun in top-level order.
func helpNouns() []string {
	var out []string
	for _, g := range helpGroups {
		out = append(out, g.nouns...)
	}
	return out
}

// topHelp is level 1: the nouns by group, each with its description and verbs.
func topHelp() string {
	var b strings.Builder
	b.WriteString(`usage: gad <noun> <verb> [flags] [args]

most used:
  gad sync push plans/x.md   Save a plan
  gad tasks next <plan>      The next task
  gad tasks start <task>     Begin it
  gad tasks finish <task> --log "…"
`)
	for _, g := range helpGroups {
		fmt.Fprintf(&b, "\n%s:\n", g.title)
		for _, n := range g.nouns {
			fmt.Fprintf(&b, "  %-10s %s\n", n, nounDescriptions[n])
			fmt.Fprintf(&b, "  %-10s [Verbs: %s]\n", "", strings.Join(nounVerbs(n), " "))
		}
	}
	b.WriteString(`
other commands:
  serve      The web page.
  respond    Listen for replies.
  schema     Fields and types.
  version    Its version.
  update     Update gad.
  uninstall  Remove it.

more help:
  gad <noun> [<verb>] --help
`)
	fmt.Fprintf(&b, "  gad help <topic>: %s\n", strings.Join(helpTopics, ", "))
	return b.String()
}

// helpText reads one embedded help file; ok is false when there's none.
func helpText(path string) (string, bool) {
	b, err := helpFiles.ReadFile("help/" + path)
	return string(b), err == nil
}

func nounHelpPath(noun string) string          { return "nouns/" + noun + ".txt" }
func commandHelpPath(noun, verb string) string { return "commands/" + noun + "-" + verb + ".txt" }
func topicHelpPath(topic string) string        { return "topics/" + topic + ".txt" }

// printHelp writes help to stderr (stdout carries only JSON) and returns code.
func printHelp(env Env, text string, code int) int {
	fmt.Fprint(env.Stderr, text) //nolint:errcheck // stderr: nowhere left to report a failed write
	return code
}

// isHelpArg reports whether a is a request for help: -h, -help or --help (with or without =value).
func isHelpArg(a string) bool {
	name, _, _ := strings.Cut(a, "=")
	return name == "-h" || name == "-help" || name == "--help"
}

// wantsHelp reports whether args ask for help: a whole -h/--help argument before any "--". A
// "--help" inside a JSON argument is part of that argument, not a flag.
func wantsHelp(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		if isHelpArg(a) {
			return true
		}
	}
	return false
}

// runHelp is `gad help [<noun> [<verb>] | <topic>]`.
func runHelp(env Env, args []string) int {
	switch len(args) {
	case 0:
		return printHelp(env, topHelp(), ExitOK)
	case 1:
		if _, ok := commands[args[0]]; ok || slices.Contains(verbless, args[0]) {
			text, _ := helpText(nounHelpPath(args[0]))
			return printHelp(env, text, ExitOK)
		}
		if text, ok := helpText(topicHelpPath(args[0])); ok {
			return printHelp(env, text, ExitOK)
		}
	case 2:
		if text, ok := helpText(commandHelpPath(args[0], args[1])); ok {
			return printHelp(env, text, ExitOK)
		}
	}
	return usageError(env, "help: no help for %q (nouns: %s; topics: %s)", strings.Join(args, " "),
		strings.Join(helpNouns(), ", "), strings.Join(helpTopics, ", "))
}

// seeAlso names the help to read after a usage error in cmd ("", "tasks" or "tasks get").
func seeAlso(cmd string) string {
	if cmd == "" {
		return "gad --help"
	}
	return "gad " + cmd + " --help"
}
