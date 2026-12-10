package e2e_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/gookit/gopty/ptytest"
)

func buildSelectThenLine(t *testing.T) string {
	t.Helper()
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate e2e test")
	}
	root := filepath.Dir(sourceFile)
	outDir := filepath.Join(root, "tmp", "e2e")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(outDir, "select-then-line")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/select-then-line")
	cmd.Dir = root
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build select-then-line: %v\n%s", err, output)
	}
	return bin
}

// A key typed after ui.Select returns belongs to the program: the whole line
// the program reads next must arrive intact.
func TestSelectLeavesLaterInputToProgram(t *testing.T) {
	if testing.Short() {
		t.Skip("pty e2e cases are skipped with -short")
	}

	s := ptytest.Start(t, buildSelectThenLine(t))
	mark := s.Mark()
	if !s.Expect(`Pick one`, mark) {
		t.Fatalf("select view did not appear:\n%s", s.Text())
	}

	s.Send("\x1b[B") // arrow Down
	time.Sleep(100 * time.Millisecond)
	s.Send(ptytest.Enter)
	if !s.Expect(`PICKED key=b`, mark, 20*time.Second) {
		t.Fatalf("second option was not chosen:\n%s", s.Since(mark))
	}

	s.SendLine("hello world")
	if !s.Expect(`LINE=\[hello world\]`, mark, 20*time.Second) {
		t.Fatalf("line was not delivered whole:\n%s", s.Since(mark))
	}

	code, err := s.WaitExit()
	if err != nil || code != 0 {
		t.Fatalf("exit = (%d, %v), output:\n%s", code, err, s.Text())
	}
}
