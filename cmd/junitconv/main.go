// Command junitconv converts `go test -json` NDJSON into JUnit XML for Verdict
// CI ingest (key_rule=name). No third-party binaries required.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/barzoj-co/verdict/internal/junitconv"
)

func main() {
	if err := run(); err != nil {
		fatal(err)
	}
}

func run() (err error) {
	inPath := flag.String("in", "-", "input go test -json file (or - for stdin)")
	outPath := flag.String("out", "-", "output JUnit XML file (or - for stdout)")
	flag.Parse()

	in := io.Reader(os.Stdin)
	if *inPath != "-" {
		f, openErr := os.Open(*inPath)
		if openErr != nil {
			return openErr
		}
		defer func() {
			if closeErr := f.Close(); closeErr != nil && err == nil {
				err = fmt.Errorf("close input: %w", closeErr)
			}
		}()
		in = f
	}

	out := io.Writer(os.Stdout)
	if *outPath != "-" {
		f, createErr := os.Create(*outPath)
		if createErr != nil {
			return createErr
		}
		defer func() {
			if closeErr := f.Close(); closeErr != nil && err == nil {
				err = fmt.Errorf("close output: %w", closeErr)
			}
		}()
		out = f
	}

	if convErr := junitconv.Convert(in, out); convErr != nil {
		return convErr
	}
	return nil
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "junitconv: %v\n", err)
	os.Exit(1)
}
