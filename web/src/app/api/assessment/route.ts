import { NextRequest, NextResponse } from 'next/server';
import { MAX_JSON_BODY_BYTES, readJsonBody } from '@/lib/api-security';

const BACKEND_URL = process.env.BACKEND_URL ?? 'http://localhost:3001';
const API_KEY = process.env.OFFERPILOT_API_KEY;
const ID_PATTERN = /^[A-Za-z0-9][A-Za-z0-9._:-]{0,199}$/;

export async function GET(req: NextRequest) {
  const resource = req.nextUrl.searchParams.get('resource');
  let backendPath: string;
  if (resource === 'topics') {
    backendPath = '/api/v1/assessment/topics';
  } else if (resource === 'today') {
    const params = new URLSearchParams();
    for (const key of ['clientSessionId', 'date', 'topicId']) {
      const value = req.nextUrl.searchParams.get(key)?.trim();
      if (value) params.set(key, value);
    }
    backendPath = `/api/v1/assessment/today?${params.toString()}`;
  } else if (resource === 'insights') {
    const clientSessionId = req.nextUrl.searchParams.get('clientSessionId')?.trim() ?? '';
    if (!ID_PATTERN.test(clientSessionId)) {
      return NextResponse.json({ error: { code: 'assessment_validation', message: 'clientSessionId is invalid' } }, { status: 400 });
    }
    backendPath = `/api/v1/assessment/insights?clientSessionId=${encodeURIComponent(clientSessionId)}`;
  } else if (resource === 'automation') {
    const clientSessionId = req.nextUrl.searchParams.get('clientSessionId')?.trim() ?? '';
    const date = req.nextUrl.searchParams.get('date')?.trim() ?? '';
    if (!ID_PATTERN.test(clientSessionId)) {
      return NextResponse.json({ error: { code: 'assessment_validation', message: 'clientSessionId is invalid' } }, { status: 400 });
    }
    backendPath = `/api/v1/assessment/automation?clientSessionId=${encodeURIComponent(clientSessionId)}&date=${encodeURIComponent(date)}`;
  } else if (resource === 'snapshot') {
    const assessmentId = req.nextUrl.searchParams.get('assessmentId')?.trim() ?? '';
    if (!ID_PATTERN.test(assessmentId)) {
      return NextResponse.json({ error: { code: 'assessment_validation', message: 'assessmentId is invalid' } }, { status: 400 });
    }
    backendPath = `/api/v1/assessments/${encodeURIComponent(assessmentId)}`;
  } else {
    return NextResponse.json({ error: { code: 'assessment_validation', message: 'resource is invalid' } }, { status: 400 });
  }
  return proxy(backendPath, { method: 'GET', signal: req.signal });
}

export async function POST(req: NextRequest) {
  const parsed = await readJsonBody<Record<string, unknown>>(req, MAX_JSON_BODY_BYTES, 'assessment request body');
  if (parsed.response) return parsed.response;
  const action = parsed.data.action;
  const body: Record<string, unknown> = { ...parsed.data };
  delete body.action;
  let backendPath: string;
  if (action === 'start') {
    backendPath = '/api/v1/assessments';
  } else if (action === 'answer') {
    const assessmentId = typeof body.assessmentId === 'string' ? body.assessmentId.trim() : '';
    if (!ID_PATTERN.test(assessmentId)) {
      return NextResponse.json({ error: { code: 'assessment_validation', message: 'assessmentId is invalid' } }, { status: 400 });
    }
    backendPath = `/api/v1/assessments/${encodeURIComponent(assessmentId)}/answers`;
    delete body.assessmentId;
  } else if (action === 'review') {
    const assessmentId = typeof body.assessmentId === 'string' ? body.assessmentId.trim() : '';
    const questionId = typeof body.questionId === 'string' ? body.questionId.trim() : '';
    if (!ID_PATTERN.test(assessmentId) || !ID_PATTERN.test(questionId)) {
      return NextResponse.json({ error: { code: 'assessment_validation', message: 'assessmentId or questionId is invalid' } }, { status: 400 });
    }
    backendPath = `/api/v1/assessments/${encodeURIComponent(assessmentId)}/questions/${encodeURIComponent(questionId)}/reviews`;
    delete body.assessmentId;
    delete body.questionId;
  } else if (action === 'configureSchedule') {
    backendPath = '/api/v1/assessment/schedule';
  } else if (action === 'runScheduleNow') {
    backendPath = '/api/v1/assessment/schedule/run';
  } else if (action === 'ackNotification') {
    const notificationId = typeof body.notificationId === 'string' ? body.notificationId.trim() : '';
    if (!ID_PATTERN.test(notificationId)) {
      return NextResponse.json({ error: { code: 'assessment_validation', message: 'notificationId is invalid' } }, { status: 400 });
    }
    backendPath = `/api/v1/assessment/notifications/${encodeURIComponent(notificationId)}/ack`;
    delete body.notificationId;
  } else {
    return NextResponse.json({ error: { code: 'assessment_validation', message: 'action is invalid' } }, { status: 400 });
  }
  return proxy(backendPath, {
    method: action === 'configureSchedule' ? 'PUT' : 'POST', signal: req.signal,
    headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
  });
}

async function proxy(path: string, init: RequestInit) {
  try {
    const response = await fetch(`${BACKEND_URL}${path}`, {
      ...init,
      headers: {
        Accept: 'application/json', ...(init.headers ?? {}),
        ...(API_KEY ? { Authorization: `Bearer ${API_KEY}` } : {}),
      },
      cache: 'no-store',
    });
    const text = await response.text();
    return new Response(text, {
      status: response.status,
      headers: { 'Content-Type': response.headers.get('content-type') ?? 'application/json; charset=utf-8', 'Cache-Control': 'no-store' },
    });
  } catch (error) {
    return NextResponse.json({
      error: { code: 'backend_unavailable', message: `Go backend unavailable: ${(error as Error).message}`, retryable: true },
    }, { status: 502 });
  }
}

