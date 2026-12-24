// Command offerpilot-mcp exposes OfferPilot's knowledge base, resume matcher,
// and Trace-to-Eval regression exporter as a standard MCP Server over stdio.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"offerpilot/backend/internal/config"
	"offerpilot/backend/internal/harness"
	"offerpilot/backend/internal/interview"
	"offerpilot/backend/internal/jobmatch"
	"offerpilot/backend/internal/knowledge"
	"offerpilot/backend/internal/llm"
	"offerpilot/backend/internal/mcp"
	"offerpilot/backend/internal/observability"
)

func main() {
	_, _ = config.LoadDotEnv()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	knowledgeDir := resolveDir(envOr("KNOWLEDGE_DIR", "knowledge"))
	index, err := knowledge.Load(knowledgeDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "offerpilot-mcp: load knowledge (%s): %v\n", knowledgeDir, err)
		os.Exit(1)
	}

	var evalExporter mcp.EvalCaseExporter
	dbPath := resolveFile(envOr("DB_PATH", "data/offerpilot.db"))
	if store, openErr := interview.OpenSQLiteStore(dbPath); openErr == nil {
		defer store.Close()
		retriever, _ := knowledge.NewInterviewRetriever(index, 8)
		evalExporter = interview.NewService(interview.Dependencies{
			Retriever: retriever,
			Store:     store,
		})
	}

	var matcher mcp.ResumeMatcher
	textCfg := llm.ConfigFromEnv()
	if strings.TrimSpace(textCfg.APIKey) != "" {
		if client, clientErr := llm.New(textCfg); clientErr == nil {
			if rt, rtErr := harness.NewRuntime(client, harness.Options{MaxConcurrent: 4}); rtErr == nil {
				if agent, agentErr := jobmatch.NewAgent(rt, jobmatch.AgentOptions{Timeout: 90 * time.Second}); agentErr == nil {
					matcher = agent
				}
			}
		}
	}

	recorder := observability.NewRecorder(observability.RecorderOptions{
		ServiceName:  envOr("OTEL_SERVICE_NAME", "offerpilot-mcp"),
		OTLPEndpoint: os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT"),
	})

	server := mcp.NewServer("offerpilot-mcp", config.Version)
	if err := mcp.RegisterOfferPilotCapabilities(server, mcp.OfferPilotDependencies{
		Knowledge:     index,
		Matcher:       matcher,
		EvalExporter:  evalExporter,
		Observability: recorder,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "offerpilot-mcp: register tools: %v\n", err)
		os.Exit(1)
	}

	if err := server.ServeStdio(ctx, os.Stdin, os.Stdout); err != nil && err != context.Canceled {
		fmt.Fprintf(os.Stderr, "offerpilot-mcp: stdio loop exited: %v\n", err)
		os.Exit(1)
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func resolveDir(candidate string) string {
	for _, path := range []string{candidate, filepath.Join("..", candidate)} {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			return path
		}
	}
	return candidate
}

func resolveFile(candidate string) string {
	for _, path := range []string{candidate, filepath.Join("..", candidate)} {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return candidate
}
