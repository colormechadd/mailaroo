package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/colormechadd/mailaroo/internal/docs"
)

func main() {
	srcDir := flag.String("src", "./docs", "Directory containing Markdown documentation files")
	outFile := flag.String("out", "./internal/docs/embedded/docs_index.json", "Output path for compiled docs JSON index")
	flag.Parse()

	idx, err := docs.BuildIndex(*srcDir)
	if err != nil {
		log.Fatalf("docsgen: failed to build docs index from %s: %v", *srcDir, err)
	}

	if err := os.MkdirAll(filepath.Dir(*outFile), 0o755); err != nil {
		log.Fatalf("docsgen: failed to create output directory: %v", err)
	}

	data, err := json.Marshal(idx)
	if err != nil {
		log.Fatalf("docsgen: failed to marshal docs index: %v", err)
	}

	if err := os.WriteFile(*outFile, data, 0o644); err != nil {
		log.Fatalf("docsgen: failed to write %s: %v", *outFile, err)
	}

	fmt.Printf("docsgen: indexed %d docs (%d unique terms) -> %s\n", len(idx.Docs), len(idx.Inverted), *outFile)
}
