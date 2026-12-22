// Copyright (c) 2026 Neomantra Corp.

package nt3d

import (
	"bufio"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// Every Go file in the repository starts with the copyright line, before a
// build constraint or a package comment. It asks git which files are the
// repository's, so that other checkouts lying in the tree are not read.
func TestEveryGoFileStartsWithTheCopyrightLine(t *testing.T) {
	out, err := exec.Command("git", "ls-files", "--", "*.go").Output()
	if err != nil {
		t.Skipf("git is unavailable, or this is not a checkout: %v", err)
	}
	const want = "// Copyright (c) 2026 Neomantra Corp."
	for _, name := range strings.Fields(string(out)) {
		f, err := os.Open(name)
		if err != nil {
			continue // Deleted in the working tree and not yet committed.
		}
		first, _ := bufio.NewReader(f).ReadString('\n')
		f.Close()
		if strings.TrimRight(first, "\r\n") != want {
			t.Errorf("%s starts with %q, want %q", name, strings.TrimRight(first, "\r\n"), want)
		}
	}
}
