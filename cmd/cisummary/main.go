// Command cisummary formats a Verdict CI PR summary markdown file from
// ingest response JSON and JUnit XML. It never prints API URLs or tokens.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/barzoj-co/verdict/internal/cisummary"
)

func main() {
	ingestPath := flag.String("ingest", "verdict-ingest.json", "path to ingest response JSON")
	junitPath := flag.String("junit", "e2e-junit.xml", "path to JUnit XML")
	outPath := flag.String("out", "verdict-pr-summary.md", "markdown output path")
	flag.Parse()

	if err := run(*ingestPath, *junitPath, *outPath); err != nil {
		fmt.Fprintf(os.Stderr, "cisummary: %v\n", err)
		os.Exit(1)
	}
}

func run(ingestPath, junitPath, outPath string) error {
	ingestFile, err := os.Open(ingestPath)
	if err != nil {
		return fmt.Errorf("open ingest: %w", err)
	}
	defer ingestFile.Close() //nolint:errcheck

	in, err := cisummary.ParseIngestJSON(ingestFile)
	if err != nil {
		return err
	}

	junitFile, err := os.Open(junitPath)
	if err != nil {
		return fmt.Errorf("open junit: %w", err)
	}
	defer junitFile.Close() //nolint:errcheck

	j, err := cisummary.ParseJUnitCounts(junitFile)
	if err != nil {
		return err
	}

	md := cisummary.FormatMarkdown(cisummary.Combine(j, in))
	tmp := outPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(md), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, outPath)
}
