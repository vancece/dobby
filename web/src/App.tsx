import { useCallback, useEffect, useMemo, useState } from 'react';
import { App as AntdApp, Button, Drawer, Empty, Tag, Tooltip, Typography } from 'antd';
import { Bubble, Conversations, Prompts, Sender } from '@ant-design/x';
import { PlusOutlined, InfoCircleOutlined, ThunderboltOutlined } from '@ant-design/icons';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { api, type Message, type Run, type Session } from './api';

const SAMPLES = [
  { key: 'owner', label: '主对话由谁承载？', description: '排查入口与旧链路', icon: <ThunderboltOutlined /> },
  { key: 'gate', label: 'PR 标题需要满足什么条件？', description: 'CI 门禁规则', icon: <ThunderboltOutlined /> },
  { key: 'commit', label: 'commit subject 有什么强制要求？', description: 'Commit 规范', icon: <ThunderboltOutlined /> },
  { key: 'toolsearch', label: 'ToolSearch 召回噪音的根因是什么？', description: '技术设计文档', icon: <ThunderboltOutlined /> },
];

const md = (text: string) => (
  <div className="dobby-md"><ReactMarkdown remarkPlugins={[remarkGfm]}>{text}</ReactMarkdown></div>
);

export default function DobbyApp() {
  const { message } = AntdApp.useApp();
  const [sessions, setSessions] = useState<Session[]>([]);
  const [activeId, setActiveId] = useState<string>('');
  const [messages, setMessages] = useState<Message[]>([]);
  const [value, setValue] = useState('');
  const [busy, setBusy] = useState(false);
  const [lastRun, setLastRun] = useState<Run | null>(null);
  const [readiness, setReadiness] = useState('-');
  const [elapsed, setElapsed] = useState<number | null>(null);
  const [drawer, setDrawer] = useState(false);

  const refreshSessions = useCallback(async (prefer?: string) => {
    try {
      const list = await api.sessions();
      setSessions(list);
      const next = prefer || activeId || list[0]?.session_id || '';
      if (next && list.some((s) => s.session_id === next)) setActiveId(next);
      else setActiveId('');
    } catch (e) {
      message.error(`无法连接 agentd：${(e as Error).message}`);
    }
  }, [activeId, message]);

  useEffect(() => { void refreshSessions(); /* eslint-disable-line react-hooks/exhaustive-deps */ }, []);

  useEffect(() => {
    if (!activeId) { setMessages([]); setLastRun(null); return; }
    void api.messages(activeId).then(setMessages).catch((e) => message.error((e as Error).message));
  }, [activeId, message]);

  const newSession = async () => {
    try {
      const s = await api.newSession();
      setSessions((prev) => [s, ...prev]);
      setActiveId(s.session_id);
      setMessages([]);
      setLastRun(null);
      setElapsed(null);
    } catch (e) { message.error((e as Error).message); }
  };

  const ask = async (text: string) => {
    const q = text.trim();
    if (!q || busy) return;
    if (!activeId) { message.warning('请先新建一个会话'); return; }
    const optimistic: Message = {
      message_id: `local-${Date.now()}`, session_id: activeId, run_id: '', role: 'user',
      content: q, created_at: new Date().toISOString(),
    };
    setMessages((prev) => [...prev, optimistic]);
    setValue('');
    setBusy(true);
    const t0 = performance.now();
    try {
      const res = await api.ask(activeId, q);
      setElapsed(Math.round((performance.now() - t0) / 100) / 10);
      setReadiness(res.readiness);
      setMessages((prev) => [...prev, {
        message_id: `local-${res.run_id}`, session_id: activeId, run_id: res.run_id,
        role: 'assistant', content: res.answer, created_at: new Date().toISOString(),
      }]);
      try { setLastRun(await api.run(res.run_id)); } catch { /* run detail is optional */ }
    } catch (e) {
      message.error((e as Error).message);
      setMessages((prev) => prev.filter((m) => m.message_id !== optimistic.message_id));
      setValue(q);
    } finally {
      setBusy(false);
    }
  };

  const items = useMemo(() => messages.map((m) => ({
    key: m.message_id,
    role: m.role === 'user' ? 'user' : 'ai',
    content: m.role === 'user' ? m.content : md(m.content),
    footer: m.run_id ? (
      <Typography.Text type="secondary" style={{ fontSize: 11 }}>
        run {m.run_id.slice(0, 16)}…
      </Typography.Text>
    ) : undefined,
  })), [messages]);

  const convItems = useMemo(() => sessions.map((s) => ({
    key: s.session_id,
    label: `会话 ${s.session_id.slice(5, 13)}`,
    group: s.agent_id,
  })), [sessions]);

  return (
    <div className="dobby-root">
      <aside className="dobby-side">
        <div className="dobby-side-head">
          <div className="dobby-logo">🌿 Dobby</div>
          <div className="dobby-sub">本地仓库助手 · 试用台</div>
        </div>
        <div className="dobby-conv">
          <Conversations items={convItems} activeKey={activeId} onActiveChange={(k) => setActiveId(String(k))} groupable />
        </div>
        <div className="dobby-side-foot">
          <Button type="primary" block icon={<PlusOutlined />} onClick={newSession}>新建会话</Button>
          <div style={{ marginTop: 8, lineHeight: 1.6 }}>
            仓库内容按外部参考处理，<br />答案需带文件与行号可核对。
          </div>
        </div>
      </aside>

      <main className="dobby-main">
        <div className="dobby-bar">
          <Tag color={readiness === 'ready_indexed' ? 'green' : 'blue'}>{readiness}</Tag>
          <Tag>{lastRun?.model || 'hy4 / stub'}</Tag>
          {lastRun && <Tag>steps {lastRun.steps} · tokens {lastRun.tokens.toLocaleString()}</Tag>}
          {elapsed !== null && <Tag>{elapsed}s</Tag>}
          {lastRun?.refusal_code && <Tag color="orange">refusal: {lastRun.refusal_code}</Tag>}
          <div style={{ flex: 1 }} />
          <Tooltip title="查看最近一次 Run 的持久化状态">
            <Button size="small" icon={<InfoCircleOutlined />} disabled={!lastRun} onClick={() => setDrawer(true)}>Run 详情</Button>
          </Tooltip>
        </div>

        <div className="dobby-bubbles">
          {messages.length === 0 ? (
            <div className="dobby-empty">
              <Empty description={activeId ? '问一个仓库里能查到的问题' : '先新建一个会话'} image={Empty.PRESENTED_IMAGE_SIMPLE} />
              <Prompts
                title="试试这些问题"
                items={SAMPLES.map(({ key, label, description, icon }) => ({ key, label, description, icon }))}
                onItemClick={(info) => setValue(String(info.data?.label ?? ''))}
                style={{ width: 460, marginTop: 16 }}
              />
            </div>
          ) : (
            <Bubble.List items={items} autoScroll role={{ ai: { placement: 'start' }, user: { placement: 'end' } }} />
          )}
        </div>

        <div className="dobby-sender">
          <Sender
            value={value}
            onChange={setValue}
            onSubmit={ask}
            loading={busy}
            placeholder={activeId ? '输入问题，回车发送（Shift+Enter 换行）' : '请先新建会话'}
            disabled={!activeId}
          />
        </div>
      </main>

      <Drawer title="Run 详情（SQLite 投影）" open={drawer} onClose={() => setDrawer(false)} width={460}>
        {lastRun && <pre style={{ fontSize: 12, overflow: 'auto' }}>{JSON.stringify(lastRun, null, 2)}</pre>}
      </Drawer>
    </div>
  );
}
