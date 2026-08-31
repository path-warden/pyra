package main

import (
	"fmt"
	"os"

	"github.com/chasedputnam/pyra/internal/intelligence"
)

func main() {
	document, err := intelligence.RenderParityMarkdown()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Print(document)
}
