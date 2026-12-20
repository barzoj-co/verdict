// Command cisummary formats a Verdict CI PR summary markdown file from
// ingest response JSON and JUnit XML. It never prints API URLs or tokens.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/barzoj-co/verdict/internal/cisummary"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "cisummary: %v\n", err)
		os.Exit(1)
	}
}

func run() (err error) {
	ingestPath := flag.String("ingest", "verdict-ingest.json", "path to ingest response JSON")
	junitPath := flag.String("junit", "e2e-junit.xml", "path to JUnit XML")
	outPath := flag.String("out", "verdict-pr-summary.md", "markdown output path")
	flag.Parse()

	ingestFile, openErr := os.Open(*ingestPath)
	if openErr != nil {
		return fmt.Errorf("open ingest: %w", openErr)
	}
	in, parseErr := cisummary.ParseIngestJSON(ingestFile)
	if closeErr := ingestFile.Close(); closeErr != nil && parseErr == nil {
		parseErr = fmt.Errorf("close ingest: %w", closeErr)
	}
	if parseErr != nil {
		return parseErr
	}

	junitFile, openErr := os.Open(*junitPath)
	if openErr != nil {
		return fmt.Errorf("open junit: %w", openErr)
	}
	j, parseErr := cisummary.ParseJUnitCounts(junitFile)
	if closeErr := junitFile.Close(); closeErr != nil && parseErr == nil {
		parseErr = fmt.Errorf("close junit: %w", closeErr)
	}
	if parseErr != nil {
		return parseErr
	}

	md := cisummary.FormatMarkdown(cisummary.Combine(j, in))
	return writeAtomic(*outPath, md)
}

func writeAtomic(path, body string) (err error) {
	dir := filepath.Dir(path)
	if dir == "" {
		dir = "."
	}
	tmp, createErr := os.CreateTemp(dir, ".cisummary-*.tmp")
	if createErr != nil {
		return createErr
	}
	tmpName := tmp.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err = io.WriteString(tmp, body); err != nil {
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
