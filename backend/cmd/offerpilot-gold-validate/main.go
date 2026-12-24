package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"offerpilot/backend/evals/diagnosis"
)

func main() {
	path := flag.String("file", "evals/diagnosis/gold/assessor-gold-draft-v0.1.0.json", "Gold Set or annotation draft to validate")
	flag.Parse()

	corpus, err := diagnosis.LoadDefault()
	if err != nil {
		fatal(err)
	}
	input, err := os.Open(*path)
	if err != nil {
		fatal(fmt.Errorf("open gold set: %w", err))
	}
	gold, decodeErr := diagnosis.DecodeGold(input, corpus)
	closeErr := input.Close()
	if decodeErr != nil {
		fatal(decodeErr)
	}
	if closeErr != nil {
		fatal(fmt.Errorf("close gold set: %w", closeErr))
	}

	result := struct {
		GoldVersion string                `json:"goldVersion"`
		Status      string                `json:"status"`
		Summary     diagnosis.GoldSummary `json:"summary"`
	}{GoldVersion: gold.GoldVersion, Status: gold.Status, Summary: diagnosis.SummarizeGold(gold)}
	encoded, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		fatal(err)
	}
	fmt.Println(string(encoded))
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
