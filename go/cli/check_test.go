package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGhMergedPRsEnv: gh is looked for, and run, in the environment it's given, as gad serve gives it the one the
// user's shell sets up in the checkout.
func TestGhMergedPRsEnv(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	gh := "#!/bin/sh\necho \"[{\\\"number\\\": 7, \\\"url\\\": \\\"$FROM_SHELL\\\", \\\"mergedAt\\\": \\\"$(pwd -P)\\\", \\\"headRefOid\\\": \\\"$*\\\"}]\"\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o700); err != nil { //nolint:gosec // a test's program
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir()) // no gh here
	if _, err := ghMergedPRs(context.Background(), dir, "feat/x", nil); err == nil || !strings.Contains(err.Error(), "isn't installed") {
		t.Errorf("without gh on this process's PATH: %v", err)
	}
	prs, err := ghMergedPRs(context.Background(), dir, "feat/x", []string{"PATH=" + bin, "FROM_SHELL=yes"})
	if err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 1 || prs[0].Number != 7 || prs[0].URL != "yes" || prs[0].MergedAt != real || !strings.Contains(prs[0].Head, "--head feat/x") {
		t.Errorf("got %+v", prs)
	}
}
