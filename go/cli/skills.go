package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"

	"gad/internal/skills"
)

// skillsInstall is what `gad skills install` prints.
type skillsInstall struct {
	Dir    string         `json:"dir"`
	Skills []skillOutcome `json:"skills"`
	DryRun bool           `json:"dry_run"`
}

// skillsCheck is what `gad skills install --check` prints: each of gad's skills and its state there, missing, differs
// or up_to_date. pending is whether any isn't up to date, as gad db migrate --check says whether it has work to do.
type skillsCheck struct {
	Dir     string       `json:"dir"`
	Skills  []skillState `json:"skills"`
	Pending bool         `json:"pending"`
}

// skillState is one skill's state for --check.
type skillState struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

// skillOutcome is what became of one skill: installed (it wasn't there), unchanged (it was, the same), replaced
// (it differed, and --replace was given) or skipped (it differs, and was left as it is).
type skillOutcome struct {
	Name    string `json:"name"`
	Outcome string `json:"outcome"`
}

// runSkillsInstall is `gad skills install`: it writes the skills this gad was built with into Claude Code's skills
// folder, ~/.claude/skills (--scope global, the default), or with --scope repo the git repo's .claude/skills. A skill folder that differs from gad's
// is left alone unless --replace is given. It writes into a folder of the user's own, so it only says what it would
// do unless given --yes: unlike other writes, a preview is the default, and --dry-run is accepted as that default.
func runSkillsInstall(env Env, args []string) int {
	flags := newFlagSet(env, "gad skills install")
	dbFlag(env, flags) // accepted, like every command, and ignored: this one never opens the database
	scope := flags.String("scope", "global", "global writes ~/.claude/skills, repo the git repo's .claude/skills")
	project := flags.Bool("project", false, "the old name of --scope repo, for one release")
	replace := flags.Bool("replace", false, "replace the skill folders that differ from gad's")
	yes := flags.Bool("yes", false, "write the skills; without it, only say what it would write")
	dryRun := flags.Bool("dry-run", false, "only say what it would write (the default; wins over --yes)")
	check := flags.Bool("check", false, "only say whether the installed skills are up to date; write nothing")
	asJSON := jsonFlag(flags)
	pos, code, done := parseFlags(flags, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		return usageError(env, "skills install: takes no arguments")
	}
	if *check && (*yes || *replace) {
		return usageError(env, "skills install: --check writes nothing, so it takes no --yes or --replace")
	}
	if *scope != "global" && *scope != "repo" {
		return usageError(env, "skills install: --scope is global or repo, not %q", *scope)
	}
	if *project {
		if flagSet(flags, "scope") && *scope != "repo" {
			return usageError(env, "skills install: --project is --scope repo, and --scope says %s", *scope)
		}
		fmt.Fprintln(env.Stderr, "gad: warning: --project is now --scope repo, and goes in a later release") //nolint:errcheck // stderr: nowhere left to report a failed write
		*scope = "repo"
	}

	var dir string
	if *scope == "repo" {
		cwd, err := env.Getwd()
		if err != nil {
			return fail(env, "skills install: %v", err)
		}
		root := gitRoot(cwd)
		if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
			return fail(env, "skills install: --scope repo needs a git repo, and %s isn't in one", cwd)
		}
		dir = filepath.Join(root, ".claude", "skills")
	} else {
		home := env.Getenv("HOME")
		if home == "" {
			var err error
			if home, err = os.UserHomeDir(); err != nil {
				return fail(env, "skills install: no home folder: %v", err)
			}
		}
		dir = filepath.Join(home, ".claude", "skills")
	}

	src := skills.FS()
	names, err := skillNames(src)
	if err != nil {
		return fail(env, "skills install: %v", err)
	}
	again := "gad skills install"
	if *scope == "repo" {
		again += " --scope repo"
	}
	if *check {
		return checkSkills(env, src, names, dir, again, *asJSON)
	}
	preview := *dryRun || !*yes
	out := skillsInstall{Dir: dir, Skills: []skillOutcome{}, DryRun: preview}
	wrote := false
	for _, name := range names {
		target := filepath.Join(dir, name)
		same, there, err := sameSkill(src, name, target)
		if err != nil {
			return fail(env, "skills install: %s: %v", target, err)
		}
		outcome := "installed"
		switch {
		case same:
			outcome = "unchanged"
		case there && !*replace:
			outcome = "skipped"
		case there:
			outcome = "replaced"
		}
		if !preview && (outcome == "installed" || outcome == "replaced") {
			switch err := writeSkill(src, name, dir, outcome == "replaced"); {
			case errors.Is(err, errSkillThere):
				outcome = "skipped" // it appeared since sameSkill looked
			case err != nil:
				return fail(env, "skills install: %s: %v", target, err)
			default:
				wrote = true
			}
		}
		out.Skills = append(out.Skills, skillOutcome{Name: name, Outcome: outcome})
	}
	write := again
	if *replace {
		write += " --replace"
	}
	write += " --yes"
	if preview {
		fmt.Fprintln(env.Stderr, "dry run: nothing written") //nolint:errcheck // stderr: nowhere left to report a failed write
	}
	buf, err := encoded(presented(*asJSON, out, func(w io.Writer, r skillsInstall) error {
		return writeSkillsInstall(w, r, again, write)
	}))
	if err != nil {
		return fail(env, "skills install: %v", err)
	}
	return writeSaved(env, buf, wrote, "see what's there with: "+again)
}

// checkSkills is --check: it compares each skill with its folder in dir, and writes nothing. It exits 0 either way,
// with the state in the output, as gad db migrate --check does.
func checkSkills(env Env, src fs.FS, names []string, dir, again string, asJSON bool) int {
	out := skillsCheck{Dir: dir, Skills: []skillState{}}
	for _, name := range names {
		target := filepath.Join(dir, name)
		same, there, err := sameSkill(src, name, target)
		if err != nil {
			return fail(env, "skills install: %s: %v", target, err)
		}
		state := "up_to_date"
		switch {
		case !there:
			state = "missing"
		case !same:
			state = "differs"
		}
		out.Pending = out.Pending || state != "up_to_date"
		out.Skills = append(out.Skills, skillState{Name: name, State: state})
	}
	buf, err := encoded(presented(asJSON, out, func(w io.Writer, r skillsCheck) error { return writeSkillsCheck(w, r, again) }))
	if err != nil {
		return fail(env, "skills install: %v", err)
	}
	return writeSaved(env, buf, false, "")
}

// writeSkillsCheck prints r; again is the command that installs the skills, without --replace or --yes.
func writeSkillsCheck(w io.Writer, r skillsCheck, again string) error {
	lines := []string{"Skills in " + r.Dir + ", against this gad's:"}
	missing, differs := 0, 0
	for _, s := range r.Skills {
		lines = append(lines, fmt.Sprintf("  %-10s %s", s.State, s.Name))
		switch s.State {
		case "missing":
			missing++
		case "differs":
			differs++
		}
	}
	switch {
	case !r.Pending:
		lines = append(lines, "All up to date.")
	case differs == 0:
		lines = append(lines, fmt.Sprintf("%d missing. To install them: %s --yes", missing, again))
	default:
		lines = append(lines, fmt.Sprintf("%d missing, %d differ, by your changes or another version's. To install the "+
			"missing ones: %s --yes. To replace the others too, your changes with them: %s --replace --yes",
			missing, differs, again, again))
	}
	return writeLines(w, lines)
}

// writeSkillsInstall prints r. again is the command that made it, without --replace, --yes or --dry-run; write is
// the one that writes what a preview showed.
func writeSkillsInstall(w io.Writer, r skillsInstall, again, write string) error {
	lines := []string{"Skills in " + r.Dir + ":"}
	if r.DryRun {
		lines[0] = "Skills in " + r.Dir + ", as they would be:"
	}
	skipped, writes := 0, 0
	for _, s := range r.Skills {
		lines = append(lines, fmt.Sprintf("  %-10s %s", s.Outcome, s.Name))
		switch s.Outcome {
		case "skipped":
			skipped++
		case "installed", "replaced":
			writes++
		}
	}
	if skipped > 0 {
		lines = append(lines, fmt.Sprintf("%d skipped: they differ from this gad's, by your changes or another version's. "+
			"To replace them, your changes too: %s --replace --yes", skipped, again))
	}
	lines = append(lines, "After gad update, run "+again+" --yes again for its skills. gad uninstall leaves them in place.")
	if r.DryRun && writes > 0 {
		lines = append(lines, "Nothing written yet. To write them: "+write)
	}
	return writeLines(w, lines)
}

// skillNames lists the skill folders, sorted.
func skillNames(src fs.FS) ([]string, error) {
	entries, err := fs.ReadDir(src, ".")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return nil, errors.New("this gad was built with no skills")
	}
	return names, nil
}

// skillFiles is a skill's files, by their path inside its folder.
func skillFiles(src fs.FS, name string) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := fs.WalkDir(src, name, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := fs.ReadFile(src, p)
		rel, _ := filepath.Rel(name, filepath.FromSlash(p)) //nolint:errcheck // p is inside name
		files[filepath.ToSlash(rel)] = body
		return err
	})
	return files, err
}

// sameSkill reports whether target holds exactly the skill's files, and whether anything is there at all.
func sameSkill(src fs.FS, name, target string) (same, there bool, err error) {
	if _, err := os.Lstat(target); errors.Is(err, fs.ErrNotExist) {
		return false, false, nil
	} else if err != nil {
		return false, false, err
	}
	want, err := skillFiles(src, name)
	if err != nil {
		return false, true, err
	}
	have, err := skillFiles(os.DirFS(target), ".")
	if err != nil {
		// Not a folder, or one that can't be read: it differs.
		return false, true, nil //nolint:nilerr // reported as a difference, which --replace settles
	}
	if len(have) != len(want) {
		return false, true, nil
	}
	for p, body := range want {
		if !bytes.Equal(have[p], body) {
			return false, true, nil
		}
		// A script that lost its executable bit differs too, so --replace can repair it.
		if skills.Executable(body) {
			fi, err := os.Stat(filepath.Join(target, filepath.FromSlash(p)))
			if err != nil || fi.Mode().Perm()&0o100 == 0 {
				return false, true, nil //nolint:nilerr // a file that can't be read differs
			}
		}
	}
	return true, true, nil
}

// errSkillThere is a skill folder that writeSkill found in place when it wasn't to replace one.
var errSkillThere = errors.New("a skill folder is there already")

// writeSkill writes a skill's folder into dir, replacing what's there only if replace is set (else errSkillThere). It
// writes a temporary folder beside it and renames it into place, so the skill is never left half written. If the old
// folder can't be put back after a failed rename, the temporary folder is kept and the error says where it is.
func writeSkill(src fs.FS, name, dir string, replace bool) error {
	files, err := skillFiles(src, name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(dir, "."+name+".tmp-")
	if err != nil {
		return err
	}
	keep := false
	defer func() {
		if !keep {
			os.RemoveAll(tmp) //nolint:errcheck,gosec // best effort: only a failure leaves it
		}
	}()
	for p, body := range files {
		file := filepath.Join(tmp, name, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			return err
		}
		mode := os.FileMode(0o600)
		if skills.Executable(body) {
			mode = 0o700
		}
		if err := os.WriteFile(file, body, mode); err != nil {
			return err
		}
	}
	target := filepath.Join(dir, name)
	old := ""
	if _, err := os.Lstat(target); err == nil {
		if !replace {
			return errSkillThere
		}
		old = filepath.Join(tmp, path.Base(name)+".old")
		if err := os.Rename(target, old); err != nil {
			return err
		}
	}
	if err := os.Rename(filepath.Join(tmp, name), target); err != nil {
		if old != "" {
			if back := os.Rename(old, target); back != nil {
				keep = true
				return fmt.Errorf("%w; and the old folder couldn't be put back (%w): it's in %s", err, back, old)
			}
		}
		return err
	}
	return nil
}
