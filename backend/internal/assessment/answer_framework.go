package assessment

import "strings"

const answerFrameworkTemplateVersion = "1.0.0"

type frameworkTemplate struct {
	typeName           string
	name               string
	memoryFormula      string
	steps              []AnswerFrameworkStep
	fillableTemplate   string
	shortVersion       string
	followUpDirections []string
}

func buildAnswerFramework(question Question, point KnowledgePoint, evaluation Evaluation) AnswerFramework {
	template := selectFrameworkTemplate(question.Text, point)
	return AnswerFramework{
		Type: template.typeName, Name: template.name, MemoryFormula: template.memoryFormula,
		Steps:            append([]AnswerFrameworkStep{}, template.steps...),
		PersonalizedGaps: personalizedFrameworkGaps(evaluation),
		FillableTemplate: template.fillableTemplate, ShortVersion: template.shortVersion,
		FollowUpDirections: append([]string{}, template.followUpDirections...),
		TemplateVersion:    answerFrameworkTemplateVersion,
	}
}

func selectFrameworkTemplate(question string, point KnowledgePoint) frameworkTemplate {
	value := strings.ToLower(strings.Join([]string{question, point.Title, point.TopicName}, " "))
	switch {
	case containsFrameworkKeyword(value, "超时", "timeout", "延迟", "latency", "重试"):
		return timeoutFramework()
	case containsFrameworkKeyword(value, "失败", "故障", "异常", "崩溃", "恢复", "error", "incident"):
		return incidentFramework()
	case containsFrameworkKeyword(value, "安全", "注入", "攻击", "越权", "权限", "泄露", "prompt injection"):
		return securityFramework()
	case containsFrameworkKeyword(value, "评测", "评价", "指标", "验证效果", "benchmark", "judge", "eval"):
		return evaluationFramework()
	case containsFrameworkKeyword(value, "选型", "取舍", "权衡", "对比", "为什么选择", "trade-off", "tradeoff"):
		return tradeoffFramework()
	case containsFrameworkKeyword(value, "项目", "实践", "你做过", "落地经历", "负责"):
		return projectFramework()
	case containsFrameworkKeyword(value, "设计", "架构", "如何实现", "怎么实现", "系统", "编排", "workflow"):
		return architectureFramework()
	default:
		return conceptFramework()
	}
}

func personalizedFrameworkGaps(evaluation Evaluation) []string {
	result := make([]string, 0, 5)
	for _, factualError := range evaluation.FactualErrors {
		result = appendUnique(result, "先修正事实偏差："+factualError)
	}
	for _, gap := range evaluation.Gaps {
		result = appendUnique(result, gap)
	}
	if evaluation.Correctness < 3 && len(evaluation.FactualErrors) == 0 {
		result = appendUnique(result, "先给出明确且正确的核心结论，避免从细节直接展开。")
	}
	if evaluation.Completeness < 3 {
		result = appendUnique(result, "补齐完整处理链路，不要只描述其中一个环节。")
	}
	if evaluation.Depth < 3 {
		result = appendUnique(result, "补充方案背后的原因、边界和失败后的处理。")
	}
	if evaluation.Specificity < 3 {
		result = appendUnique(result, "增加一个具体工程例子、配置或可观测指标。")
	}
	if len(result) == 0 {
		result = append(result, "当前回答结构较完整，可以进一步压缩表述并突出关键取舍。")
	}
	if len(result) > 5 {
		result = result[:5]
	}
	return result
}

func conceptFramework() frameworkTemplate {
	return frameworkTemplate{
		typeName: "concept_explanation", name: "概念解释模板", memoryFormula: "定义 → 动机 → 机制 → 示例 → 边界",
		steps: []AnswerFrameworkStep{
			{Title: "先给定义", Prompt: "用一两句话说明它是什么，并点明责任边界。"},
			{Title: "说明动机", Prompt: "解释它要解决什么问题，以及为什么已有方案不够。"},
			{Title: "展开机制", Prompt: "按组成部分或执行流程说明它怎样工作。"},
			{Title: "给出示例", Prompt: "用一个真实工程场景说明如何落地。"},
			{Title: "补充边界", Prompt: "说明它不是什么、何时不适用，以及主要风险。"},
		},
		fillableTemplate:   "【概念】本质上是【一句话定义】。它主要解决【问题】，核心机制包括【机制一、机制二、机制三】。例如在【场景】中，可以通过【做法】落地。但它不等于【相似概念】，在【边界条件】下需要谨慎使用。",
		shortVersion:       "先用一句话定义概念，再用三点说明动机、机制和边界，最后补一个工程例子。",
		followUpDirections: []string{"它和相似概念有什么区别？", "什么时候不应该使用它？", "如何验证它在项目中确实有效？"},
	}
}

func architectureFramework() frameworkTemplate {
	return frameworkTemplate{
		typeName: "architecture_design", name: "系统设计模板", memoryFormula: "目标约束 → 模块 → 数据流 → 可靠性 → 取舍指标",
		steps: []AnswerFrameworkStep{
			{Title: "明确目标和约束", Prompt: "先说明业务目标、规模、延迟、一致性和成本要求。"},
			{Title: "拆分核心模块", Prompt: "给出模块职责和清晰边界。"},
			{Title: "串联数据流", Prompt: "按一次请求或任务的生命周期说明数据怎样流动。"},
			{Title: "补齐可靠性", Prompt: "说明失败、超时、重试、幂等、恢复和降级机制。"},
			{Title: "说明取舍和验证", Prompt: "解释为什么这样设计，并给出容量、延迟、成功率等指标。"},
		},
		fillableTemplate:   "这个系统的目标是【目标】，约束包括【规模/延迟/一致性/成本】。我会拆成【模块列表】，主链路是【数据流】。对【关键失败点】使用【幂等/重试/检查点/降级】保证可靠性。选择该方案而不是【备选方案】的原因是【取舍】，最后通过【指标】验证。",
		shortVersion:       "先讲目标和约束，再讲模块与数据流，最后补可靠性、技术取舍和验证指标。",
		followUpDirections: []string{"系统的单点故障在哪里？", "容量扩大十倍后哪里先成为瓶颈？", "如何做灰度发布和故障恢复？"},
	}
}

func incidentFramework() frameworkTemplate {
	return frameworkTemplate{
		typeName: "incident_response", name: "Agent 失败处理模板", memoryFormula: "分类 → 定位 → 止损 → 恢复 → 降级 → 预防 → 指标",
		steps: []AnswerFrameworkStep{
			{Title: "分类失败", Prompt: "区分模型、工具、工作流、数据和基础设施失败。"},
			{Title: "检测与定位", Prompt: "说明错误码、Trace、状态机和日志怎样定位失败节点。"},
			{Title: "即时止损", Prompt: "停止继续扩散，取消下游操作并保护已经产生的状态。"},
			{Title: "恢复执行", Prompt: "对可恢复错误有限重试，依赖幂等键和 Checkpoint 恢复。"},
			{Title: "降级与接管", Prompt: "重试耗尽后切换模型、替代工具或人工接管。"},
			{Title: "预防和度量", Prompt: "把失败样本加入评测集，并监控失败率、恢复率和接管率。"},
		},
		fillableTemplate:   "我会先把失败分为【模型/工具/工作流/数据/基础设施】几类，通过【错误码、Trace、状态】定位失败节点。对于【可恢复错误】执行有限重试，并用【幂等键/Checkpoint】避免副作用；对于不可恢复错误进入【降级或人工接管】。最后把失败样本加入【评测集】，持续监控【失败率、恢复率、人工接管率】。",
		shortVersion:       "先分类和定位失败，再说明止损、幂等恢复、降级接管，最后给出预防措施和监控指标。",
		followUpDirections: []string{"哪些失败允许自动重试？", "如何避免重复执行产生副作用？", "怎样从中断位置恢复而不是从头开始？"},
	}
}

func timeoutFramework() frameworkTemplate {
	return frameworkTemplate{
		typeName: "timeout_retry", name: "超时与重试模板", memoryFormula: "分层 → 预算 → 重试 → 幂等 → 异步 → 降级 → 监控",
		steps: []AnswerFrameworkStep{
			{Title: "定位超时层级", Prompt: "区分模型、工具、单个 Step、整场任务和 HTTP 请求超时。"},
			{Title: "分配时间预算", Prompt: "从总任务预算向下分配子预算，避免单步耗尽全部时间。"},
			{Title: "限定重试条件", Prompt: "只有网络抖动、限流等可恢复错误才重试，并使用退避和抖动。"},
			{Title: "保证幂等与取消", Prompt: "写操作使用幂等键，超时后传播取消信号并处理未知结果。"},
			{Title: "异步化长任务", Prompt: "长任务返回任务 ID，由队列执行并让前端查询状态。"},
			{Title: "降级和监控", Prompt: "准备缓存、备用模型或人工处理，并监控 P95/P99 和超时率。"},
		},
		fillableTemplate:   "我会先判断超时发生在【模型/工具/Step/整场任务】哪一层，再从【总预算】分配子预算。只有【可恢复错误】才按【退避策略】重试，写操作必须携带【幂等键】。超过单次请求时限的任务改为【异步任务 + 状态查询】，重试耗尽后使用【降级方案】，并监控【超时率、P95/P99、重试次数】。",
		shortVersion:       "先区分超时层级和时间预算，再说明有条件重试、幂等取消、异步化、降级和延迟指标。",
		followUpDirections: []string{"调用超时后如何判断服务端是否已经成功？", "重试风暴怎么避免？", "总预算和各步骤预算如何分配？"},
	}
}

func tradeoffFramework() frameworkTemplate {
	return frameworkTemplate{
		typeName: "technology_tradeoff", name: "技术选型模板", memoryFormula: "需求 → 候选 → 维度 → 决策 → 代价 → 验证",
		steps: []AnswerFrameworkStep{
			{Title: "明确需求", Prompt: "说明规模、性能、可靠性、团队和成本约束。"},
			{Title: "列出候选", Prompt: "给出至少两个可行方案，不制造虚假二选一。"},
			{Title: "按维度比较", Prompt: "从能力、复杂度、成本、生态和运维等维度比较。"},
			{Title: "给出决策", Prompt: "结合当前阶段选择方案，并说明关键原因。"},
			{Title: "承认代价", Prompt: "说明被选择方案的缺点、风险和未来切换条件。"},
			{Title: "验证选择", Prompt: "通过压测、试点、成本和稳定性指标验证。"},
		},
		fillableTemplate:   "在【业务约束】下，我比较了【方案 A】和【方案 B】。核心维度是【性能、可靠性、复杂度、成本】。当前选择【方案】是因为【主要原因】，代价是【缺点】。当【规模或条件】变化时会重新评估，并通过【实验或指标】验证选择。",
		shortVersion:       "先讲需求约束，再比较候选方案，明确当前选择、付出的代价和未来切换条件。",
		followUpDirections: []string{"为什么不用另一个方案？", "什么条件下你会推翻当前选择？", "这个选择如何通过数据验证？"},
	}
}

func securityFramework() frameworkTemplate {
	return frameworkTemplate{
		typeName: "security_defense", name: "安全防护模板", memoryFormula: "威胁 → 边界 → 预防 → 检测 → 响应 → 验证",
		steps: []AnswerFrameworkStep{
			{Title: "定义威胁", Prompt: "说明攻击者、入口、资产和可能造成的影响。"},
			{Title: "划分信任边界", Prompt: "区分系统指令、用户输入、检索内容和工具结果。"},
			{Title: "代码层预防", Prompt: "使用权限、白名单、参数校验和最小能力，而不是只写 Prompt。"},
			{Title: "检测与响应", Prompt: "记录风险信号，拒绝危险执行并支持审计和人工审批。"},
			{Title: "持续验证", Prompt: "用对抗用例、越权测试和安全指标验证防线。"},
		},
		fillableTemplate:   "威胁来自【入口】，攻击目标是【资产】。我会先划分【信任边界】，再通过【权限/白名单/schema/隔离】在代码层拦截；运行时检测【风险信号】并执行【拒绝、降级或人工审批】。最后使用【对抗用例和指标】持续验证，同时承认【剩余风险】。",
		shortVersion:       "先定义威胁与信任边界，再讲代码层预防、运行时检测、响应审计和对抗验证。",
		followUpDirections: []string{"为什么不能只依赖 Prompt？", "检索到的网页内容属于什么信任级别？", "怎样验证越权操作一定会被拦截？"},
	}
}

func evaluationFramework() frameworkTemplate {
	return frameworkTemplate{
		typeName: "evaluation_design", name: "效果评测模板", memoryFormula: "目标 → 数据集 → 指标 → 基线 → 误差 → 线上监控",
		steps: []AnswerFrameworkStep{
			{Title: "定义评测目标", Prompt: "先说明要验证哪种能力和不可接受的失败。"},
			{Title: "构建数据集", Prompt: "覆盖正常、边界、对抗和真实失败样本。"},
			{Title: "选择指标", Prompt: "结合确定性指标、人工标注和 LLM Judge，避免单一分数。"},
			{Title: "建立基线", Prompt: "固定模型、Prompt、知识库和数据版本做可重复对比。"},
			{Title: "误差分析", Prompt: "按失败类型分桶，而不是只看平均分。"},
			{Title: "线上闭环", Prompt: "监控质量、延迟、成本和人工接管率，并回流失败样本。"},
		},
		fillableTemplate:   "评测目标是【能力】，不可接受的失败包括【失败类型】。数据集覆盖【正常/边界/对抗/线上失败】，指标使用【确定性指标 + 人工/LLM Judge】。我会固定【模型、Prompt、知识库版本】与基线比较，并按【错误类型】做分析；上线后继续监控【质量、延迟、成本】并回流失败样本。",
		shortVersion:       "先定义能力目标，再说明数据集、指标和基线，最后补误差分析与线上反馈闭环。",
		followUpDirections: []string{"LLM Judge 偏差如何校准？", "评测集如何避免数据泄漏？", "离线指标和线上效果不一致怎么办？"},
	}
}

func projectFramework() frameworkTemplate {
	return frameworkTemplate{
		typeName: "project_experience", name: "项目经历模板", memoryFormula: "背景 → 责任 → 难点 → 决策 → 结果 → 复盘",
		steps: []AnswerFrameworkStep{
			{Title: "交代背景", Prompt: "说明业务目标、用户和当时存在的问题。"},
			{Title: "明确个人责任", Prompt: "区分团队工作和自己负责的设计、编码与推动。"},
			{Title: "突出关键难点", Prompt: "选择一两个真正困难且有技术判断的问题。"},
			{Title: "说明方案和取舍", Prompt: "解释候选方案、最终决策和付出的代价。"},
			{Title: "给出结果证据", Prompt: "使用可核验的质量、性能、成本或业务指标。"},
			{Title: "补充反思", Prompt: "说明失败、局限和下一步改进。"},
		},
		fillableTemplate:   "项目背景是【问题和目标】，我主要负责【个人职责】。最大的难点是【难点】，比较【候选方案】后选择【方案】，因为【取舍】。最终通过【测试/上线/指标】得到【结果】。不足是【局限】，如果重做我会【改进】。",
		shortVersion:       "按背景、个人职责、难点、方案取舍、量化结果和复盘组织，不要只罗列技术栈。",
		followUpDirections: []string{"其中哪部分是你独立完成的？", "指标口径如何计算？", "如果重做一次会改变什么？"},
	}
}

func containsFrameworkKeyword(value string, keywords ...string) bool {
	for _, keyword := range keywords {
		if strings.Contains(value, keyword) {
			return true
		}
	}
	return false
}
