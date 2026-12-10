// Command term-size opens a readline session on the process terminal and
// prints the size it reports, so a test can check the width a select wraps at.
package main

import (
	"fmt"
	"os"

	"github.com/gookit/cliui/interact/backend/readline"
)

func main() {
	sess, err := readline.New().NewSession(os.Stdin, os.Stdout)
	if err != nil {
		fmt.Fprintf(os.Stderr, "session: %v\n", err)
		os.Exit(1)
	}
	w, h := sess.Size()
	_ = sess.Close()
	fmt.Printf("\r\nSIZE=%dx%d\r\n", w, h)
}
