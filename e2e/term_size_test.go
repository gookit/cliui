package e2e

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/gookit/gopty"
	"github.com/gookit/gopty/ptytest"
)

// TestReadlineSizeIsTheTerminalWidth pins the width a select wraps at. On
// Windows the console size is only readable through the output handle; a size
// read from stdin alone was 0, wrapped rows were not counted, and every redraw
// of a list with long labels stacked below the previous one.
func TestReadlineSizeIsTheTerminalWidth(t *testing.T) {
	if testing.Short() {
		t.Skip("pty e2e cases are skipped with -short")
	}
	bin := filepath.Join(t.TempDir(), "term-size")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, "./cmd/term-size").CombinedOutput(); err != nil {
		t.Fatalf("build fixture: %v\n%s", err, out)
	}

	s := ptytest.StartSpec(t, gopty.Spec{Command: bin, Cols: 80, Rows: 24})
	if !s.Expect(`SIZE=80x24`, 0) {
		t.Fatalf("readline session must report the 80x24 terminal, output:\n%s", s.Text())
	}
	if code, err := s.WaitExit(); err != nil || code != 0 {
		t.Fatalf("exit = (%d, %v), output:\n%s", code, err, s.Text())
	}
}
