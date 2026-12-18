// Package skills holds the agent skills that `gad skills install` writes: a copy of the repo's .claude/skills/,
// one folder a skill. The Go module can't embed files outside go/, so the copy is committed here, refreshed by
// `make generate`, and TestCopyMatchesRepo fails when it differs from .claude/skills/.
package skills

import (
	"bytes"
	"embed"
	"io/fs"
)

//go:embed all:files
var files embed.FS

// FS is the skills, one folder each, at its root.
func FS() fs.FS {
	sub, err := fs.Sub(files, "files")
	if err != nil {
		panic(err) // only for an invalid path, and "files" is valid
	}
	return sub
}

// Executable reports whether a skill's file is a script, which is written executable: the copy can't keep file
// modes, so a file that starts with #! counts as one.
func Executable(body []byte) bool { return bytes.HasPrefix(body, []byte("#!")) }
