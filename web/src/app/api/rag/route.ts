import { NextRequest, NextResponse } from 'next/server';
import { MAX_JSON_BODY_BYTES, readJsonBody } from '@/lib/api-security';

const RAG_URL = (process.env.RAG_SERVICE_URL ?? 'http://127.0.0.1:8080').replace(/\/$/, '');
const ID_PATTERN = /^(src|job)_[a-f0-9]{8,64}$/;

export async function GET(req: NextRequest) {
  const resource = req.nextUrl.searchParams.get('resource');
  if (resource === 'health') return proxy('/health/ready', { method: 'GET', signal: req.signal });
  if (resource === 'sources') return proxy('/v1/sources', { method: 'GET', signal: req.signal });
  if (resource === 'job') {
    const jobId = req.nextUrl.searchParams.get('jobId')?.trim() ?? '';
    if (!ID_PATTERN.test(jobId) || !jobId.startsWith('job_')) {
      return NextResponse.json({ detail: 'jobId is invalid' }, { status: 400 });
    }
    return proxy(`/v1/sync-jobs/${encodeURIComponent(jobId)}`, { method: 'GET', signal: req.signal });
  }
  return NextResponse.json({ detail: 'resource is invalid' }, { status: 400 });
}

export async function POST(req: NextRequest) {
  const parsed = await readJsonBody<Record<string, unknown>>(req, MAX_JSON_BODY_BYTES, 'RAG request body');
  if (parsed.response) return parsed.response;
  const action = parsed.data.action;
  if (action === 'createSource') {
    const name = typeof parsed.data.name === 'string' ? parsed.data.name.trim() : '';
    const rawURL = typeof parsed.data.url === 'string' ? parsed.data.url.trim() : '';
    let sourceURL: URL;
    try {
      sourceURL = new URL(rawURL);
    } catch {
      return NextResponse.json({ detail: '请输入完整的 HTTP(S) 网页地址' }, { status: 400 });
    }
    if (!name || name.length > 120 || !['http:', 'https:'].includes(sourceURL.protocol)) {
      return NextResponse.json({ detail: '知识源名称或 URL 无效' }, { status: 400 });
    }
    const tags = Array.isArray(parsed.data.tags)
      ? parsed.data.tags.filter((value): value is string => typeof value === 'string').map((value) => value.trim()).filter(Boolean).slice(0, 20)
      : [];
    const interval = typeof parsed.data.syncIntervalMinutes === 'number' ? parsed.data.syncIntervalMinutes : undefined;
    return proxy('/v1/sources', jsonBody({
      name, url: sourceURL.toString(), tags, enabled: true,
      ...(interval && interval >= 5 && interval <= 10080 ? { sync_interval_minutes: interval } : {}),
    }, req.signal));
  }
  if (action === 'syncSource') {
    const sourceId = typeof parsed.data.sourceId === 'string' ? parsed.data.sourceId.trim() : '';
    if (!ID_PATTERN.test(sourceId) || !sourceId.startsWith('src_')) {
      return NextResponse.json({ detail: 'sourceId is invalid' }, { status: 400 });
    }
    return proxy(`/v1/sources/${encodeURIComponent(sourceId)}/sync`, jsonBody({}, req.signal));
  }
  if (action === 'retrieve') {
    const query = typeof parsed.data.query === 'string' ? parsed.data.query.trim() : '';
    const mode = ['bm25', 'dense', 'hybrid'].includes(String(parsed.data.mode)) ? parsed.data.mode : 'hybrid';
    const sourceIds = Array.isArray(parsed.data.sourceIds)
      ? parsed.data.sourceIds.filter((value): value is string => typeof value === 'string' && ID_PATTERN.test(value) && value.startsWith('src_')).slice(0, 50)
      : [];
    if (!query || query.length > 2000) {
      return NextResponse.json({ detail: '检索问题不能为空且不能超过 2000 字符' }, { status: 400 });
    }
    return proxy('/v1/retrieve', jsonBody({ query, mode, source_ids: sourceIds, top_k: 5 }, req.signal));
  }
  return NextResponse.json({ detail: 'action is invalid' }, { status: 400 });
}

function jsonBody(body: object, signal: AbortSignal): RequestInit {
  return { method: 'POST', signal, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) };
}

async function proxy(path: string, init: RequestInit) {
  try {
    const response = await fetch(`${RAG_URL}${path}`, {
      ...init, cache: 'no-store', headers: { Accept: 'application/json', ...(init.headers ?? {}) },
    });
    return new Response(await response.text(), {
      status: response.status,
      headers: { 'Content-Type': response.headers.get('content-type') ?? 'application/json; charset=utf-8', 'Cache-Control': 'no-store' },
    });
  } catch (error) {
    return NextResponse.json({ detail: `Continuous RAG 服务不可用：${(error as Error).message}` }, { status: 502 });
  }
}
