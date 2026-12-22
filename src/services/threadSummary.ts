import type { MessageSummary, ThreadAISummary, ThreadSummaryItem } from './mailClient.ts';

export type ThreadSummarySectionKey =
  | 'evolution'
  | 'decisions'
  | 'disagreements'
  | 'blockers'
  | 'myActions';

export interface ThreadSummarySection {
  key: ThreadSummarySectionKey;
  title: string;
  items: ThreadSummaryItem[];
}

const THREAD_SUMMARY_SECTION_DEFS: ReadonlyArray<[ThreadSummarySectionKey, string]> = [
  ['evolution', '背景演进'],
  ['decisions', '已拍板共识'],
  ['disagreements', '未决分歧'],
  ['blockers', '当前卡点'],
  ['myActions', '需要我做的事'],
];

/** 会话缓存键：优先归一化 conversationGuid，缺失时回落 conversationId。 */
export function threadSummaryThreadId(
  detail: { conversationGuid?: string; conversationId?: string } | null | undefined
): string {
  if (!detail) return '';
  const guid = (detail.conversationGuid || '').trim();
  if (guid) return guid;
  return (detail.conversationId || '').trim();
}

/**
 * 会话键归一化：同一会话混杂有/无 conversationGuid 的邮件时，优先取往来列表中首个非空 guid，
 * 避免在会话内切换引用邮件时键变化导致面板意外收起；列表不可用时回落当前邮件标识。
 */
export function threadSummaryScopeId(
  messages?: MessageSummary[] | null,
  fallback?: { conversationGuid?: string; conversationId?: string } | null
): string {
  if (messages && messages.length > 0) {
    for (const msg of messages) {
      const guid = (msg.conversationGuid || '').trim();
      if (guid) return guid;
    }
    for (const msg of messages) {
      const convId = (msg.conversationId || '').trim();
      if (convId) return convId;
    }
  }
  return threadSummaryThreadId(fallback);
}

/** 仅当同一会话存在 2 封及以上往来时才展示「梳理整条会话」入口，单封邮件零视觉噪声。 */
export function shouldEnableThreadSummary(
  threadMessages?: MessageSummary[] | null
): boolean {
  return Boolean(threadMessages && threadMessages.length > 1);
}

/**
 * 计算阅读面板/缓存读取共用的会话作用域键：单封邮件返回空串；
 * 同一会话内混杂有/无 conversationGuid 时也保持一致，便于面板在切换引用邮件时保持展开。
 */
export function threadSummaryScopeKey(
  accountId: string | null | undefined,
  messages: MessageSummary[] | null | undefined,
  fallback?: { conversationGuid?: string; conversationId?: string } | null
): string {
  const acc = (accountId || '').trim();
  if (!acc || !shouldEnableThreadSummary(messages)) return '';
  const threadId = threadSummaryScopeId(messages, fallback);
  return threadId ? `${acc}:${threadId}` : '';
}

/** 折叠条右侧按钮文案：无缓存为「梳理脉络」，已有缓存为「查看脉络」，面板展开时收起。 */
export function threadSummaryButtonLabel(
  summary?: ThreadAISummary | null,
  panelOpen = false
): string {
  if (panelOpen) return '收起脉络';
  return summary ? '查看脉络' : '梳理脉络';
}

/** 面板顶部刷新按钮文案：缓存陈旧时明确提示更新。 */
export function threadSummaryRefreshLabel(
  summary?: ThreadAISummary | null,
  loading = false
): string {
  if (loading) return '正在梳理…';
  if (summary?.stale) return '更新脉络';
  return summary ? '重新梳理' : '梳理脉络';
}

/** 过滤空区块并按固定顺序返回五大区块，减少信息噪点。 */
export function threadSummarySections(
  summary?: ThreadAISummary | null
): ThreadSummarySection[] {
  if (!summary) return [];
  const sections: ThreadSummarySection[] = [];
  for (const [key, title] of THREAD_SUMMARY_SECTION_DEFS) {
    const raw = summary[key];
    if (!Array.isArray(raw)) continue;
    const items = raw.filter(
      (item): item is ThreadSummaryItem =>
        Boolean(item && typeof item.text === 'string' && item.text.trim())
    );
    if (items.length > 0) {
      sections.push({ key, title, items });
    }
  }
  return sections;
}

/** 顶部覆盖度提示，诚实说明仅基于已缓存正文生成，不含远端补拉。 */
export function threadSummaryCoverageText(
  summary?: Pick<
    ThreadAISummary,
    'messageCount' | 'cachedBodyCount' | 'truncatedCount'
  > | null
): string {
  if (!summary) return '';
  const total = Math.max(0, summary.messageCount || 0);
  const cached = Math.max(0, summary.cachedBodyCount || 0);
  const parts = [`基于 ${cached}/${total} 封已缓存正文`];
  const truncated = Math.max(0, summary.truncatedCount || 0);
  if (truncated > 0) {
    parts.push(`已截断 ${truncated} 封更早往来`);
  }
  return parts.join(' · ');
}

/** 公网模型跳过敏感人事子邮件时的隐私提示。 */
export function threadSummaryHrNotice(count?: number | null): string {
  const n = Math.max(0, count || 0);
  if (n <= 0) return '';
  return `为保护隐私，已跳过 ${n} 封敏感人事往来，仅限本机/内网模型时可完整分析`;
}

/** 会话有新往来（指纹失效）时仍展示旧结果，并给出轻量更新提示。 */
export function threadSummaryStaleNotice(stale?: boolean | null): string {
  return stale ? '会话有新往来，点击更新' : '';
}

/** 在会话邮件列表中按真实 messageId 精确查找可溯源目标。 */
export function findThreadReferenceMessage(
  messages: MessageSummary[] | null | undefined,
  messageId?: string | null
): MessageSummary | null {
  const id = (messageId || '').trim();
  if (!id || !messages || messages.length === 0) return null;
  return messages.find((msg) => msg.id === id) || null;
}

/** 生成可点击微标签文案（如「来自 张明 · 12/20」）；无法溯源时返回空串。 */
export function threadReferenceLabel(
  messages: MessageSummary[] | null | undefined,
  messageId?: string | null
): string {
  const msg = findThreadReferenceMessage(messages, messageId);
  if (!msg) return '';
  const rawSender = (msg.senderName || msg.senderEmail || '').trim();
  const maxSenderChars = rawSender.includes('@') ? 24 : 12;
  const sender =
    rawSender.length > maxSenderChars
      ? `${rawSender.slice(0, maxSenderChars)}…`
      : rawSender;
  const date = new Date(msg.receivedAt);
  const dateLabel = Number.isNaN(date.getTime())
    ? ''
    : `${date.getMonth() + 1}/${date.getDate()}`;
  if (sender && dateLabel) return `来自 ${sender} · ${dateLabel}`;
  if (sender) return `来自 ${sender}`;
  if (dateLabel) return `来自 ${dateLabel}`;
  return '';
}

/** 为「起草回复」预填草稿意图/引文（仅打开撰写弹窗，绝不自动发送）。 */
export function threadSummaryDraftSeed(item: ThreadSummaryItem): string {
  const hint = (item.draftHint || '').trim();
  if (hint) return hint;
  const text = (item.text || '').trim();
  return text ? `关于：${text}` : '';
}
