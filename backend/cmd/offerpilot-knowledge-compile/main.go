package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"offerpilot/backend/internal/knowledge"
)

type artifact struct {
	SchemaVersion   string                             `json:"schemaVersion"`
	CompilerVersion string                             `json:"compilerVersion"`
	Count           int                                `json:"count"`
	Items           []knowledge.CompiledKnowledgePoint `json:"items"`
}

func main() {
	knowledgeDirectory := flag.String("knowledge", "../knowledge", "Markdown knowledge directory")
	outputPath := flag.String("output", "../data/compiled-knowledge.json", "output JSON path, or - for stdout")
	pretty := flag.Bool("pretty", true, "pretty-print JSON")
	flag.Parse()

	index, err := knowledge.Load(*knowledgeDirectory)
	if err != nil {
		fatal(err)
	}
	items, err := knowledge.CompileAll(index)
	if err != nil {
		fatal(err)
	}
	payload := artifact{
		SchemaVersion: "1.0.0", CompilerVersion: knowledge.KnowledgeCompilerVersion,
		Count: len(items), Items: items,
	}
	var data []byte
	if *pretty {
		data, err = json.MarshalIndent(payload, "", "  ")
	} else {
		data, err = json.Marshal(payload)
	}
	if err != nil {
		fatal(err)
	}
	data = append(data, '\n')
	if *outputPath == "-" {
		_, _ = os.Stdout.Write(data)
		return
	}
	if err := os.MkdirAll(filepath.Dir(*outputPath), 0o750); err != nil {
		fatal(err)
	}
	temporary := *outputPath + ".tmp"
	if err := os.WriteFile(temporary, data, 0o640); err != nil {
		fatal(err)
	}
	if err := os.Rename(temporary, *outputPath); err != nil {
		_ = os.Remove(temporary)
		fatal(err)
	}
	fmt.Printf("compiled %d knowledge points to %s\n", len(items), *outputPath)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "knowledge compile failed:", err)
	os.Exit(1)
}
