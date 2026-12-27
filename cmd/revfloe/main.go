package main

import (
	"fmt"
	"os"

	"github.com/sinxy-sai/Revfloe/internal/vcs"
)

func main() {
	if err := vcs.Run(os.Args[1:], os.Stdout); err != nil {
		if err == vcs.ErrNoMatch {
			os.Exit(1)
		}
		if err == vcs.ErrMissingRef {
			fmt.Fprintln(os.Stderr, "error: reference does not exist")
			os.Exit(2)
		}
		if err == vcs.ErrNoMatchingRefs {
			os.Exit(2)
		}
		fmt.Fprintln(os.Stderr, "revfloe:", err)
		os.Exit(1)
	}
}
