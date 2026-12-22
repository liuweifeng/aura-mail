/**
 * Undo Send 延迟发送队列的前端纯逻辑：
 * 倒计时/进度格式化、队列事件状态归并、失败警示与撤销恢复快照合并。
 * 不依赖 React 与 DOM，便于 node:test 直接验证前端交互状态机。
 */

export type SendQueueStateValue = 'queued' | 'canceled' | 'dispatching' | 'sent' | 'failed';

export type ComposeModeValue = 'compose' | 'reply' | 'reply-all' | 'forward';

export interface OutgoingAttachmentLike {
  path: string;
  name: string;
  sizeBytes: number;
  contentType: string;
}

export interface InlineAttachmentLike {
  contentId: string;
  path: string;
  name: string;
  contentType: string;
}

export interface PendingSendViewLike {
  id: string;
  idempotencyKey?: string;
  kind: string;
  accountId: string;
  draftId: string;
  messageId?: string;
  replyAll?: boolean;
  subject: string;
  toSummary: string[];
  sendAtMs: number;
  createdAtMs: number;
  dispatchedAtMs?: number;
  state: SendQueueStateValue;
  error?: string;
  attachments?: OutgoingAttachmentLike[];
  inlineAttachments?: InlineAttachmentLike[];
}

export interface SendQueueUpdatedLike {
  item?: PendingSendViewLike;
  items: PendingSendViewLike[];
  activeCount: number;
  timestamp: number;
}

export interface SendQueueFailure {
  queueId: string;
  subject: string;
  error: string;
  draftId: string;
  accountId: string;
  failedAt: number;
}

export interface SendQueueUiState {
  active: PendingSendViewLike[];
  failures: SendQueueFailure[];
}

export interface CancelDraftLike {
  id: string;
  accountId?: string;
  replyToMessageId?: string;
  to?: string;
  cc?: string;
  bcc?: string;
  subject?: string;
  body?: string;
  remoteId?: string;
  syncedToServer?: boolean;
  updatedAt?: number;
  attachments?: unknown[];
}

export interface QueuedSendSnapshotLike {
  kind?: string;
  accountId?: string;
  draftId?: string;
  messageId?: string;
  replyAll?: boolean;
  to?: string[];
  cc?: string[];
  bcc?: string[];
  subject?: string;
  body?: string;
  bodyHtml?: string;
  importance?: string;
  attachmentPaths?: string[];
  attachments?: OutgoingAttachmentLike[];
  inlineAttachments?: InlineAttachmentLike[];
}

export interface CancelSendResultLike {
  cancelled: boolean;
  reason?: string;
  queueId?: string;
  draftId?: string;
  draft?: CancelDraftLike;
  snapshot?: QueuedSendSnapshotLike;
}

export interface ComposeRecoveryLike {
  mode?: string;
  replyToMessageId?: string;
  quotedMessage?: unknown;
  draft?: CancelDraftLike;
  attachments?: OutgoingAttachmentLike[];
  inlineImages?: (InlineAttachmentLike & { previewDataUrl?: string })[];
  highImportance?: boolean;
  includeRichSignature?: boolean;
  editorMode?: string;
}

export interface RestoredCompose {
  mode: ComposeModeValue;
  replyToMessageId?: string;
  draft: {
    id: string;
    accountId: string;
    replyToMessageId?: string;
    to: string;
    cc: string;
    bcc: string;
    subject: string;
    body: string;
    remoteId?: string;
    syncedToServer?: boolean;
    updatedAt?: number;
    attachments?: unknown[];
  };
  attachments: OutgoingAttachmentLike[];
  inlineImages: (InlineAttachmentLike & { previewDataUrl: string })[];
  highImportance: boolean;
  includeRichSignature: boolean;
  editorMode?: 'write' | 'split' | 'preview';
}

/** 后端 SendSettings.UndoSendSeconds 允许值：0 关闭、5 / 8（默认）/ 10 秒。 */
export const UNDO_SEND_SECONDS_OPTIONS = [0, 5, 8, 10] as const;
export const DEFAULT_UNDO_SEND_SECONDS = 8;
export const SEND_QUEUE_TOAST_MAX_ACTIVE = 3;
export const SEND_QUEUE_FAILURE_MAX = 3;

export const EMPTY_SEND_QUEUE_UI_STATE: SendQueueUiState = { active: [], failures: [] };

export function normalizeUndoSendSeconds(value: unknown): number {
  let num: number;
  if (typeof value === 'number') {
    num = value;
  } else if (typeof value === 'string' && value.trim() !== '') {
    num = Number(value);
  } else {
    return DEFAULT_UNDO_SEND_SECONDS;
  }
  if (num === 0 || num === 5 || num === 8 || num === 10) return num;
  return DEFAULT_UNDO_SEND_SECONDS;
}

export function remainingSendSeconds(sendAtMs: number, nowMs: number): number {
  if (!Number.isFinite(sendAtMs) || !Number.isFinite(nowMs)) return 0;
  return Math.max(0, Math.ceil((sendAtMs - nowMs) / 1000));
}

export function formatSendQueueCountdown(sendAtMs: number, nowMs: number): string {
  const seconds = remainingSendSeconds(sendAtMs, nowMs);
  return seconds > 0 ? `${seconds}s` : '即将发送';
}

export function sendQueueProgressPercent(
  sendAtMs: number,
  createdAtMs: number,
  nowMs: number
): number {
  const total = sendAtMs - createdAtMs;
  if (!Number.isFinite(total) || total <= 0) return 100;
  const elapsed = nowMs - createdAtMs;
  if (!Number.isFinite(elapsed)) return 0;
  return Math.max(0, Math.min(100, Math.round((elapsed / total) * 100)));
}

export function formatSendQueueSubject(subject?: string): string {
  const trimmed = (subject || '').trim();
  return trimmed || '（无主题）';
}

export function formatSendFailureHint(error?: string): string {
  const detail = (error || '').trim();
  if (detail) {
    return `${detail}；草稿已保留，请先到「已发送」确认或打开草稿核对后重试，避免重复发送。`;
  }
  return '发送结果未知，草稿已保留；请先到「已发送」确认后再决定是否重试，避免重复发送。';
}

/**
 * 队列请求被后端确定性拒绝（校验失败、账号暂停/只读、草稿落库失败等）后允许轮换幂等键；
 * 唯独「请勿重复发送」说明该键已在队列/短期幂等表内，保留原键避免换键造成重复投递。
 */
export function shouldRotateSendIdempotencyKey(errorMessage?: string): boolean {
  const message = (errorMessage || '').trim();
  if (!message) return false;
  if (message.includes('请勿重复发送')) return false;
  return true;
}

export function createSendIdempotencyKey(): string {
  try {
    const cryptoObj = globalThis.crypto;
    if (cryptoObj && typeof cryptoObj.randomUUID === 'function') {
      return cryptoObj.randomUUID();
    }
    if (cryptoObj && typeof cryptoObj.getRandomValues === 'function') {
      const bytes = new Uint8Array(16);
      cryptoObj.getRandomValues(bytes);
      bytes[6] = (bytes[6] & 0x0f) | 0x40;
      bytes[8] = (bytes[8] & 0x3f) | 0x80;
      const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
      return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
    }
  } catch {
    // 忽略安全上下文限制，退化为本地随机键
  }
  return `send-${Date.now()}-${Math.random().toString(36).slice(2, 10)}`;
}

function dedupeAndSortActive(items: readonly PendingSendViewLike[] | undefined): PendingSendViewLike[] {
  if (!Array.isArray(items)) return [];
  const byId = new Map<string, PendingSendViewLike>();
  for (const item of items) {
    if (!item || !item.id) continue;
    if (item.state !== 'queued' && item.state !== 'dispatching') continue;
    byId.set(item.id, item);
  }
  return Array.from(byId.values()).sort((a, b) => {
    if (a.createdAtMs !== b.createdAtMs) return a.createdAtMs - b.createdAtMs;
    return a.id.localeCompare(b.id);
  });
}

export function applyPendingSendList(
  state: SendQueueUiState,
  items: readonly PendingSendViewLike[] | null | undefined
): SendQueueUiState {
  return {
    active: dedupeAndSortActive(items || []),
    failures: state.failures,
  };
}

export function applySendQueueEvent(
  state: SendQueueUiState,
  payload: SendQueueUpdatedLike | null | undefined
): SendQueueUiState {
  if (!payload) return state;
  const sourceItems = Array.isArray(payload.items) ? payload.items : state.active;
  let active = dedupeAndSortActive(sourceItems);
  let failures = state.failures;
  const item = payload.item;
  if (item) {
    if (item.state === 'failed') {
      active = active.filter((it) => it.id !== item.id);
      const failure: SendQueueFailure = {
        queueId: item.id,
        subject: formatSendQueueSubject(item.subject),
        error: formatSendFailureHint(item.error),
        draftId: item.draftId,
        accountId: item.accountId,
        failedAt: payload.timestamp || Date.now(),
      };
      failures = [failure, ...failures.filter((f) => f.queueId !== item.id)].slice(
        0,
        SEND_QUEUE_FAILURE_MAX
      );
    } else if (item.state === 'queued' || item.state === 'dispatching') {
      active = dedupeAndSortActive([...active.filter((it) => it.id !== item.id), item]);
      failures = failures.filter((f) => f.queueId !== item.id);
    } else {
      active = active.filter((it) => it.id !== item.id);
      if (item.state === 'canceled') {
        failures = failures.filter((f) => f.queueId !== item.id);
      }
    }
  }
  return { active, failures };
}

export function withoutSendQueueItem(state: SendQueueUiState, queueId: string): SendQueueUiState {
  return {
    active: state.active.filter((it) => it.id !== queueId),
    failures: state.failures.filter((f) => f.queueId !== queueId),
  };
}

export function dismissSendQueueFailure(state: SendQueueUiState, queueId: string): SendQueueUiState {
  return {
    active: state.active,
    failures: state.failures.filter((f) => f.queueId !== queueId),
  };
}

export function visibleSendQueueItems(active: readonly PendingSendViewLike[]): {
  visible: PendingSendViewLike[];
  hiddenCount: number;
} {
  const visible = active.slice(0, SEND_QUEUE_TOAST_MAX_ACTIVE);
  return { visible, hiddenCount: Math.max(0, active.length - visible.length) };
}

export function composeModeFromQueueKind(kind?: string): ComposeModeValue {
  switch ((kind || '').trim()) {
    case 'reply':
      return 'reply';
    case 'reply-all':
      return 'reply-all';
    case 'forward':
      return 'forward';
    default:
      return 'compose';
  }
}

function normalizeEditorMode(mode?: string): 'write' | 'split' | 'preview' | undefined {
  switch ((mode || '').trim()) {
    case 'write':
    case 'split':
    case 'preview':
      return mode as 'write' | 'split' | 'preview';
    default:
      return undefined;
  }
}

function normalizeComposeMode(mode?: string): ComposeModeValue | null {
  switch ((mode || '').trim()) {
    case 'compose':
    case 'reply':
    case 'reply-all':
    case 'forward':
      return mode as ComposeModeValue;
    default:
      return null;
  }
}

function joinRecipients(list?: readonly string[]): string {
  if (!Array.isArray(list) || list.length === 0) return '';
  return list
    .map((item) => (item || '').trim())
    .filter(Boolean)
    .join(', ');
}

export function buildRestoredComposeFromCancel(
  result: CancelSendResultLike | null | undefined,
  recovery?: ComposeRecoveryLike | null
): RestoredCompose | null {
  if (!result || !result.cancelled) return null;
  const snapshot = result.snapshot;
  const draft = result.draft;
  const recoveryDraft = recovery?.draft;
  const mode =
    normalizeComposeMode(recovery?.mode) ??
    composeModeFromQueueKind(snapshot?.kind || (draft?.replyToMessageId ? 'reply' : 'send'));
  const replyToMessageId =
    draft?.replyToMessageId ||
    snapshot?.messageId ||
    recoveryDraft?.replyToMessageId ||
    recovery?.replyToMessageId ||
    undefined;
  const id = draft?.id || result.draftId || snapshot?.draftId || recoveryDraft?.id || '';
  const attachments =
    recovery?.attachments && recovery.attachments.length > 0
      ? recovery.attachments
      : snapshot?.attachments || [];
  const inlineImages =
    recovery?.inlineImages && recovery.inlineImages.length > 0
      ? recovery.inlineImages.map((img) => ({
          contentId: img.contentId,
          path: img.path,
          name: img.name,
          contentType: img.contentType,
          previewDataUrl: img.previewDataUrl || '',
        }))
      : (snapshot?.inlineAttachments || []).map((img) => ({
          contentId: img.contentId,
          path: img.path,
          name: img.name,
          contentType: img.contentType,
          previewDataUrl: '',
        }));
  const draftAttachments = draft?.attachments ?? recoveryDraft?.attachments;
  return {
    mode,
    replyToMessageId,
    draft: {
      id,
      accountId: draft?.accountId || snapshot?.accountId || recoveryDraft?.accountId || '',
      replyToMessageId,
      to: draft?.to || joinRecipients(snapshot?.to) || recoveryDraft?.to || '',
      cc: draft?.cc || joinRecipients(snapshot?.cc) || recoveryDraft?.cc || '',
      bcc: draft?.bcc || joinRecipients(snapshot?.bcc) || recoveryDraft?.bcc || '',
      subject: draft?.subject || snapshot?.subject || recoveryDraft?.subject || '',
      // 显式空正文必须优先于带纯文本签名的发送快照，避免撤销后多出一段签名并在重发时重复追加。
      body: draft?.body ?? recoveryDraft?.body ?? snapshot?.body ?? '',
      remoteId: draft?.remoteId || recoveryDraft?.remoteId,
      syncedToServer: draft?.syncedToServer ?? recoveryDraft?.syncedToServer,
      updatedAt: draft?.updatedAt || recoveryDraft?.updatedAt || Date.now(),
      attachments: draftAttachments,
    },
    attachments: attachments.map((att) => ({ ...att })),
    inlineImages,
    highImportance: recovery?.highImportance ?? snapshot?.importance === 'high',
    includeRichSignature: recovery?.includeRichSignature ?? true,
    editorMode: normalizeEditorMode(recovery?.editorMode),
  };
}

/** 失败条目缺少内存恢复快照时（例如主窗口重挂载后），用后端脱敏视图兜底重建附件元信息。 */
export function createRecoveryFromPendingView(view: PendingSendViewLike): ComposeRecoveryLike {
  return {
    mode: composeModeFromQueueKind(view.kind),
    replyToMessageId: view.messageId,
    draft: {
      id: view.draftId,
      accountId: view.accountId,
      replyToMessageId: view.messageId,
      subject: view.subject,
      body: '',
    },
    attachments: (view.attachments || []).map((att) => ({ ...att })),
    inlineImages: (view.inlineAttachments || []).map((img) => ({
      contentId: img.contentId,
      path: img.path,
      name: img.name,
      contentType: img.contentType,
      previewDataUrl: '',
    })),
    highImportance: false,
    includeRichSignature: true,
  };
}
