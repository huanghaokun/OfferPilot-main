'use client';

import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { AlertTriangle, Bell, BookOpen, Brain, CheckCircle2, Clock3, Database, ExternalLink, Globe2, Lightbulb, ListChecks, Loader2, RefreshCw, Search, Send, Sparkles, Target } from 'lucide-react';
import { assessmentClient } from '@/lib/assessment-client';
import { ragClient } from '@/lib/rag-client';
import type { AssessmentAutomation, AssessmentDifficulty, AssessmentSession, AssessmentTopic, KnowledgeEvaluation, KnowledgePoint, LearningCard } from '@/types/assessment';
import type { RAGRetrievalHit, RAGRetrievalMode, RAGSource, RAGSyncJob } from '@/types/rag';

const CLIENT_KEY = 'offerpilot.assessment.client-session.v1';
const ANSWER_KEY_PREFIX = 'offerpilot.assessment.answer-id.v1';
const ROUND_KEY_PREFIX = 'offerpilot.assessment.round.v1';
const ROUND_TOPIC_KEY_PREFIX = 'offerpilot.assessment.round-topic.v1';

export function AssessmentView() {
  const [clientId, setClientId] = useState('');
  const [clientTopicId, setClientTopicId] = useState('');
  const [date] = useState(() => localDate());
  const [topics, setTopics] = useState<AssessmentTopic[]>([]);
  const [topicId, setTopicId] = useState('');
  const [difficulty, setDifficulty] = useState<AssessmentDifficulty>('medium');
  const [point, setPoint] = useState<KnowledgePoint | null>(null);
  const [session, setSession] = useState<AssessmentSession | null>(null);
  const [answer, setAnswer] = useState('');
  const [feedback, setFeedback] = useState<KnowledgeEvaluation | null>(null);
  const [loading, setLoading] = useState(true);
  const [working, setWorking] = useState(false);
  const [error, setError] = useState('');
  const [automation, setAutomation] = useState<AssessmentAutomation | null>(null);
  const [scheduleTime, setScheduleTime] = useState('09:00');
  const [automationWorking, setAutomationWorking] = useState(false);

  useEffect(() => {
    let stored = window.localStorage.getItem(CLIENT_KEY) ?? '';
    if (!stored) {
      stored = crypto.randomUUID();
      window.localStorage.setItem(CLIENT_KEY, stored);
    }
    const round = Number.parseInt(window.localStorage.getItem(`${ROUND_KEY_PREFIX}:${localDate()}`) ?? '0', 10) || 0;
    const roundTopic = window.localStorage.getItem(`${ROUND_TOPIC_KEY_PREFIX}:${localDate()}`) ?? '';
    setClientId(round > 0 ? `${stored}:round:${round}` : stored);
    setClientTopicId(roundTopic);
  }, []);

  const loadToday = useCallback(async (activeClientId: string, selectedTopic = '') => {
    setLoading(true);
    setError('');
    try {
      const [availableTopics, today, automationState] = await Promise.all([
        assessmentClient.topics(), assessmentClient.today(activeClientId, date, selectedTopic),
        assessmentClient.automation(baseClientId(activeClientId), date),
      ]);
      setTopics(availableTopics);
      setPoint(today.knowledgePoint);
      setTopicId(today.knowledgePoint.topicId);
      setSession(today.session ?? null);
      setAnswer('');
      setFeedback(today.session?.state === 'completed' ? (today.session.evaluation ?? null) : null);
      setAutomation(automationState);
      if (automationState.schedule) {
        setScheduleTime(`${String(automationState.schedule.hour).padStart(2, '0')}:${String(automationState.schedule.minute).padStart(2, '0')}`);
      }
    } catch (requestError) {
      setError((requestError as Error).message);
    } finally {
      setLoading(false);
    }
  }, [date]);

  useEffect(() => {
    if (clientId) void loadToday(clientId, clientTopicId);
  }, [clientId, clientTopicId, loadToday]);

  async function changeTopic(nextTopic: string) {
    setTopicId(nextTopic);
    if (!session && clientId) setClientTopicId(nextTopic);
  }

  function advanceKnowledgePoint() {
    if (!topics.length) return;
    const currentIndex = topics.findIndex((topic) => topic.id === point?.topicId);
    const nextTopic = topics[(currentIndex + 1 + topics.length) % topics.length]?.id ?? '';
    const roundKey = `${ROUND_KEY_PREFIX}:${date}`;
    const nextRound = (Number.parseInt(window.localStorage.getItem(roundKey) ?? '0', 10) || 0) + 1;
    const baseClientId = window.localStorage.getItem(CLIENT_KEY) ?? crypto.randomUUID();
    window.localStorage.setItem(CLIENT_KEY, baseClientId);
    window.localStorage.setItem(roundKey, String(nextRound));
    window.localStorage.setItem(`${ROUND_TOPIC_KEY_PREFIX}:${date}`, nextTopic);
    setSession(null);
    setFeedback(null);
    setAnswer('');
    setTopicId(nextTopic);
    setClientTopicId(nextTopic);
    setClientId(`${baseClientId}:round:${nextRound}`);
  }

  async function startAssessment() {
    if (!clientId || !point || working) return;
    setWorking(true);
    setError('');
    try {
      const created = await assessmentClient.start({ clientSessionId: clientId, date, topicId: point.topicId, difficulty });
      setSession(created);
      setFeedback(created.state === 'completed' ? (created.evaluation ?? null) : null);
    } catch (requestError) {
      setError((requestError as Error).message);
    } finally {
      setWorking(false);
    }
  }

  async function submitAnswer() {
    if (!session || !answer.trim() || working) return;
    setWorking(true);
    setError('');
    const key = `${ANSWER_KEY_PREFIX}:${session.assessmentId}:${session.question.id}`;
    let clientAnswerId = window.localStorage.getItem(key) ?? '';
    if (!clientAnswerId) {
      clientAnswerId = crypto.randomUUID();
      window.localStorage.setItem(key, clientAnswerId);
    }
    try {
      const result = await assessmentClient.answer({
        assessmentId: session.assessmentId, questionId: session.question.id,
        clientAnswerId, text: answer.trim(),
      });
      setSession(await assessmentClient.snapshot(session.assessmentId));
      setFeedback(result.evaluation);
      setAnswer('');
    } catch (requestError) {
      setError((requestError as Error).message);
    } finally {
      setWorking(false);
    }
  }

  async function saveSchedule(enabled = true) {
    if (!clientId || automationWorking) return;
    const [hourText, minuteText] = scheduleTime.split(':');
    setAutomationWorking(true);
    setError('');
    try {
      setAutomation(await assessmentClient.configureSchedule({
        clientSessionId: baseClientId(clientId),
        hour: Number.parseInt(hourText || '9', 10),
        minute: Number.parseInt(minuteText || '0', 10),
        timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'Asia/Shanghai',
        enabled,
      }));
    } catch (requestError) {
      setError((requestError as Error).message);
    } finally {
      setAutomationWorking(false);
    }
  }

  async function runScheduleNow() {
    if (!clientId || automationWorking) return;
    setAutomationWorking(true);
    setError('');
    try {
      setAutomation(await assessmentClient.runScheduleNow(baseClientId(clientId), date));
    } catch (requestError) {
      setError((requestError as Error).message);
    } finally {
      setAutomationWorking(false);
    }
  }

  async function acknowledgeNotification(notificationId: string) {
    if (!clientId || automationWorking) return;
    setAutomationWorking(true);
    try {
      setAutomation(await assessmentClient.acknowledgeNotification(baseClientId(clientId), notificationId));
    } catch (requestError) {
      setError((requestError as Error).message);
    } finally {
      setAutomationWorking(false);
    }
  }

  const selectedTopic = useMemo(() => topics.find((topic) => topic.id === topicId), [topics, topicId]);

  async function refreshTopics() {
    try {
      setTopics(await assessmentClient.topics());
    } catch {
      // Source management reports its own error; keep the current assessment usable.
    }
  }

  if (loading) return <CenteredStatus icon={<Loader2 className="animate-spin" />} text="正在准备今日知识点…" />;

  return (
    <div className="flex-1 overflow-y-auto bg-slate-50/60 px-4 py-6">
      <div className="mx-auto max-w-5xl space-y-5">
        <AutomationPanel
          value={automation}
          scheduleTime={scheduleTime}
          working={automationWorking}
          onScheduleTime={setScheduleTime}
          onSave={() => void saveSchedule(true)}
          onToggle={(enabled) => void saveSchedule(enabled)}
          onRunNow={() => void runScheduleNow()}
          onAcknowledge={(id) => void acknowledgeNotification(id)}
        />
        <KnowledgeSourcePanel onCatalogChanged={() => void refreshTopics()} />
        <section className="overflow-hidden rounded-2xl border border-slate-200 bg-white shadow-card">
          <div className="border-b border-slate-100 bg-gradient-to-r from-emerald-50 to-cyan-50 px-6 py-5">
            <div className="flex flex-wrap items-start justify-between gap-4">
              <div>
                <div className="mb-2 flex items-center gap-2 text-xs font-semibold uppercase tracking-wider text-emerald-700">
                  <Sparkles size={14} /> 每日知识 · {date}
                </div>
                <h2 className="text-2xl font-bold text-slate-900">{point?.title ?? '暂无知识点'}</h2>
                <p className="mt-1 text-sm text-slate-500">{point?.topicName}</p>
              </div>
              {!session && (
                <div className="flex flex-wrap gap-2">
                  <select value={topicId} onChange={(event) => void changeTopic(event.target.value)} className="rounded-lg border border-slate-200 bg-white px-3 py-2 text-sm">
                    {topics.map((topic) => <option key={topic.id} value={topic.id}>{topic.name}</option>)}
                  </select>
                  <select value={difficulty} onChange={(event) => setDifficulty(event.target.value as AssessmentDifficulty)} className="rounded-lg border border-slate-200 bg-white px-3 py-2 text-sm">
                    <option value="easy">基础</option><option value="medium">进阶</option><option value="hard">挑战</option>
                  </select>
                </div>
              )}
            </div>
          </div>
          <div className="px-6 py-6">
            {point ? (
              point.learningCard ? <LearningCardView card={point.learningCard} /> : (
                <MarkdownContent>{point.learningContent}</MarkdownContent>
              )
            ) : <p className="text-sm text-slate-500">知识库中没有可用内容。</p>}
            <div className="mt-5 flex flex-wrap items-center justify-between gap-3 border-t border-slate-100 pt-4 text-xs text-slate-400">
              <span>来源：{point?.source}</span>
              {!session && point && (
                <button onClick={startAssessment} disabled={working} className="flex items-center gap-2 rounded-xl bg-accent px-5 py-2.5 text-sm font-semibold text-white shadow-sm disabled:opacity-50">
                  {working ? <Loader2 size={16} className="animate-spin" /> : <Brain size={16} />} 我已学习，开始答题
                </button>
              )}
            </div>
          </div>
        </section>

        {session && (
          <section className="rounded-2xl border border-slate-200 bg-white p-6 shadow-card">
            <div className="mb-4 flex items-center justify-between">
              <div className="flex items-center gap-2 text-sm font-semibold text-slate-800"><BookOpen size={17} className="text-accent" /> 今日测验</div>
              <div className="flex items-center gap-2">
                <span className="text-xs text-slate-400">{session.progress.answered} / {session.progress.total} 已完成</span>
                <span className="rounded-full bg-slate-100 px-3 py-1 text-xs text-slate-500">{difficultyLabel(session.difficulty)}</span>
              </div>
            </div>
            {feedback ? (
              <ResultPanel
                session={session}
                result={feedback}
                onNext={session.state === 'awaiting_answer' ? () => setFeedback(null) : undefined}
                onNextKnowledge={session.state === 'completed' ? advanceKnowledgePoint : undefined}
              />
            ) : session.state === 'awaiting_answer' ? (
              <>
                <div className="mb-2 flex items-center gap-2">
                  <span className={`rounded-full px-2.5 py-1 text-xs font-semibold ${questionKindClass(session.question.kind)}`}>{questionKindLabel(session.question.kind)}</span>
                  {session.question.parentId && <span className="text-xs text-slate-400">根据上一题表现动态生成</span>}
                </div>
                <h3 className="text-lg font-semibold leading-8 text-slate-900">第 {session.progress.current} 题：{session.question.text}</h3>
              <div className="mt-5 space-y-3">
                <textarea value={answer} onChange={(event) => setAnswer(event.target.value)} rows={7} maxLength={20000} placeholder="用自己的语言回答，可以说明原理、适用条件和例子…" className="w-full resize-y rounded-xl border border-slate-200 p-4 text-sm leading-7 outline-none transition focus:border-accent focus:ring-2 focus:ring-accent/10" />
                <div className="flex justify-end">
                  <button onClick={submitAnswer} disabled={working || !answer.trim()} className="flex items-center gap-2 rounded-xl bg-primary px-5 py-2.5 text-sm font-semibold text-white disabled:opacity-50">
                    {working ? <Loader2 size={16} className="animate-spin" /> : <Send size={16} />} 提交并评分
                  </button>
                </div>
              </div>
              </>
            ) : session.evaluation && <ResultPanel session={session} result={session.evaluation} onNextKnowledge={advanceKnowledgePoint} />}
          </section>
        )}

        {error && (
          <div className="flex items-center justify-between rounded-xl border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-700">
            <span>{error}</span>
            <button onClick={() => void loadToday(clientId, topicId)} className="flex items-center gap-1 font-medium"><RefreshCw size={14} /> 重试</button>
          </div>
        )}

        {!session && selectedTopic && <p className="text-center text-xs text-slate-400">{selectedTopic.description}</p>}
      </div>
    </div>
  );
}

function KnowledgeSourcePanel({ onCatalogChanged }: { onCatalogChanged: () => void }) {
  const [sources, setSources] = useState<RAGSource[]>([]);
  const [available, setAvailable] = useState<boolean | null>(null);
  const [working, setWorking] = useState(false);
  const [message, setMessage] = useState('');
  const [name, setName] = useState('');
  const [url, setURL] = useState('');
  const [tags, setTags] = useState('agent,interview');
  const [query, setQuery] = useState('');
  const [mode, setMode] = useState<RAGRetrievalMode>('hybrid');
  const [hits, setHits] = useState<RAGRetrievalHit[]>([]);
  const [jobs, setJobs] = useState<Record<string, RAGSyncJob>>({});

  const refresh = useCallback(async () => {
    try {
      const [health, nextSources] = await Promise.all([ragClient.health(), ragClient.sources()]);
      setAvailable(health.status === 'ready');
      setSources(nextSources);
      setMessage('');
    } catch (requestError) {
      setAvailable(false);
      setMessage((requestError as Error).message);
    }
  }, []);

  useEffect(() => { void refresh(); }, [refresh]);

  async function createSource() {
    if (!name.trim() || !url.trim() || working) return;
    setWorking(true);
    setMessage('');
    try {
      const created = await ragClient.createSource({
        name: name.trim(), url: url.trim(),
        tags: tags.split(',').map((item) => item.trim()).filter(Boolean),
        syncIntervalMinutes: 1440,
      });
      setName('');
      setURL('');
      await refresh();
      setMessage('知识源已登记，正在抓取、清洗和建立索引。');
      await syncSource(created.id);
    } catch (requestError) {
      setMessage((requestError as Error).message);
    } finally {
      setWorking(false);
    }
  }

  async function syncSource(sourceId: string) {
    setWorking(true);
    setMessage('');
    try {
      let job = await ragClient.syncSource(sourceId);
      setJobs((current) => ({ ...current, [sourceId]: job }));
      for (let attempt = 0; attempt < 60 && ['queued', 'running'].includes(job.status); attempt += 1) {
        await wait(1000);
        job = await ragClient.syncJob(job.id);
        setJobs((current) => ({ ...current, [sourceId]: job }));
      }
      if (job.status === 'succeeded' || job.status === 'unchanged') {
        setMessage(job.status === 'succeeded' ? `同步完成：生成 ${job.chunk_count} 个知识块。` : '网页内容没有变化，继续使用当前索引。');
        await refresh();
        onCatalogChanged();
      } else if (job.status === 'failed') {
        setMessage(job.error || '知识源同步失败。');
      } else {
        setMessage('同步仍在后台运行，稍后可刷新状态。');
      }
    } catch (requestError) {
      setMessage((requestError as Error).message);
    } finally {
      setWorking(false);
    }
  }

  async function retrieve() {
    if (!query.trim() || working) return;
    setWorking(true);
    setMessage('');
    try {
      const result = await ragClient.retrieve(query.trim(), mode);
      setHits(result);
      if (!result.length) setMessage('没有找到相关知识块，可以换一种表达或先同步更多来源。');
    } catch (requestError) {
      setMessage((requestError as Error).message);
    } finally {
      setWorking(false);
    }
  }

  return (
    <details className="rounded-2xl border border-cyan-100 bg-white shadow-card">
      <summary className="cursor-pointer list-none px-5 py-4 marker:hidden">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <div className="flex items-center gap-2 text-sm font-semibold text-slate-900"><Database size={17} className="text-cyan-700" /> 持续知识库 · 抓取、清洗与检索</div>
            <p className="mt-1 text-sm leading-6 text-slate-500">同步成功的网页会成为每日知识主题，出题只能引用当前版本的白名单知识块。</p>
          </div>
          <span className={`rounded-full px-3 py-1.5 text-sm font-semibold ${available ? 'bg-emerald-50 text-emerald-700' : available === false ? 'bg-amber-50 text-amber-700' : 'bg-slate-100 text-slate-500'}`}>
            {available ? `${sources.filter((item) => item.current_document_id).length} 个已索引来源` : available === false ? 'RAG 服务未连接' : '正在检查'}
          </span>
        </div>
      </summary>

      <div className="space-y-5 border-t border-cyan-100 px-5 py-5">
        {available === false ? (
          <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-amber-200 bg-amber-50 p-4 text-sm text-amber-900">
            <span>{message || '请先运行 rag-service/scripts/start.ps1，再点击重新连接。'}</span>
            <button onClick={() => void refresh()} className="rounded-lg border border-amber-300 bg-white px-3 py-2 font-semibold">重新连接</button>
          </div>
        ) : (
          <>
            <div className="grid gap-3 lg:grid-cols-[1fr_1.4fr_1fr_auto]">
              <label className="space-y-1 text-sm font-medium text-slate-600"><span>来源名称</span><input value={name} onChange={(event) => setName(event.target.value)} placeholder="例如 Agent 工程指南" className="w-full rounded-xl border border-slate-200 px-3 py-2.5 outline-none focus:border-cyan-400" /></label>
              <label className="space-y-1 text-sm font-medium text-slate-600"><span>公开网页 URL</span><input value={url} onChange={(event) => setURL(event.target.value)} placeholder="https://example.com/guide" className="w-full rounded-xl border border-slate-200 px-3 py-2.5 outline-none focus:border-cyan-400" /></label>
              <label className="space-y-1 text-sm font-medium text-slate-600"><span>分类标签</span><input value={tags} onChange={(event) => setTags(event.target.value)} placeholder="agent,rag" className="w-full rounded-xl border border-slate-200 px-3 py-2.5 outline-none focus:border-cyan-400" /></label>
              <button onClick={() => void createSource()} disabled={working || !name.trim() || !url.trim()} className="self-end rounded-xl bg-cyan-700 px-4 py-2.5 text-sm font-semibold text-white disabled:opacity-50"><Globe2 size={16} className="mr-2 inline" />添加并同步</button>
            </div>

            {sources.length > 0 && (
              <div className="grid gap-3 md:grid-cols-2">
                {sources.map((source) => {
                  const job = jobs[source.id];
                  const syncing = job && ['queued', 'running'].includes(job.status);
                  return (
                    <div key={source.id} className="rounded-xl border border-slate-200 bg-slate-50/60 p-4">
                      <div className="flex items-start justify-between gap-3">
                        <div className="min-w-0"><div className="truncate text-sm font-semibold text-slate-800">{source.name}</div><a href={source.canonical_url || source.url} target="_blank" rel="noreferrer" className="mt-1 flex items-center gap-1 truncate text-sm text-cyan-700">查看原文 <ExternalLink size={13} /></a></div>
                        <button onClick={() => void syncSource(source.id)} disabled={working} className="shrink-0 rounded-lg border border-cyan-200 bg-white px-3 py-2 text-sm font-semibold text-cyan-700 disabled:opacity-50">{syncing ? <Loader2 size={15} className="animate-spin" /> : '重新同步'}</button>
                      </div>
                      <div className="mt-3 flex flex-wrap gap-2 text-sm text-slate-500"><span>版本 {source.version}</span><span>·</span><span>{source.learning_chunk_count ?? 0} 个可学习知识块</span>{(source.filtered_chunk_count ?? 0) > 0 && <span className="text-amber-700">· 已过滤 {source.filtered_chunk_count} 个题目型/低信息块</span>}<span>·</span><span>{source.embedding_model || '待建立向量'}</span>{source.tags.map((tag) => <span key={tag} className="rounded-full bg-white px-2 py-0.5 text-cyan-700">{tag}</span>)}</div>
                      {source.version > 0 && (source.learning_chunk_count ?? 0) === 0 && <p className="mt-2 text-sm leading-6 text-amber-700">这个来源目前只有面试题目，没有可供学习的解释正文，因此不会进入“每日知识”主题；它仍可保留用于题库检索。</p>}
                      {source.error && <p className="mt-2 text-sm text-rose-600">{source.error}</p>}
                    </div>
                  );
                })}
              </div>
            )}

            <div className="rounded-xl border border-slate-200 p-4">
              <div className="mb-3 flex flex-wrap items-center justify-between gap-3"><div><div className="text-sm font-semibold text-slate-800">检索预览</div><p className="mt-1 text-sm text-slate-500">对比关键词、向量和混合召回，检查将要提供给出题 Agent 的证据。</p></div><select value={mode} onChange={(event) => setMode(event.target.value as RAGRetrievalMode)} className="rounded-lg border border-slate-200 bg-white px-3 py-2 text-sm"><option value="hybrid">Hybrid</option><option value="bm25">BM25</option><option value="dense">Dense</option></select></div>
              <div className="flex gap-2"><input value={query} onChange={(event) => setQuery(event.target.value)} onKeyDown={(event) => { if (event.key === 'Enter') void retrieve(); }} placeholder="例如：Agent 工具调用超时后如何恢复？" className="min-w-0 flex-1 rounded-xl border border-slate-200 px-3 py-2.5 text-sm outline-none focus:border-cyan-400" /><button onClick={() => void retrieve()} disabled={working || !query.trim()} className="rounded-xl bg-slate-900 px-4 py-2.5 text-sm font-semibold text-white disabled:opacity-50"><Search size={16} className="mr-2 inline" />检索</button></div>
              {hits.length > 0 && <div className="mt-4 space-y-3">{hits.map((hit, index) => <div key={hit.chunk_id} className="rounded-xl bg-slate-50 p-4"><div className="flex flex-wrap items-center justify-between gap-2"><span className="text-sm font-semibold text-slate-800">{index + 1}. {hit.heading}</span><span className="text-sm text-cyan-700">{hit.source_name} · v{hit.document_version}</span></div><p className="mt-2 line-clamp-3 text-sm leading-6 text-slate-600">{hit.text}</p><div className="mt-2 text-sm text-slate-400">BM25 #{hit.ranks.bm25 ?? '-'} · Dense #{hit.ranks.dense ?? '-'} · RRF {hit.rrf_score.toFixed(4)}</div></div>)}</div>}
            </div>
          </>
        )}
        {message && available !== false && <div className="rounded-xl bg-cyan-50 px-4 py-3 text-sm text-cyan-900">{message}</div>}
      </div>
    </details>
  );
}

function LearningCardView({ card }: { card: LearningCard }) {
  return (
    <div className="space-y-5">
      <div className="rounded-2xl border border-emerald-100 bg-gradient-to-br from-emerald-50 to-cyan-50 p-5">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2 text-sm font-semibold text-emerald-800"><Lightbulb size={17} /> 一句话理解</div>
          <span className="rounded-full bg-white/80 px-3 py-1 text-xs text-emerald-700">预计 {card.estimatedMinutes} 分钟</span>
        </div>
        <p className="mt-3 text-base font-medium leading-8 text-slate-800">{card.summary}</p>
        {card.whyItMatters && <p className="mt-3 border-t border-emerald-100 pt-3 text-sm leading-7 text-slate-600"><span className="font-semibold text-slate-700">为什么重要：</span>{card.whyItMatters}</p>}
      </div>

      <div className="grid gap-4 md:grid-cols-2">
        <div className="rounded-xl border border-slate-200 p-4">
          <div className="mb-3 flex items-center gap-2 text-sm font-semibold text-slate-800"><Target size={16} className="text-emerald-600" /> 学完你应该能够</div>
          <ul className="space-y-2 text-sm leading-6 text-slate-600">{card.learningGoals.map((item, index) => <li key={`${item}-${index}`} className="flex gap-2"><span className="text-emerald-500">✓</span><span>{item}</span></li>)}</ul>
        </div>
        <div className="rounded-xl border border-slate-200 p-4">
          <div className="mb-3 flex items-center gap-2 text-sm font-semibold text-slate-800"><BookOpen size={16} className="text-cyan-600" /> 建议先了解</div>
          {card.prerequisites.length ? <div className="flex flex-wrap gap-2">{card.prerequisites.map((item) => <span key={item} className="rounded-full bg-cyan-50 px-3 py-1.5 text-xs text-cyan-800">{item}</span>)}</div> : <p className="text-sm text-slate-400">无特定前置要求</p>}
        </div>
      </div>

      <div className="space-y-3">
        <div className="flex items-center gap-2 text-sm font-semibold text-slate-800"><ListChecks size={16} className="text-accent" /> 核心内容</div>
        {card.sections.map((section, index) => (
          <details key={`${section.title}-${index}`} open={index === 0} className="group rounded-xl border border-slate-200 bg-white p-4 open:shadow-sm">
            <summary className="cursor-pointer list-none text-sm font-semibold text-slate-800 marker:hidden">{section.title}<span className="float-right text-slate-400 transition group-open:rotate-45">＋</span></summary>
            <div className="mt-4 border-t border-slate-100 pt-4"><MarkdownContent>{section.content}</MarkdownContent></div>
          </details>
        ))}
      </div>

      {card.example && <div className="rounded-xl border border-blue-100 bg-blue-50/60 p-4"><div className="mb-2 text-sm font-semibold text-blue-900">工程示例</div><MarkdownContent>{card.example}</MarkdownContent></div>}

      <div className="grid gap-4 md:grid-cols-2">
        <LearningList title="边界与注意事项" icon={<AlertTriangle size={16} />} items={card.boundaries} tone="amber" empty="暂未提取到明确边界" />
        <LearningList title="常见误区" icon={<Brain size={16} />} items={card.misconceptions} tone="rose" empty="暂未提取到常见误区" />
      </div>

      <div className="rounded-xl border border-violet-100 bg-violet-50/50 p-4">
        <div className="mb-3 text-sm font-semibold text-violet-900">开始答题前，先快速自测</div>
        <ol className="space-y-2 text-sm leading-6 text-slate-700">{card.quickChecks.map((item, index) => <li key={`${item}-${index}`}><span className="mr-2 font-semibold text-violet-600">{index + 1}.</span>{item}</li>)}</ol>
      </div>
    </div>
  );
}

function LearningList({ title, icon, items, tone, empty }: { title: string; icon: ReactNode; items: string[]; tone: 'amber' | 'rose'; empty: string }) {
  const style = tone === 'amber' ? 'border-amber-100 bg-amber-50/50 text-amber-900' : 'border-rose-100 bg-rose-50/50 text-rose-900';
  return <div className={`rounded-xl border p-4 ${style}`}><div className="mb-3 flex items-center gap-2 text-sm font-semibold">{icon}{title}</div>{items.length ? <ul className="space-y-2 text-sm leading-6 text-slate-700">{items.map((item, index) => <li key={`${item}-${index}`}>• {item}</li>)}</ul> : <p className="text-sm text-slate-400">{empty}</p>}</div>;
}

function MarkdownContent({ children }: { children: string }) {
  return <div className="prose prose-slate max-w-none text-sm leading-7 [&_blockquote]:border-l-4 [&_blockquote]:border-emerald-200 [&_blockquote]:pl-4 [&_blockquote]:text-slate-500 [&_pre]:overflow-x-auto [&_pre]:whitespace-pre-wrap [&_pre]:rounded-xl [&_pre]:bg-slate-900 [&_pre]:p-4 [&_pre]:text-slate-100"><ReactMarkdown remarkPlugins={[remarkGfm]}>{children}</ReactMarkdown></div>;
}

function ResultPanel({
  session,
  result,
  onNext,
  onNextKnowledge,
}: {
  session: AssessmentSession;
  result: KnowledgeEvaluation;
  onNext?: () => void;
  onNextKnowledge?: () => void;
}) {
  const latestTurn = session.turns.at(-1);
  const decision = latestTurn?.decision;
  const supplemental = latestTurn?.supplementalLearning;
  const dimensions = [
    ['正确性', result.correctness], ['完整性', result.completeness], ['推理深度', result.depth], ['具体性', result.specificity],
  ] as const;
  return (
    <div className="mt-6 space-y-5 border-t border-slate-100 pt-6">
      <div className="grid gap-4 md:grid-cols-[180px_1fr]">
        <div className="flex flex-col items-center justify-center rounded-2xl bg-emerald-50 p-5 text-center">
          <CheckCircle2 className="mb-2 text-emerald-600" size={28} />
          <div className="text-5xl font-bold text-emerald-700">{session.state === 'completed' ? session.overallScore : result.score}</div>
          <div className="mt-1 text-xs text-emerald-700">{session.state === 'completed' ? '今日平均分 / 100' : '本题得分 / 100'}</div>
        </div>
        <div className="grid grid-cols-2 gap-3">
          {dimensions.map(([label, value]) => (
            <div key={label} className="rounded-xl border border-slate-100 p-3"><div className="text-xs text-slate-500">{label}</div><div className="mt-1 text-xl font-bold text-slate-800">{value}<span className="text-xs font-normal text-slate-400"> / 5</span></div></div>
          ))}
        </div>
      </div>
      <p className="rounded-xl bg-slate-50 p-4 text-sm leading-7 text-slate-700">{result.summary}</p>
      {decision && (
        <div className={`rounded-xl border p-4 ${decision.action === 'remediation' ? 'border-amber-200 bg-amber-50' : decision.action === 'follow_up' ? 'border-violet-200 bg-violet-50' : 'border-blue-100 bg-blue-50/60'}`}>
          <div className="mb-1 text-xs font-semibold uppercase tracking-wide text-slate-500">Agent 下一步决策 · {policyLabel(decision.action)}</div>
          <p className="text-sm leading-6 text-slate-700">{decision.summary}</p>
        </div>
      )}
      {supplemental && (
        <div className="rounded-2xl border border-amber-200 bg-gradient-to-br from-amber-50 to-orange-50 p-5">
          <div className="mb-2 flex items-center gap-2 text-sm font-semibold text-amber-900"><BookOpen size={16} /> {supplemental.title}</div>
          <p className="text-sm leading-7 text-slate-700">{supplemental.summary}</p>
          <ul className="mt-3 space-y-1.5 text-sm text-amber-900">
            {supplemental.focusPoints.map((item, index) => <li key={`${item}-${index}`}>• {item}</li>)}
          </ul>
          <div className="mt-3 text-xs text-amber-700">依据：{supplemental.source}</div>
        </div>
      )}
      {onNext && (
        <button
          onClick={onNext}
          className="flex w-full items-center justify-center gap-2 rounded-xl bg-primary px-5 py-3 text-sm font-semibold text-white shadow-sm transition hover:opacity-90"
        >
          继续第 {session.progress.current} 题
        </button>
      )}
      {onNextKnowledge && (
        <button
          onClick={onNextKnowledge}
          className="flex w-full items-center justify-center gap-2 rounded-xl border border-emerald-200 bg-emerald-50 px-5 py-3 text-sm font-semibold text-emerald-800 transition hover:bg-emerald-100"
        >
          学习下一个知识点
        </button>
      )}
      <div className="grid gap-4 md:grid-cols-2">
        <FeedbackList title="做得好的地方" items={result.strengths} positive />
        <FeedbackList title="需要补强" items={[...result.gaps, ...result.factualErrors]} />
      </div>
      <div className="rounded-xl border border-emerald-100 bg-emerald-50/60 p-4"><h4 className="mb-2 text-sm font-semibold text-emerald-800">参考回答</h4><p className="text-sm leading-7 text-slate-700">{result.referenceAnswer}</p></div>
      {result.answerFramework && <AnswerFrameworkPanel framework={result.answerFramework} />}
      {session.state === 'completed' && session.turns.length > 1 && (
        <div className="rounded-xl border border-slate-200 p-4">
          <h4 className="mb-3 text-sm font-semibold text-slate-800">今日答题记录</h4>
          <div className="space-y-2">
            {session.turns.map((turn, index) => (
              <div key={turn.question.id} className="flex items-start justify-between gap-4 rounded-lg bg-slate-50 px-3 py-2 text-sm">
                <span className="text-slate-600">{index + 1}. {turn.question.text}</span>
                <span className="shrink-0 font-semibold text-emerald-700">{turn.evaluation.score} 分</span>
              </div>
            ))}
          </div>
        </div>
      )}
      {session.state === 'completed' && session.report && (
        <div className="rounded-2xl border border-cyan-100 bg-cyan-50/50 p-5">
          <div className="mb-2 text-sm font-semibold text-cyan-900">今日学习报告</div>
          <p className="text-sm leading-7 text-slate-700">{session.report.summary}</p>
          <div className="mt-4 grid gap-4 md:grid-cols-2">
            <FeedbackList title="报告中的优势" items={session.report.strengths} positive />
            <FeedbackList title="后续复习重点" items={[...session.report.weaknesses, ...session.report.recommendations]} />
          </div>
        </div>
      )}
    </div>
  );
}

function AnswerFrameworkPanel({ framework }: { framework: NonNullable<KnowledgeEvaluation['answerFramework']> }) {
  return (
    <details open className="rounded-2xl border border-violet-200 bg-gradient-to-br from-violet-50/80 to-indigo-50/70 p-5">
      <summary className="cursor-pointer list-none marker:hidden">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2 text-sm font-semibold text-violet-900"><Target size={17} /> 同类问题回答模板 · {framework.name}</div>
          <span className="rounded-full bg-white/80 px-3 py-1 text-[11px] text-violet-600">模板 v{framework.templateVersion}</span>
        </div>
        <p className="mt-2 text-xs text-violet-700">参考答案告诉你这道题答什么；这个框架帮助你以后组织同类问题。</p>
      </summary>

      <div className="mt-5 space-y-5 border-t border-violet-100 pt-5">
        <div className="rounded-xl bg-white/80 p-4 text-center">
          <div className="text-xs font-semibold uppercase tracking-wider text-violet-500">记忆公式</div>
          <div className="mt-2 text-base font-bold tracking-wide text-violet-900">{framework.memoryFormula}</div>
        </div>

        <div>
          <div className="mb-3 text-sm font-semibold text-slate-800">推荐组织顺序</div>
          <div className="grid gap-3 md:grid-cols-2">
            {framework.steps.map((step, index) => (
              <div key={`${step.title}-${index}`} className="rounded-xl border border-violet-100 bg-white p-4">
                <div className="flex items-center gap-2 text-sm font-semibold text-slate-800"><span className="flex h-6 w-6 items-center justify-center rounded-full bg-violet-100 text-xs text-violet-700">{index + 1}</span>{step.title}</div>
                <p className="mt-2 text-xs leading-5 text-slate-500">{step.prompt}</p>
              </div>
            ))}
          </div>
        </div>

        <div className="rounded-xl border border-amber-200 bg-amber-50 p-4">
          <div className="mb-2 text-sm font-semibold text-amber-900">结合你本次回答，优先补充</div>
          <ul className="space-y-2 text-sm leading-6 text-slate-700">{framework.personalizedGaps.map((item, index) => <li key={`${item}-${index}`}>• {item}</li>)}</ul>
        </div>

        <div className="grid gap-4 md:grid-cols-2">
          <div className="rounded-xl border border-slate-200 bg-white p-4">
            <div className="mb-2 text-sm font-semibold text-slate-800">30 秒简答思路</div>
            <p className="text-sm leading-7 text-slate-600">{framework.shortVersion}</p>
          </div>
          <div className="rounded-xl border border-slate-200 bg-white p-4">
            <div className="mb-2 text-sm font-semibold text-slate-800">可填充表达模板</div>
            <p className="whitespace-pre-wrap text-sm leading-7 text-slate-600">{framework.fillableTemplate}</p>
          </div>
        </div>

        <div>
          <div className="mb-2 text-sm font-semibold text-slate-800">面试官可能继续追问</div>
          <div className="flex flex-wrap gap-2">{framework.followUpDirections.map((item) => <span key={item} className="rounded-full border border-violet-100 bg-white px-3 py-1.5 text-xs text-violet-700">{item}</span>)}</div>
        </div>
      </div>
    </details>
  );
}

function AutomationPanel({
  value,
  scheduleTime,
  working,
  onScheduleTime,
  onSave,
  onToggle,
  onRunNow,
  onAcknowledge,
}: {
  value: AssessmentAutomation | null;
  scheduleTime: string;
  working: boolean;
  onScheduleTime: (value: string) => void;
  onSave: () => void;
  onToggle: (enabled: boolean) => void;
  onRunNow: () => void;
  onAcknowledge: (id: string) => void;
}) {
  const latest = value?.notifications[0];
  return (
    <section className="rounded-2xl border border-indigo-100 bg-white p-5 shadow-card">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <div className="flex items-center gap-2 text-sm font-semibold text-slate-900"><Bell size={17} className="text-indigo-600" /> 每日任务与 Outbox</div>
          <p className="mt-1 text-xs leading-5 text-slate-500">调度器按本地时区创建今日学习任务，通知通过幂等 Outbox 保存，刷新页面也不会丢失。</p>
        </div>
        <span className={`rounded-full px-3 py-1 text-xs font-semibold ${value?.schedule?.enabled ? 'bg-emerald-50 text-emerald-700' : 'bg-slate-100 text-slate-500'}`}>
          {value?.schedule?.enabled ? '定时任务已启用' : '尚未启用'}
        </span>
      </div>
      <div className="mt-4 grid gap-3 md:grid-cols-[160px_auto_auto_auto]">
        <label className="flex items-center gap-2 rounded-xl border border-slate-200 px-3 py-2 text-sm text-slate-600">
          <Clock3 size={15} /><input type="time" value={scheduleTime} onChange={(event) => onScheduleTime(event.target.value)} className="min-w-0 flex-1 bg-transparent outline-none" />
        </label>
        <button onClick={onSave} disabled={working} className="rounded-xl bg-indigo-600 px-4 py-2 text-sm font-semibold text-white disabled:opacity-50">保存每日推送</button>
        <button onClick={onRunNow} disabled={working} className="rounded-xl border border-indigo-200 bg-indigo-50 px-4 py-2 text-sm font-semibold text-indigo-700 disabled:opacity-50">立即生成今日提醒</button>
        {value?.schedule && <button onClick={() => onToggle(!value.schedule?.enabled)} disabled={working} className="rounded-xl border border-slate-200 px-4 py-2 text-sm font-medium text-slate-600 disabled:opacity-50">{value.schedule.enabled ? '暂停' : '恢复'}</button>}
      </div>
      {value?.schedule && <p className="mt-3 text-xs text-slate-400">下次执行：{formatDateTime(value.schedule.nextRunAt)} · {value.schedule.timeZone}</p>}
      <div className="mt-4 grid gap-3 md:grid-cols-2">
        <div className="rounded-xl border border-slate-100 bg-slate-50 p-4">
          <div className="text-xs font-semibold uppercase tracking-wide text-slate-400">今日任务</div>
          {value?.todayTask ? <><div className="mt-2 text-sm font-semibold text-slate-800">{value.todayTask.title}</div><div className="mt-1 text-xs text-emerald-700">状态：{value.todayTask.status}</div></> : <div className="mt-2 text-sm text-slate-500">尚未创建，可点击“立即生成今日提醒”。</div>}
        </div>
        <div className="rounded-xl border border-slate-100 bg-slate-50 p-4">
          <div className="text-xs font-semibold uppercase tracking-wide text-slate-400">最新 Outbox 消息</div>
          {latest ? <><div className="mt-2 flex items-center justify-between gap-3"><span className="text-sm font-semibold text-slate-800">{latest.title}</span><span className="rounded-full bg-indigo-50 px-2 py-1 text-[11px] text-indigo-700">{notificationStatusLabel(latest.status)}</span></div><p className="mt-1 text-xs leading-5 text-slate-500">{latest.message}</p>{latest.status !== 'acknowledged' && <button onClick={() => onAcknowledge(latest.id)} className="mt-2 text-xs font-semibold text-indigo-700">标记已读</button>}</> : <div className="mt-2 text-sm text-slate-500">暂无待投递消息。</div>}
        </div>
      </div>
    </section>
  );
}

function FeedbackList({ title, items, positive = false }: { title: string; items: string[]; positive?: boolean }) {
  return <div className={`rounded-xl border p-4 ${positive ? 'border-emerald-100 bg-emerald-50/40' : 'border-amber-100 bg-amber-50/40'}`}><h4 className="mb-2 text-sm font-semibold text-slate-800">{title}</h4>{items.length ? <ul className="space-y-2 text-sm leading-6 text-slate-600">{items.map((item, index) => <li key={`${item}-${index}`}>• {item}</li>)}</ul> : <p className="text-sm text-slate-400">暂无</p>}</div>;
}

function CenteredStatus({ icon, text }: { icon: ReactNode; text: string }) {
  return <div className="flex flex-1 flex-col items-center justify-center gap-3 text-slate-500">{icon}<span className="text-sm">{text}</span></div>;
}

function localDate() {
  const now = new Date();
  const offset = now.getTimezoneOffset() * 60_000;
  return new Date(now.getTime() - offset).toISOString().slice(0, 10);
}

function difficultyLabel(value: AssessmentDifficulty) {
  return value === 'easy' ? '基础' : value === 'hard' ? '挑战' : '进阶';
}

function baseClientId(value: string) {
  return value.split(':round:')[0] || value;
}

function questionKindLabel(value: AssessmentSession['question']['kind']) {
  if (value === 'follow_up') return '针对性追问';
  if (value === 'remediation') return '补充学习后巩固';
  return '新考察点';
}

function questionKindClass(value: AssessmentSession['question']['kind']) {
  if (value === 'follow_up') return 'bg-violet-50 text-violet-700';
  if (value === 'remediation') return 'bg-amber-50 text-amber-700';
  return 'bg-emerald-50 text-emerald-700';
}

function policyLabel(value: 'follow_up' | 'remediation' | 'advance' | 'complete') {
  if (value === 'follow_up') return '继续追问';
  if (value === 'remediation') return '补充学习';
  if (value === 'complete') return '结束今日考察';
  return '进入下一考察点';
}

function notificationStatusLabel(value: 'pending' | 'delivered' | 'acknowledged') {
  if (value === 'acknowledged') return '已读';
  if (value === 'delivered') return '已投递';
  return '待投递';
}

function formatDateTime(value: string) {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString('zh-CN', { hour12: false });
}

function wait(milliseconds: number) {
  return new Promise<void>((resolve) => window.setTimeout(resolve, milliseconds));
}

