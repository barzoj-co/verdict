// Command junitconv converts `go test -json` NDJSON into JUnit XML for Verdict
// CI ingest (key_rule=name). No third-party binaries required.
package main

import (
	"bytes"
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
	printOutput := flag.Bool("print-output", false, "print human-readable go test output from the JSON stream")
	flag.Parse()

	var raw []byte
	if *inPath == "-" {
		raw, err = io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
	} else {
		f, openErr := os.Open(*inPath)
		if openErr != nil {
			return openErr
		}
		raw, err = io.ReadAll(f)
		if closeErr := f.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("close input: %w", closeErr)
		}
		if err != nil {
			return err
		}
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

	if *printOutput {
		if printErr := junitconv.PrintOutputs(bytes.NewReader(raw), os.Stdout); printErr != nil {
			return printErr
		}
	}
	return junitconv.Convert(bytes.NewReader(raw), out)
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "junitconv: %v\n", err)
	os.Exit(1)
}
