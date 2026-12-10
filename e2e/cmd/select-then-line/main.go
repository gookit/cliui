// Command select-then-line runs a ui.Select and then reads one line from
// stdin: the line must arrive whole, proving the select consumed nothing
// beyond its own keys.
package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/gookit/cliui/interact/backend/readline"
	"github.com/gookit/cliui/interact/ui"
)

func main() {
	items := []ui.Item{{Key: "a", Label: "First"}, {Key: "b", Label: "Second"}}

	result, err := ui.NewSelect("Pick one", items).Run(context.Background(), readline.New())
	if err != nil {
		fmt.Fprintf(os.Stderr, "select: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("PICKED key=%s\n", result.Key)

	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		fmt.Fprintf(os.Stderr, "read line: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("LINE=[%s]\n", strings.TrimRight(line, "\r\n"))
}
