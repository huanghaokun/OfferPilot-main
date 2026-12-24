package knowledge

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"offerpilot/backend/internal/assessment"
)

const KnowledgeCompilerVersion = "1.0.0"

var learningMarker = regexp.MustCompile(`(?m)^[ \t]*\*\*(新手答|高手答|差距在哪|追问变体)\*\*[：:]?[ \t]*`)

type KnowledgeCompiler struct{}

type CompiledKnowledgePoint struct {
	ID               string                  `json:"id"`
	Topic            string                  `json:"topic"`
	Title            string                  `json:"title"`
	OriginalQuestion string                  `json:"originalQuestion"`
	Source           string                  `json:"source"`
	LearningCard     assessment.LearningCard `json:"learningCard"`
	LearningContent  string                  `json:"learningContent"`
}

func NewKnowledgeCompiler() *KnowledgeCompiler { return &KnowledgeCompiler{} }

func (c *KnowledgeCompiler) Compile(entry Entry) (assessment.LearningCard, error) {
	markdown := strings.TrimSpace(entry.markdown)
	if markdown == "" {
		markdown = strings.TrimSpace(entry.body)
	}
	if markdown == "" {
		markdown = strings.TrimSpace(entry.Excerpt)
	}
	if markdown == "" {
		return assessment.LearningCard{}, fmt.Errorf("knowledge compiler: %s has no content", entry.ID)
	}
	parts := splitLearningParts(markdown)
	expert := strings.TrimSpace(parts["高手答"])
	if expert == "" {
		expert = stripSourceMetadata(markdown)
	}
	sections := compileSections(expert)
	if len(sections) == 0 {
		sections = []assessment.LearningSection{{Title: "核心理解", Content: truncateMarkdown(expert, 1800)}}
	}
	title := learningTitle(entry.Question)
	summary := firstNarrativeParagraph(expert)
	if summary == "" {
		summary = firstNarrativeParagraph(markdown)
	}
	if summary == "" {
		summary = "理解“" + title + "”的核心概念、工作方式和适用边界。"
	}
	summary = truncateRunes(strings.TrimSpace(summary), 260)
	boundaries := extractBoundaryStatements(expert)
	misconceptions := compileMisconceptions(parts["新手答"], title)
	why := compileWhyItMatters(parts["差距在哪"], title)
	example := compileExample(sections, expert)
	goals := compileLearningGoals(title, sections, len(boundaries) > 0)
	prerequisites := inferPrerequisites(entry.Title, title, expert)
	quickChecks := compileQuickChecks(title, boundaries)
	wordCount := utf8.RuneCountInString(plainText(expert))
	estimated := max(2, min(8, (wordCount+449)/450))
	hash := sha256.Sum256([]byte(entry.Source + "\x00" + entry.Question + "\x00" + markdown))
	return assessment.LearningCard{
		Summary: summary, WhyItMatters: why, LearningGoals: goals, Prerequisites: prerequisites,
		Sections: sections, Example: example, Boundaries: boundaries, Misconceptions: misconceptions,
		QuickChecks: quickChecks, EstimatedMinutes: estimated, CompilerVersion: KnowledgeCompilerVersion,
		SourceHash: hex.EncodeToString(hash[:]),
	}, nil
}

func CompileAll(index *Index) ([]CompiledKnowledgePoint, error) {
	if index == nil {
		return nil, fmt.Errorf("knowledge compiler: index is required")
	}
	compiler := NewKnowledgeCompiler()
	result := make([]CompiledKnowledgePoint, 0, len(index.documents))
	for _, document := range index.documents {
		entry := document.entry
		card, err := compiler.Compile(entry)
		if err != nil {
			return nil, err
		}
		result = append(result, CompiledKnowledgePoint{
			ID: entry.ID, Topic: entry.Title, Title: learningTitle(entry.Question),
			OriginalQuestion: entry.Question, Source: entry.Source,
			LearningCard: card, LearningContent: RenderLearningCard(card),
		})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result, nil
}

func RenderLearningCard(card assessment.LearningCard) string {
	var output strings.Builder
	writeSection := func(title, content string) {
		content = strings.TrimSpace(content)
		if content == "" {
			return
		}
		fmt.Fprintf(&output, "## %s\n\n%s\n\n", title, content)
	}
	writeSection("一句话理解", card.Summary)
	writeSection("为什么重要", card.WhyItMatters)
	if len(card.LearningGoals) > 0 {
		writeSection("学习目标", markdownList(card.LearningGoals))
	}
	for _, section := range card.Sections {
		writeSection(section.Title, section.Content)
	}
	writeSection("工程示例", card.Example)
	if len(card.Boundaries) > 0 {
		writeSection("边界与注意事项", markdownList(card.Boundaries))
	}
	if len(card.Misconceptions) > 0 {
		writeSection("常见误区", markdownList(card.Misconceptions))
	}
	if len(card.QuickChecks) > 0 {
		writeSection("快速自测", numberedMarkdownList(card.QuickChecks))
	}
	return strings.TrimSpace(output.String())
}

func splitLearningParts(markdown string) map[string]string {
	result := make(map[string]string)
	matches := learningMarker.FindAllStringSubmatchIndex(markdown, -1)
	for index, match := range matches {
		name := markdown[match[2]:match[3]]
		start := match[1]
		end := len(markdown)
		if index+1 < len(matches) {
			end = matches[index+1][0]
		}
		result[name] = strings.TrimSpace(markdown[start:end])
	}
	return result
}

func compileSections(expert string) []assessment.LearningSection {
	expert = stripSourceMetadata(expert)
	lines := strings.Split(strings.ReplaceAll(expert, "\r\n", "\n"), "\n")
	sections := make([]assessment.LearningSection, 0, 6)
	title := "核心原理"
	buffer := make([]string, 0)
	flush := func() {
		content := strings.TrimSpace(strings.Join(buffer, "\n"))
		buffer = buffer[:0]
		if content == "" || len(sections) >= 6 {
			return
		}
		sections = append(sections, assessment.LearningSection{Title: title, Content: truncateMarkdown(content, 1800)})
	}
	for _, line := range lines {
		if heading, ok := learningHeading(line); ok {
			flush()
			title = heading
			continue
		}
		buffer = append(buffer, line)
	}
	flush()
	if len(sections) > 1 && sections[0].Title == "核心原理" && strings.TrimSpace(sections[0].Content) == "" {
		sections = sections[1:]
	}
	return sections
}

func learningHeading(line string) (string, bool) {
	value := strings.TrimSpace(line)
	if strings.HasPrefix(value, "### ") || strings.HasPrefix(value, "#### ") || strings.HasPrefix(value, "##### ") {
		value = strings.TrimSpace(strings.TrimLeft(value, "#"))
		return strings.TrimSpace(value), value != ""
	}
	trimmed := strings.TrimSuffix(strings.TrimSuffix(value, "："), ":")
	if strings.HasPrefix(trimmed, "**") && strings.HasSuffix(trimmed, "**") {
		heading := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(trimmed, "**"), "**"))
		if heading != "" && utf8.RuneCountInString(heading) <= 48 && !strings.Contains(heading, "。") {
			return heading, true
		}
	}
	return "", false
}

func learningTitle(question string) string {
	value := strings.TrimSpace(question)
	value = strings.TrimPrefix(value, "请")
	value = strings.TrimPrefix(value, "讲一讲")
	for _, separator := range []string{"？如果", "? If", "；如果"} {
		if index := strings.Index(value, separator); index >= 0 {
			value = value[:index]
		}
	}
	value = strings.TrimRight(strings.TrimSpace(value), "？?。.")
	for _, suffix := range []string{"是什么", "是做什么的", "有什么作用"} {
		value = strings.TrimSpace(strings.TrimSuffix(value, suffix))
	}
	if value == "" {
		return strings.TrimSpace(question)
	}
	return truncateRunes(value, 80)
}

func firstNarrativeParagraph(markdown string) string {
	blocks := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n\n")
	for _, block := range blocks {
		value := strings.TrimSpace(block)
		if value == "" || strings.HasPrefix(value, "```") || strings.HasPrefix(value, "~~~") || strings.HasPrefix(value, "|") || strings.HasPrefix(value, "> 来源") {
			continue
		}
		plain := strings.TrimSpace(plainText(value))
		if utf8.RuneCountInString(plain) >= 24 {
			return plain
		}
	}
	return ""
}

func compileWhyItMatters(difference, title string) string {
	plain := strings.TrimSpace(plainText(difference))
	if index := strings.Index(plain, "面试官考的是"); index >= 0 {
		plain = strings.TrimSpace(plain[:index])
	}
	plain = strings.TrimPrefix(plain, "差距在哪：")
	plain = strings.TrimSpace(plain)
	if plain == "" {
		return "掌握“" + title + "”有助于从概念记忆进一步走向可解释、可落地的工程判断。"
	}
	return truncateRunes(plain, 280)
}

func compileMisconceptions(beginner, title string) []string {
	plain := cleanQuotedAnswer(plainText(beginner))
	if plain == "" {
		return []string{"只记住“" + title + "”的名词定义，却无法解释其工作机制和适用边界。"}
	}
	return []string{"常见但不完整的理解：“" + truncateRunes(plain, 180) + "”"}
}

func extractBoundaryStatements(markdown string) []string {
	plain := plainText(markdown)
	parts := splitSentences(plain)
	keywords := []string{"边界", "局限", "不能", "不等于", "并不是", "注意", "风险", "前提", "缺点", "不适合"}
	result := make([]string, 0, 4)
	for _, sentence := range parts {
		for _, keyword := range keywords {
			if strings.Contains(sentence, keyword) {
				result = appendUniqueString(result, truncateRunes(sentence, 200))
				break
			}
		}
		if len(result) >= 4 {
			break
		}
	}
	return result
}

func compileExample(sections []assessment.LearningSection, expert string) string {
	for _, section := range sections {
		if containsAny(section.Title, "示例", "案例", "实践", "落地", "项目") {
			return truncateMarkdown(section.Content, 1000)
		}
	}
	for _, sentence := range splitSentences(plainText(expert)) {
		if containsAny(sentence, "例如", "比如", "举例") {
			return truncateRunes(sentence, 320)
		}
	}
	return ""
}

func compileLearningGoals(title string, sections []assessment.LearningSection, hasBoundaries bool) []string {
	result := []string{"能够用自己的语言解释“" + title + "”的核心含义"}
	for _, section := range sections {
		if section.Title == "核心原理" || containsAny(section.Title, "总结", "差距") {
			continue
		}
		result = appendUniqueString(result, "能够说明“"+truncateRunes(section.Title, 36)+"”")
		if len(result) >= 3 {
			break
		}
	}
	if hasBoundaries {
		result = appendUniqueString(result, "能够判断该知识点的适用条件和失效边界")
	}
	return result
}

func inferPrerequisites(topic, title, content string) []string {
	value := strings.ToLower(topic + " " + title + " " + content)
	rules := []struct {
		keywords []string
		name     string
	}{
		{[]string{"rag", "检索增强", "embedding", "向量"}, "大模型与信息检索基础"},
		{[]string{"multi-agent", "多 agent", "多智能体"}, "单 Agent 执行循环与工具调用"},
		{[]string{"memory", "记忆", "context engineering", "上下文工程"}, "大模型上下文窗口基础"},
		{[]string{"harness", "agent loop", "智能体"}, "LLM Agent 与 Tool Calling 基础"},
		{[]string{"eval", "评测", "judge", "评分"}, "大模型结构化输出基础"},
	}
	result := make([]string, 0, 2)
	for _, rule := range rules {
		if containsAny(value, rule.keywords...) {
			result = appendUniqueString(result, rule.name)
		}
		if len(result) >= 2 {
			break
		}
	}
	return result
}

func compileQuickChecks(title string, boundaries []string) []string {
	checks := []string{
		"不用背诵原文，你能否用两三句话解释“" + title + "”？",
		"它主要解决什么问题？请给出一个具体使用场景。",
	}
	if len(boundaries) > 0 {
		checks = append(checks, "它在什么条件下可能失效或不适合使用？")
	} else {
		checks = append(checks, "如果把它用于真实项目，你会如何验证效果？")
	}
	return checks
}

func stripSourceMetadata(markdown string) string {
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	result := make([]string, 0, len(lines))
	inSource := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "> 来源") || strings.HasPrefix(trimmed, "**来源") {
			inSource = true
			continue
		}
		if inSource && strings.HasPrefix(trimmed, ">") {
			continue
		}
		inSource = false
		if learningMarker.MatchString(line) || isThematicBreak(line) {
			continue
		}
		result = append(result, line)
	}
	return strings.TrimSpace(strings.Join(result, "\n"))
}

func splitSentences(value string) []string {
	return strings.FieldsFunc(value, func(r rune) bool {
		return r == '。' || r == '！' || r == '？' || r == '\n'
	})
}

func truncateMarkdown(value string, limit int) string {
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	return strings.TrimSpace(string([]rune(value)[:limit])) + "…"
}

func cleanQuotedAnswer(value string) string {
	return strings.Trim(strings.TrimSpace(value), "“”\"'‘’：:")
}

func containsAny(value string, keywords ...string) bool {
	for _, keyword := range keywords {
		if strings.Contains(value, keyword) {
			return true
		}
	}
	return false
}

func appendUniqueString(values []string, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return values
	}
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func markdownList(values []string) string {
	lines := make([]string, 0, len(values))
	for _, value := range values {
		lines = append(lines, "- "+value)
	}
	return strings.Join(lines, "\n")
}

func numberedMarkdownList(values []string) string {
	lines := make([]string, 0, len(values))
	for index, value := range values {
		lines = append(lines, fmt.Sprintf("%d. %s", index+1, value))
	}
	return strings.Join(lines, "\n")
}
