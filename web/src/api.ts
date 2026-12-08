export type Session = {
  session_id: string;
  agent_id: string;
  agent_version: string;
  active_run_id?: string;
  created_at: string;
};

export type Message = {
  message_id: string;
  session_id: string;
  run_id: string;
  role: 'user' | 'assistant';
  content: string;
  created_at: string;
};

export type Run = {
  run_id: string;
  session_id: string;
  attempt: number;
  status: string;
  steps: number;
  tokens: number;
  tool_failures: number;
  repo_readiness: string;
  refusal_code?: string;
  model: string;
  created_at: string;
  updated_at: string;
};

export type AskResult = {
  run_id: string;
  status: string;
  answer: string;
  readiness: string;
};

async function req<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`/v1${path}`, {
    ...init,
    headers: { 'Content-Type': 'application/json', ...(init?.headers || {}) },
  });
  const text = await res.text();
  let data: unknown;
  try { data = JSON.parse(text); } catch { data = text; }
  if (!res.ok) {
    const msg = typeof data === 'object' && data !== null && 'error' in data
      ? String((data as { error: unknown }).error) : String(data);
    throw new Error(`HTTP ${res.status}: ${msg}`);
  }
  return data as T;
}

export const api = {
  sessions: async () => (await req<Session[]>('/sessions')) ?? [],
  newSession: () => req<Session>('/sessions', { method: 'POST', body: JSON.stringify({}) }),
  messages: (id: string) => req<Message[]>(`/sessions/${id}/messages`),
  run: (id: string) => req<Run>(`/runs/${id}`),
  ask: (sessionId: string, content: string) =>
    req<AskResult>(`/sessions/${sessionId}/runs`, {
      method: 'POST',
      body: JSON.stringify({ content, client_request_id: `web-${Date.now()}-${Math.random().toString(36).slice(2, 8)}` }),
    }),
};
