package questionbank

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"offerpilot/backend/internal/knowledge"
	"offerpilot/backend/internal/webcrawler"
)

type fetcherStub struct {
	result webcrawler.Result
	err    error
}

func (f fetcherStub) Fetch(context.Context, webcrawler.Request) (webcrawler.Result, error) {
	return f.result, f.err
}

type extractorStub struct {
	questions []Question
	err       error
}

func (e extractorStub) Extract(context.Context, Document) ([]Question, error) {
	return append([]Question(nil), e.questions...), e.err
}

type indexStub struct {
	mu      sync.Mutex
	index   *knowledge.Index
	reloads int
}

func (i *indexStub) Reload(index *knowledge.Index) {
	i.mu.Lock()
	i.index = index
	i.reloads++
	i.mu.Unlock()
}

func (i *indexStub) Entries() []knowledge.Entry {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.index.Entries()
}

func TestServiceWritesValidatedMarkdownAndReloadsIndex(t *testing.T) {
	root := t.TempDir()
	curated := `# Curated

## Q：什么是已经存在的问题？

这是一个足够长的已有参考答案，用于检查跨知识库去重。
`
	if err := os.WriteFile(filepath.Join(root, "curated.md"), []byte(curated), 0o600); err != nil {
		t.Fatal(err)
	}
	initial, err := knowledge.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	index := &indexStub{index: initial}
	service, err := NewService(SourceConfig{Version: 1, Sources: []Source{{
		ID: "source-one", Name: "Source One", URL: "https://example.com/questions", Enabled: true, MaxQuestions: 10,
	}}}, fetcherStub{result: webcrawler.Result{Title: "Page", Source: "https://example.com/questions", Text: "source text"}}, extractorStub{questions: []Question{
		{Question: "什么是已经存在的问题？", Answer: "这个重复答案也足够长，但不应该被写入自动生成的文件。"},
		{Question: "如何为分布式任务实现幂等消费？", Answer: "使用稳定的业务幂等键、唯一约束和事务边界，并对重复投递返回已经完成的结果。", Tags: []string{"distributed systems"}},
		{Question: "短？", Answer: "答案也会因为问题过短而被质量规则拒绝。"},
	}}, index, Options{KnowledgeDirectory: root, SyncTimeout: time.Second, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()

	started, err := service.Start(SyncRequest{}, "test")
	if err != nil || started.State != "running" {
		t.Fatalf("Start() status=%+v err=%v", started, err)
	}
	status := waitForJob(t, service)
	if status.State != "succeeded" || status.Accepted != 1 || status.Skipped != 2 {
		t.Fatalf("unexpected status: %+v", status)
	}
	data, err := os.ReadFile(filepath.Join(root, "_generated", "source-one.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "## Q：如何为分布式任务实现幂等消费？") || strings.Contains(string(data), "已经存在的问题") {
		t.Fatalf("unexpected generated Markdown:\n%s", data)
	}
	index.mu.Lock()
	reloads := index.reloads
	entries := index.index.Entries()
	index.mu.Unlock()
	if reloads != 1 || len(entries) != 2 {
		t.Fatalf("reloads=%d entries=%d, want 1 and 2", reloads, len(entries))
	}
}

func TestServiceDryRunDoesNotWriteOrReload(t *testing.T) {
	root := t.TempDir()
	initial, err := knowledge.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	index := &indexStub{index: initial}
	service, err := NewService(SourceConfig{Version: 1, Sources: []Source{{ID: "dry", Name: "Dry", URL: "https://example.com", Enabled: true, MaxQuestions: 5}}}, fetcherStub{result: webcrawler.Result{Text: "page", Source: "https://example.com"}}, extractorStub{questions: []Question{{Question: "为什么需要使用熔断器保护下游服务？", Answer: "熔断器在错误率超过阈值时快速失败，避免级联故障，并在半开状态探测恢复。"}}}, index, Options{KnowledgeDirectory: root, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	if _, err := service.Start(SyncRequest{DryRun: true}, "test"); err != nil {
		t.Fatal(err)
	}
	status := waitForJob(t, service)
	if status.State != "succeeded" || status.Accepted != 1 {
		t.Fatalf("unexpected status: %+v", status)
	}
	if _, err := os.Stat(filepath.Join(root, "_generated", "dry.md")); !os.IsNotExist(err) {
		t.Fatalf("dry run created a file: %v", err)
	}
	if index.reloads != 0 {
		t.Fatalf("dry run reloaded index %d times", index.reloads)
	}
}

func TestFilterDeduplicatesAcrossSourcesInOneRun(t *testing.T) {
	index := &indexStub{index: knowledge.NewIndex(nil)}
	service := &Service{index: index}
	seen := make(map[string]struct{})
	question := Question{Question: "如何设计可靠的消息重试机制？", Answer: "通过指数退避、最大次数、死信队列和幂等消费共同控制重复与故障恢复。"}
	first, firstSkipped := service.filter(Source{ID: "one", MaxQuestions: 10}, []Question{question}, seen)
	second, secondSkipped := service.filter(Source{ID: "two", MaxQuestions: 10}, []Question{question}, seen)
	if len(first) != 1 || firstSkipped != 0 || len(second) != 0 || secondSkipped != 1 {
		t.Fatalf("first=%v/%d second=%v/%d", first, firstSkipped, second, secondSkipped)
	}
}

func TestSafeAnswerCannotInjectQuestionBlocks(t *testing.T) {
	answer := "第一段。\n\n###   Q：这是答案中的伪题目\n\n后续内容。"
	safe := safeAnswer(answer)
	if strings.Contains(safe, "\n###   Q：") || !strings.Contains(safe, "> ###   Q：") {
		t.Fatalf("unsafe generated answer: %q", safe)
	}
}

func waitForJob(t *testing.T, service *Service) JobStatus {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		status := service.Status()
		if status.State != "running" {
			return status
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("question bank job did not finish")
	return JobStatus{}
}
