package questionbank

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"offerpilot/backend/internal/knowledge"
	"offerpilot/backend/internal/webcrawler"
)

type PageFetcher interface {
	Fetch(context.Context, webcrawler.Request) (webcrawler.Result, error)
}

type IndexReloader interface {
	Reload(*knowledge.Index)
	Entries() []knowledge.Entry
}

type Options struct {
	KnowledgeDirectory string
	SyncTimeout        time.Duration
	ScheduleInterval   time.Duration
	Logger             *slog.Logger
}

type Service struct {
	config    SourceConfig
	fetcher   PageFetcher
	extractor Extractor
	index     IndexReloader
	options   Options

	mu     sync.RWMutex
	status JobStatus
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	jobs   sync.WaitGroup
}

func NewService(config SourceConfig, fetcher PageFetcher, extractor Extractor, index IndexReloader, options Options) (*Service, error) {
	if fetcher == nil || extractor == nil || index == nil {
		return nil, errors.New("questionbank: fetcher, extractor, and index reloader are required")
	}
	if strings.TrimSpace(options.KnowledgeDirectory) == "" {
		return nil, errors.New("questionbank: knowledge directory is required")
	}
	if options.SyncTimeout <= 0 {
		options.SyncTimeout = 10 * time.Minute
	}
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	service := &Service{config: config, fetcher: fetcher, extractor: extractor, index: index, options: options, status: JobStatus{State: "idle"}, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	go service.schedule(ctx)
	return service, nil
}

func (s *Service) Start(request SyncRequest, trigger string) (JobStatus, error) {
	sources, err := s.selectedSources(request.SourceIDs)
	if err != nil {
		return JobStatus{}, err
	}
	now := time.Now().UTC()
	status := JobStatus{ID: randomJobID(), State: "running", Trigger: trigger, DryRun: request.DryRun, StartedAt: &now, SourcesTotal: len(sources)}
	s.mu.Lock()
	if s.status.State == "running" {
		s.mu.Unlock()
		return JobStatus{}, ErrSyncRunning
	}
	s.status = status
	s.jobs.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.jobs.Done()
		s.run(request, sources)
	}()
	return cloneStatus(status), nil
}

func (s *Service) Status() JobStatus {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneStatus(s.status)
}

func (s *Service) Close() {
	s.cancel()
	<-s.done
	s.jobs.Wait()
}

func (s *Service) schedule(ctx context.Context) {
	defer close(s.done)
	if s.options.ScheduleInterval <= 0 {
		<-ctx.Done()
		return
	}
	ticker := time.NewTicker(s.options.ScheduleInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if _, err := s.Start(SyncRequest{}, "schedule"); err != nil && !errors.Is(err, ErrSyncRunning) {
				s.options.Logger.Warn("scheduled question bank sync was not started", "error", err)
			}
		}
	}
}

func (s *Service) run(request SyncRequest, sources []Source) {
	ctx, cancel := context.WithTimeout(s.ctx, s.options.SyncTimeout)
	defer cancel()
	results := make([]SourceResult, 0, len(sources))
	runSeen := make(map[string]struct{})
	for _, source := range sources {
		if err := ctx.Err(); err != nil {
			results = append(results, SourceResult{SourceID: source.ID, URL: source.URL, Error: err.Error()})
			break
		}
		result := s.syncSource(ctx, source, request.DryRun, runSeen)
		results = append(results, result)
		s.mu.Lock()
		s.status.Results = append([]SourceResult(nil), results...)
		s.status.SourcesComplete = len(results)
		s.status.Accepted += result.Accepted
		s.status.Skipped += result.Skipped
		s.mu.Unlock()
	}

	if !request.DryRun && accepted(results) > 0 {
		loaded, err := knowledge.Load(s.options.KnowledgeDirectory)
		if err != nil {
			s.finish("failed", results, fmt.Errorf("reload knowledge index: %w", err))
			return
		}
		s.index.Reload(loaded)
	}
	state := "succeeded"
	var runErr error
	for _, result := range results {
		if result.Error != "" {
			state = "partial"
			runErr = errors.New("one or more sources failed")
		}
	}
	if len(results) == 0 || accepted(results) == 0 && runErr != nil {
		state = "failed"
	}
	s.finish(state, results, runErr)
}

func (s *Service) syncSource(ctx context.Context, source Source, dryRun bool, runSeen map[string]struct{}) SourceResult {
	result := SourceResult{SourceID: source.ID, URL: source.URL}
	fetched, err := s.fetcher.Fetch(ctx, webcrawler.Request{URL: source.URL})
	if err != nil {
		result.Error = err.Error()
		return result
	}
	questions, err := s.extractor.Extract(ctx, Document{Title: fetched.Title, URL: fetched.Source, Text: fetched.Text, Source: source})
	if err != nil {
		result.Error = err.Error()
		return result
	}
	result.Extracted = len(questions)
	filtered, skipped := s.filter(source, questions, runSeen)
	result.Accepted = len(filtered)
	result.Skipped = skipped
	if len(filtered) == 0 {
		result.Error = "no new questions passed validation and deduplication"
		return result
	}
	result.Output = filepath.ToSlash(filepath.Join("_generated", source.ID+".md"))
	if dryRun {
		return result
	}
	path := filepath.Join(s.options.KnowledgeDirectory, filepath.FromSlash(result.Output))
	if err := writeSourceMarkdown(path, source, fetched, filtered, time.Now().UTC()); err != nil {
		result.Error = err.Error()
		result.Accepted = 0
	}
	return result
}

func (s *Service) filter(source Source, questions []Question, runSeen map[string]struct{}) ([]Question, int) {
	target := filepath.ToSlash(filepath.Join("_generated", source.ID+".md"))
	seen := make(map[string]struct{})
	for _, entry := range s.index.Entries() {
		if filepath.ToSlash(entry.Source) != target {
			seen[questionKey(entry.Question)] = struct{}{}
		}
	}
	for key := range runSeen {
		seen[key] = struct{}{}
	}
	accepted := make([]Question, 0, min(len(questions), source.MaxQuestions))
	skipped := 0
	for _, item := range questions {
		item.Question = oneLine(item.Question)
		item.Answer = strings.TrimSpace(item.Answer)
		item.Tags = cleanTags(append(append([]string{}, source.Tags...), item.Tags...))
		key := questionKey(item.Question)
		if utf8.RuneCountInString(item.Question) < 6 || utf8.RuneCountInString(item.Question) > 300 || utf8.RuneCountInString(item.Answer) < 20 || key == "" {
			skipped++
			continue
		}
		if _, duplicate := seen[key]; duplicate {
			skipped++
			continue
		}
		seen[key] = struct{}{}
		runSeen[key] = struct{}{}
		accepted = append(accepted, item)
		if len(accepted) == source.MaxQuestions {
			skipped += len(questions) - len(accepted) - skipped
			break
		}
	}
	return accepted, skipped
}

func (s *Service) selectedSources(ids []string) ([]Source, error) {
	wanted := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(strings.ToLower(id))
		if id != "" {
			wanted[id] = struct{}{}
		}
	}
	result := make([]Source, 0, len(s.config.Sources))
	for _, source := range s.config.Sources {
		if !source.Enabled {
			continue
		}
		if len(wanted) > 0 {
			if _, ok := wanted[source.ID]; !ok {
				continue
			}
			delete(wanted, source.ID)
		}
		result = append(result, source)
	}
	if len(wanted) > 0 {
		unknown := make([]string, 0, len(wanted))
		for id := range wanted {
			unknown = append(unknown, id)
		}
		sort.Strings(unknown)
		return nil, fmt.Errorf("questionbank: unknown or disabled sources: %s", strings.Join(unknown, ", "))
	}
	if len(result) == 0 {
		return nil, ErrNoSources
	}
	return result, nil
}

func (s *Service) finish(state string, results []SourceResult, err error) {
	now := time.Now().UTC()
	s.mu.Lock()
	s.status.State = state
	s.status.FinishedAt = &now
	s.status.Results = append([]SourceResult(nil), results...)
	s.status.SourcesComplete = len(results)
	if err != nil {
		s.status.Error = err.Error()
	}
	status := cloneStatus(s.status)
	s.mu.Unlock()
	s.options.Logger.Info("question bank sync finished", "job_id", status.ID, "state", status.State, "accepted", status.Accepted, "skipped", status.Skipped)
}

var punctuation = regexp.MustCompile(`[\p{P}\p{S}\s]+`)

func questionKey(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = punctuation.ReplaceAllString(value, "")
	return value
}

func oneLine(value string) string {
	return strings.Join(strings.FieldsFunc(strings.TrimSpace(value), unicode.IsSpace), " ")
}

func accepted(results []SourceResult) int {
	total := 0
	for _, result := range results {
		total += result.Accepted
	}
	return total
}

func randomJobID() string {
	data := make([]byte, 8)
	if _, err := rand.Read(data); err == nil {
		return hex.EncodeToString(data)
	}
	return fmt.Sprintf("%d", time.Now().UnixNano())
}

func cloneStatus(status JobStatus) JobStatus {
	status.Results = append([]SourceResult(nil), status.Results...)
	return status
}
