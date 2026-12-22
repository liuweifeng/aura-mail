/**
 * ⌘K 命令面板「AI 问邮箱」的纯逻辑层：回答内 [#n] 引用解析、结果态判定、
 * 降级/空态提示、可打开来源列表与键盘 Enter/↑↓ 决策。
 * 不依赖 React / DOM，便于 Node 单测直连。
 */

export interface RagCitationLike {
  messageId: string;
  ref?: string;
  subject?: string;
  senderName?: string;
  senderEmail?: string;
  receivedAt?: number;
  accountId?: string;
  folderId?: string;
  quote?: string;
}

export interface RagFallbackMatchLike {
  messageId: string;
  subject?: string;
  senderName?: string;
  senderEmail?: string;
  bodyPreview?: string;
  receivedAt?: number;
  accountId?: string;
  folderId?: string;
}

export interface RagResultLike {
  query?: string;
  /** answered | degraded | empty */
  mode?: string;
  answer?: string;
  citations?: RagCitationLike[];
  confidence?: string;
  unansweredHint?: string;
  fallbackMatches?: RagFallbackMatchLike[];
  filteredSensitiveCount?: number;
  warnings?: string[];
  degradedReason?: string;
  cached?: boolean;
  model?: string;
}

export type RagResultKind = 'answered' | 'degraded' | 'empty';

export interface RagAnswerTextSegment {
  kind: 'text';
  text: string;
}

export interface RagAnswerCiteSegment {
  kind: 'cite';
  /** 规范化后的序号，如 `#1` */
  ref: string;
  /** 原文展示标签，如 `[#1]` */
  label: string;
  /** 对应引用来源的 messageId；无匹配引用时为 null（仅展示为普通文本） */
  messageId: string | null;
}

export type RagAnswerSegment = RagAnswerTextSegment | RagAnswerCiteSegment;

/** 把后端/用户输入的引用序号统一规范成 `#n`；非法输入返回 null。 */
export function normalizeCitationRef(ref?: string | number | null): string | null {
  if (typeof ref === 'number') {
    return Number.isInteger(ref) && ref > 0 ? `#${ref}` : null;
  }
  const raw = (ref ?? '').trim();
  if (!raw) return null;
  const match = raw.match(/^\[?#?(\d+)\]?$/);
  if (!match) return null;
  const num = Number.parseInt(match[1], 10);
  return num > 0 ? `#${num}` : null;
}

/** 按 `#n` 查找引用来源（兼容 `ref` 为 `#1`、`1` 或 `[#1]`）。 */
export function findCitationByRef(
  citations: readonly RagCitationLike[] | undefined,
  ref?: string | number | null
): RagCitationLike | null {
  const target = normalizeCitationRef(ref);
  if (!target) return null;
  for (const citation of citations ?? []) {
    if (normalizeCitationRef(citation.ref ?? citation.messageId) === target) return citation;
  }
  return null;
}

/**
 * 把回答文本按 `[#n]` 引用标记拆分为普通文本与可点击引用段；
 * 只有能在 citations 中找到对应 `ref` 的标记才具备可跳转 messageId，未知标记仍按原文展示。
 */
export function splitAnswerWithCitations(
  answer: string,
  citations: readonly RagCitationLike[] | undefined = []
): RagAnswerSegment[] {
  const text = answer ?? '';
  if (!text) return [];
  const segments: RagAnswerSegment[] = [];
  const re = /\[#(\d+)\]/g;
  let lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = re.exec(text)) !== null) {
    if (match.index > lastIndex) {
      segments.push({ kind: 'text', text: text.slice(lastIndex, match.index) });
    }
    const ref = `#${match[1]}`;
    const citation = findCitationByRef(citations, ref);
    segments.push({
      kind: 'cite',
      ref,
      label: match[0],
      messageId: citation?.messageId ?? null,
    });
    lastIndex = match.index + match[0].length;
  }
  if (lastIndex < text.length) {
    segments.push({ kind: 'text', text: text.slice(lastIndex) });
  }
  return segments;
}

/** 判定结果卡片应展示的语义态：answered / degraded / empty。 */
export function resolveRagResultKind(result: RagResultLike | null | undefined): RagResultKind {
  if (!result) return 'empty';
  if (result.mode === 'answered') return 'answered';
  if (result.mode === 'empty') return 'empty';
  return 'degraded';
}

/** 诚实告知敏感人事跳过数量；无跳过时返回 null。 */
export function describeRagSensitiveNotice(filteredSensitiveCount?: number): string | null {
  const count = Math.max(0, Math.floor(filteredSensitiveCount ?? 0));
  if (count <= 0) return null;
  return `已按隐私保护跳过 ${count} 封敏感人事邮件`;
}

/** 过滤与去重警告，并移除与专用隐私提示重复的那一条。 */
export function filterRagWarnings(
  warnings: readonly string[] | undefined,
  filteredSensitiveCount?: number
): string[] {
  const sensitiveNotice = describeRagSensitiveNotice(filteredSensitiveCount);
  const out: string[] = [];
  for (const raw of warnings ?? []) {
    const text = (raw ?? '').trim();
    if (!text || text === sensitiveNotice) continue;
    if (!out.includes(text)) out.push(text);
  }
  return out;
}

/** 降级/空态的中性提示文案（answered 态返回空字符串）。 */
export function describeRagResultNotice(result: RagResultLike | null | undefined): string {
  if (!result) return '';
  const kind = resolveRagResultKind(result);
  if (kind === 'answered') return '';
  if (kind === 'degraded') {
    const reason = (result.degradedReason ?? '').trim();
    if (reason) return reason;
    const answer = (result.answer ?? '').trim();
    return answer || 'AI 当前不可用，已展示本地检索命中的相关邮件。';
  }
  const answer = (result.answer ?? '').trim();
  const hint = (result.unansweredHint ?? '').trim();
  return answer || hint || '未在本地缓存中找到相关邮件，可尝试补充关键词。';
}

/** answered 态下的「信息不足」诚实补充说明。 */
export function describeRagUnansweredHint(result: RagResultLike | null | undefined): string {
  if (!result || resolveRagResultKind(result) !== 'answered') return '';
  return (result.unansweredHint ?? '').trim();
}

/** 结果卡片中可点击跳转邮件的 ID 列表（引用优先，降级时回退本地命中），按展示顺序去重。 */
export function collectRagOpenableMessageIds(result: RagResultLike | null | undefined): string[] {
  if (!result) return [];
  const kind = resolveRagResultKind(result);
  const citationIds = (result.citations ?? [])
    .map((citation) => (citation.messageId ?? '').trim())
    .filter(Boolean);
  const fallbackIds = (result.fallbackMatches ?? [])
    .map((match) => (match.messageId ?? '').trim())
    .filter(Boolean);
  const source = kind === 'answered' && citationIds.length > 0 ? citationIds : fallbackIds;
  const out: string[] = [];
  for (const id of source) {
    if (!out.includes(id)) out.push(id);
  }
  return out;
}

/** 置信度文案；未知或空值返回空字符串。 */
export function formatRagConfidence(raw?: string): string {
  switch ((raw ?? '').trim().toLowerCase()) {
    case 'high':
      return '高置信度';
    case 'medium':
      return '中等置信度';
    case 'low':
      return '较低置信度';
    default:
      return '';
  }
}

/** 引用来源卡片使用的本地时间格式 `YYYY-MM-DD HH:mm`；无效时间返回空字符串。 */
export function formatRagCitationTime(unixMs?: number): string {
  if (!unixMs || !Number.isFinite(unixMs) || unixMs <= 0) return '';
  const date = new Date(unixMs);
  if (Number.isNaN(date.getTime())) return '';
  const pad = (value: number) => String(value).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

export interface RagEnterActionInput {
  loading: boolean;
  question: string;
  /** 当前结果对应的提问文本 */
  askedQuestion?: string;
  hasResult: boolean;
  openableCount: number;
  activeIndex: number;
}

export type RagEnterAction = 'ask' | 'open' | 'ignore';

/**
 * AI 模式 Enter 决策：
 * - 请求中或问题为空：忽略；
 * - 已有与当前输入一致的回答且存在可打开来源：打开当前高亮来源；
 * - 其余情况（首次提问、失败重试、问题已修改）：发起新的显式提问。
 */
export function resolveRagEnterAction(input: RagEnterActionInput): RagEnterAction {
  const question = (input.question ?? '').trim();
  if (input.loading || !question) return 'ignore';
  const asked = (input.askedQuestion ?? '').trim();
  if (
    input.hasResult &&
    asked === question &&
    input.openableCount > 0 &&
    input.activeIndex >= 0 &&
    input.activeIndex < input.openableCount
  ) {
    return 'open';
  }
  return 'ask';
}

/** 在可打开来源列表内循环移动高亮下标；列表为空返回 -1。 */
export function moveRagActiveIndex(count: number, activeIndex: number, delta: number): number {
  if (count <= 0) return -1;
  if (activeIndex < 0 || activeIndex >= count) {
    return delta >= 0 ? 0 : count - 1;
  }
  return ((activeIndex + delta) % count + count) % count;
}
