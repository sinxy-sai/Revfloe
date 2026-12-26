package main

import (
	"fmt"
	"os"

	"github.com/sinxy-sai/Revfloe/internal/vcs"
)

func main() {
	if err := vcs.Run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "revfloe:", err)
		os.Exit(1)
	}
}
