// Command junitconv converts `go test -json` NDJSON into JUnit XML for Verdict
// CI ingest (key_rule=name). No third-party binaries required.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/barzoj-co/verdict/internal/junitconv"
)

func main() {
	inPath := flag.String("in", "-", "input go test -json file (or - for stdin)")
	outPath := flag.String("out", "-", "output JUnit XML file (or - for stdout)")
	flag.Parse()

	in := os.Stdin
	if *inPath != "-" {
		f, err := os.Open(*inPath)
		if err != nil {
			fatal(err)
		}
		defer func() { _ = f.Close() }()
		in = f
	}

	out := os.Stdout
	if *outPath != "-" {
		f, err := os.Create(*outPath)
		if err != nil {
			fatal(err)
		}
		defer func() { _ = f.Close() }()
		out = f
	}

	if err := junitconv.Convert(in, out); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "junitconv: %v\n", err)
	os.Exit(1)
}
