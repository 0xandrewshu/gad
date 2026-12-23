package cli

import (
	"io/fs"
	"slices"
	"strings"
	"testing"
)

// TestHelpCoversCommands: every registered noun has a description, a group and a level-2 file,
// and every command (bar retired ones) a level-3 file, so help can't fall behind the commands
// map. Every embedded file belongs to something, so none goes stale.
func TestHelpCoversCommands(t *testing.T) {
	t.Parallel()
	want := map[string]bool{}
	for _, c := range verbless {
		want[nounHelpPath(c)] = true
	}
	for _, topic := range helpTopics {
		want[topicHelpPath(topic)] = true
	}
	grouped := helpNouns()
	for noun, verbs := range commands {
		if !slices.Contains(grouped, noun) && !oldNouns[noun] {
			t.Errorf("noun %s is in no helpGroups entry", noun)
		}
		if nounDescriptions[noun] == "" && !oldNouns[noun] {
			t.Errorf("noun %s has no nounDescriptions entry", noun)
		}
		want[nounHelpPath(noun)] = true
		nounText, _ := helpText(nounHelpPath(noun))
		for verb := range verbs {
			if _, gone := retiredCommands[noun+" "+verb]; gone {
				continue
			}
			want[commandHelpPath(noun, verb)] = true
			if !strings.Contains(nounText, "\n  "+verb+" ") && !strings.Contains(nounText, "\n  "+verb+"\n") {
				t.Errorf("%s doesn't list verb %s", nounHelpPath(noun), verb)
			}
			if text, ok := helpText(commandHelpPath(noun, verb)); ok && !strings.HasPrefix(text, "usage: gad "+noun+" "+verb) {
				t.Errorf("%s doesn't start with its usage line", commandHelpPath(noun, verb))
			}
		}
	}
	for _, noun := range grouped {
		if _, ok := commands[noun]; !ok {
			t.Errorf("helpGroups names %s, which isn't a registered noun", noun)
		}
	}
	for path := range want {
		if _, ok := helpText(path); !ok {
			t.Errorf("missing help file go/cli/help/%s", path)
		}
	}
	err := fs.WalkDir(helpFiles, "help", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if rel := strings.TrimPrefix(path, "help/"); !want[rel] {
			t.Errorf("help file go/cli/%s belongs to no command, noun or topic", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestHelpSizes keeps each level small: agents read it often, and every byte costs tokens. A
// failure names the file to shorten (or the level, for the top level, which is built in help.go).
func TestHelpSizes(t *testing.T) {
	t.Parallel()
	if n := len(topHelp()); n > 2200 {
		t.Errorf("top-level help is %d bytes, want at most 2200", n)
	}
	err := fs.WalkDir(helpFiles, "help", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		text, _ := helpFiles.ReadFile(path)
		limit := 2048 // commands and topics
		if strings.HasPrefix(path, "help/nouns/") {
			limit = 1229
		}
		if len(text) > limit {
			t.Errorf("go/cli/%s is %d bytes, want at most %d", path, len(text), limit)
		}
		for i, line := range strings.Split(string(text), "\n") {
			if n := len([]rune(line)); n > 100 {
				t.Errorf("go/cli/%s:%d is %d characters, want at most 100", path, i+1, n)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestTopHelpVerbs: the top level lists each noun's verbs from the commands map, CRUD first.
func TestTopHelpVerbs(t *testing.T) {
	t.Parallel()
	top := topHelp()
	for _, want := range []string{
		"[Verbs: list get create update delete convert copy files render replace review search tag tags validate]",
		"[Verbs: push pull]",
		"[Verbs: list get create update delete next start finish check move]",
		"[Verbs: list undo]",
	} {
		if !strings.Contains(top, want) {
			t.Errorf("top-level help lacks %q:\n%s", want, top)
		}
	}
	if strings.Contains(top, "tags validate apply") || strings.Contains(top, "plans apply") {
		t.Errorf("top-level help lists a retired command:\n%s", top)
	}
}
