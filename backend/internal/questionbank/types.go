// Package questionbank synchronizes configured public web sources into the
// Markdown knowledge base consumed by OfferPilot.
package questionbank

import (
	"errors"
	"time"
)

var (
	ErrSyncRunning = errors.New("questionbank: a synchronization is already running")
	ErrNoSources   = errors.New("questionbank: no enabled source matched the request")
)

type Source struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	URL          string   `json:"url"`
	Category     string   `json:"category,omitempty"`
	Tags         []string `json:"tags,omitempty"`
	Enabled      bool     `json:"enabled"`
	MaxQuestions int      `json:"maxQuestions,omitempty"`
}

type SourceConfig struct {
	Version int      `json:"version"`
	Sources []Source `json:"sources"`
}

type Question struct {
	Question string   `json:"question" description:"A complete interview question"`
	Answer   string   `json:"answer" description:"A technically accurate reference answer grounded in the source"`
	Tags     []string `json:"tags,omitempty" description:"Short technical topic tags"`
}

type Document struct {
	Title  string
	URL    string
	Text   string
	Source Source
}

type SyncRequest struct {
	SourceIDs []string `json:"sourceIds,omitempty"`
	DryRun    bool     `json:"dryRun,omitempty"`
}

type SourceResult struct {
	SourceID  string `json:"sourceId"`
	URL       string `json:"url"`
	Extracted int    `json:"extracted"`
	Accepted  int    `json:"accepted"`
	Skipped   int    `json:"skipped"`
	Output    string `json:"output,omitempty"`
	Error     string `json:"error,omitempty"`
}

type JobStatus struct {
	ID              string         `json:"id,omitempty"`
	State           string         `json:"state"`
	Trigger         string         `json:"trigger,omitempty"`
	DryRun          bool           `json:"dryRun,omitempty"`
	StartedAt       *time.Time     `json:"startedAt,omitempty"`
	FinishedAt      *time.Time     `json:"finishedAt,omitempty"`
	SourcesTotal    int            `json:"sourcesTotal"`
	SourcesComplete int            `json:"sourcesComplete"`
	Accepted        int            `json:"accepted"`
	Skipped         int            `json:"skipped"`
	Results         []SourceResult `json:"results,omitempty"`
	Error           string         `json:"error,omitempty"`
}
