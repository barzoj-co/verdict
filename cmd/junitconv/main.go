// Command junitconv converts `go test -json` NDJSON into JUnit XML for Verdict
// CI ingest (key_rule=name). No third-party binaries required.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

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
	testExitStr := flag.String("test-exit", "0", "go test process exit code (synthetic failure when non-zero and report has no failures)")
	stderrPath := flag.String("stderr", "", "optional go test stderr file included in synthetic failure body")
	flag.Parse()

	testExit, parseErr := strconv.Atoi(*testExitStr)
	if parseErr != nil {
		return fmt.Errorf("invalid -test-exit %q: %w", *testExitStr, parseErr)
	}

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

	var stderrText string
	if *stderrPath != "" {
		sb, readErr := os.ReadFile(*stderrPath)
		if readErr != nil && !os.IsNotExist(readErr) {
			return fmt.Errorf("read stderr: %w", readErr)
		}
		if readErr == nil {
			stderrText = string(sb)
		}
	}

	opts := junitconv.Options{TestExit: testExit, Stderr: stderrText}

	if *printOutput {
		if printErr := junitconv.PrintOutputs(bytes.NewReader(raw), os.Stdout); printErr != nil {
			return printErr
		}
	}

	if *outPath == "-" {
		return junitconv.ConvertWithOptions(bytes.NewReader(raw), os.Stdout, opts)
	}
	return writeAtomic(*outPath, func(w io.Writer) error {
		return junitconv.ConvertWithOptions(bytes.NewReader(raw), w, opts)
	})
}

// writeAtomic writes via write(w) into a temp file in filepath.Dir(path), then
// renames into place. On any error the temp file is removed so no truncated
// output is left at path.
func writeAtomic(path string, write func(w io.Writer) error) (err error) {
	dir := filepath.Dir(path)
	if dir == "" {
		dir = "."
	}
	tmp, createErr := os.CreateTemp(dir, ".junitconv-*.tmp")
	if createErr != nil {
		return createErr
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmpName)
		}
	}()

	if err = write(tmp); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("close output: %w", err)
	}
	if err = os.Rename(tmpName, path); err != nil {
		return err
	}
	return nil
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "junitconv: %v\n", err)
	os.Exit(1)
}
