import { NextRequest } from 'next/server';

const BACKEND_URL = process.env.BACKEND_URL ?? 'http://localhost:3001';
const API_KEY = process.env.OFFERPILOT_API_KEY;

export const dynamic = 'force-dynamic';

export async function GET(request: NextRequest) {
  const interviewId = request.nextUrl.searchParams.get('interviewId')?.trim() ?? '';
  if (!/^[A-Za-z0-9][A-Za-z0-9._:-]{0,199}$/.test(interviewId)) {
    return new Response(
      JSON.stringify({ error: { code: 'validation_error', message: 'interviewId is invalid', retryable: false, field: 'interviewId' } }),
      { status: 400, headers: { 'Content-Type': 'application/json' } },
    );
  }

  const upstreamParams = new URLSearchParams();
  const after = request.nextUrl.searchParams.get('after');
  if (after) upstreamParams.set('after', after);
  const follow = request.nextUrl.searchParams.get('follow');
  if (follow) upstreamParams.set('follow', follow);

  const queryString = upstreamParams.toString();
  const target = `${BACKEND_URL}/api/v1/interviews/${encodeURIComponent(interviewId)}/events/stream${queryString ? `?${queryString}` : ''}`;

  const headers: Record<string, string> = {
    Accept: 'text/event-stream',
    ...(API_KEY ? { Authorization: `Bearer ${API_KEY}` } : {}),
  };
  const lastEventId = request.headers.get('last-event-id');
  if (lastEventId) {
    headers['Last-Event-ID'] = lastEventId;
  }
  const traceparent = request.headers.get('traceparent');
  if (traceparent) {
    headers['traceparent'] = traceparent;
  }

  try {
    const upstream = await fetch(target, {
      method: 'GET',
      headers,
      cache: 'no-store',
      signal: request.signal,
    });

    if (!upstream.ok || !upstream.body) {
      const bodyText = await upstream.text().catch(() => '');
      return new Response(bodyText || JSON.stringify({ error: { code: 'upstream_error', message: 'SSE upstream error', retryable: true } }), {
        status: upstream.status,
        headers: { 'Content-Type': upstream.headers.get('content-type') ?? 'application/json' },
      });
    }

    return new Response(upstream.body, {
      status: 200,
      headers: {
        'Content-Type': 'text/event-stream; charset=utf-8',
        'Cache-Control': 'no-cache, no-transform',
        Connection: 'keep-alive',
        'X-Accel-Buffering': 'no',
        ...(upstream.headers.get('traceparent') ? { traceparent: upstream.headers.get('traceparent')! } : {}),
      },
    });
  } catch (err) {
    return new Response(
      JSON.stringify({ error: { code: 'backend_unavailable', message: `Go backend unavailable: ${(err as Error).message}`, retryable: true } }),
      { status: 502, headers: { 'Content-Type': 'application/json' } },
    );
  }
}
