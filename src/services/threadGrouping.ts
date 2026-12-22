/**
 * 列表快捷筛选与可选会话聚合的纯函数。
 *
 * 约定：
 * - 筛选芯片只在 UI 与服务端查询层做正交 AND 组合，不修改邮件原始数据；
 * - 会话聚合只按可靠的会话标识折叠：同账号优先 conversationGuid（归一化 16 字节，
 *   兼容 EWS Base64 / EAS 16 字节 Hex），其次 conversationId（Graph / imap:<root>）；
 *   两者都为空的孤立邮件保持独立行，绝不按主题猜测，也绝不跨账号合并；
 * - flattenVisibleMessageIds / flattenVisibleThreadRows 是屏幕可见行与键盘导航的唯一顺序来源。
 */

export interface ListFilters {
  unread: boolean;
  hasAttachments: boolean;
  starred: boolean;
}

export type ListFilterKey = keyof ListFilters;

export interface QuickFilterableMessage {
  id: string;
  accountId: string;
  conversationId?: string;
  conversationGuid?: string;
  receivedAt: number;
  isRead: boolean;
  hasAttachments: boolean;
  localStarred: boolean;
}

export interface ThreadGroup<T extends QuickFilterableMessage = QuickFilterableMessage> {
  key: string;
  latest: T;
  members: T[];
  messageIds: string[];
  memberCount: number;
  hasUnread: boolean;
  hasAttachments: boolean;
  hasStarred: boolean;
}

export interface ThreadRow<T extends QuickFilterableMessage = QuickFilterableMessage> {
  group: ThreadGroup<T>;
  message: T;
  isRepresentative: boolean;
  collapsed: boolean;
  indented: boolean;
}

export const EMPTY_LIST_FILTERS: ListFilters = {
  unread: false,
  hasAttachments: false,
  starred: false,
};

export function hasActiveListFilters(filters: ListFilters): boolean {
  return filters.unread || filters.hasAttachments || filters.starred;
}

/** 冗余视图（未读 / 星标）下对应芯片固定生效，避免「已筛未读却展示全部未读」的语义冲突。 */
export function effectiveListFilters(filters: ListFilters, view: string): ListFilters {
  if (view === 'unread') return { ...filters, unread: true };
  if (view === 'starred') return { ...filters, starred: true };
  return filters;
}

/**
 * 全局搜索是跨视图检索，不能叠加「未读 / 星标视图」的锁定芯片，否则用户搜索历史已读邮件
 * 会被静默筛空；搜索态只保留用户自己显式开启的快捷筛选，退出搜索后再恢复视图锁定。
 */
export function resolveListFilters(
  filters: ListFilters,
  view: string,
  searchActive: boolean
): ListFilters {
  return searchActive ? { ...filters } : effectiveListFilters(filters, view);
}

/** 当前视图锁定、用户不能通过点击取消的芯片。 */
export function isListFilterLocked(key: ListFilterKey, view: string): boolean {
  return (key === 'unread' && view === 'unread') || (key === 'starred' && view === 'starred');
}

/** 是否存在用户自己开启、可通过「清除」归零的筛选（不含视图锁定的芯片）。 */
export function hasClearableListFilters(filters: ListFilters, view: string): boolean {
  if (filters.hasAttachments) return true;
  if (filters.unread && view !== 'unread') return true;
  if (filters.starred && view !== 'starred') return true;
  return false;
}

export function toggleListFilter(filters: ListFilters, key: ListFilterKey): ListFilters {
  return { ...filters, [key]: !filters[key] };
}

/** 搜索结果态本地过滤：保持原数组顺序与引用，不触发新的远端检索。 */
export function applyQuickFilters<T extends QuickFilterableMessage>(
  messages: readonly T[],
  filters: ListFilters
): T[] {
  if (!hasActiveListFilters(filters)) return [...messages];
  return messages.filter((message) => {
    if (filters.unread && message.isRead) return false;
    if (filters.hasAttachments && !message.hasAttachments) return false;
    if (filters.starred && !message.localStarred) return false;
    return true;
  });
}

/** 将 EWS Base64 / EAS 16 字节 Hex 会话 GUID 归一化为 32 位小写十六进制。 */
function extractConversationGuidHex(raw: string): string {
  const value = raw.trim();
  if (!value) return '';
  if (/^[0-9a-fA-F]{32}$/.test(value)) return value.toLowerCase();
  try {
    const binary = atob(value);
    if (binary.length >= 16) {
      let hex = '';
      for (let i = binary.length - 16; i < binary.length; i += 1) {
        hex += binary.charCodeAt(i).toString(16).padStart(2, '0');
      }
      return hex;
    }
  } catch {
    // 非 Base64 标识（Graph 不透明 ID / imap:<root> 等）走原始值兜底
  }
  return '';
}

function threadKeyForMessage(message: QuickFilterableMessage): string {
  const accountPrefix = message.accountId;
  const guidRaw = (message.conversationGuid ?? '').trim();
  if (guidRaw) {
    const hex = extractConversationGuidHex(guidRaw);
    return `${accountPrefix}\u001fg:${hex || `raw:${guidRaw.toLowerCase()}`}`;
  }
  const convRaw = (message.conversationId ?? '').trim();
  if (convRaw) {
    const hex = extractConversationGuidHex(convRaw);
    if (hex) return `${accountPrefix}\u001fg:${hex}`;
    return `${accountPrefix}\u001fc:${convRaw}`;
  }
  // 没有可靠会话标识的孤立邮件保持独立行，避免同名主题「周报」被误折叠。
  return `${accountPrefix}\u001fs:${message.id}`;
}

/**
 * 按会话聚合当前已加载列表：组按组内最新邮件时间降序，成员按时间降序。
 * 单封邮件同样返回单成员组，便于调用方统一渲染与导航。
 */
export function groupMessagesByThread<T extends QuickFilterableMessage>(
  messages: readonly T[]
): ThreadGroup<T>[] {
  interface Bucket {
    key: string;
    firstIndex: number;
    entries: { message: T; index: number }[];
  }
  const buckets = new Map<string, Bucket>();
  messages.forEach((message, index) => {
    const key = threadKeyForMessage(message);
    const bucket = buckets.get(key);
    if (bucket) {
      bucket.entries.push({ message, index });
    } else {
      buckets.set(key, { key, firstIndex: index, entries: [{ message, index }] });
    }
  });

  const groups: (ThreadGroup<T> & { firstIndex: number })[] = [];
  for (const bucket of buckets.values()) {
    const ordered = [...bucket.entries].sort(
      (a, b) => b.message.receivedAt - a.message.receivedAt || a.index - b.index
    );
    const members = ordered.map((entry) => entry.message);
    const latest = members[0];
    groups.push({
      key: bucket.key,
      latest,
      members,
      messageIds: members.map((member) => member.id),
      memberCount: members.length,
      hasUnread: members.some((member) => !member.isRead),
      hasAttachments: members.some((member) => member.hasAttachments),
      hasStarred: members.some((member) => member.localStarred),
      firstIndex: bucket.firstIndex,
    });
  }
  groups.sort(
    (a, b) => b.latest.receivedAt - a.latest.receivedAt || a.firstIndex - b.firstIndex
  );
  return groups.map(({ firstIndex: _firstIndex, ...group }) => group);
}

/** 屏幕可见行：折叠组只显示代表行（最新一封），展开组依次显示代表行与其余成员。 */
export function flattenVisibleThreadRows<T extends QuickFilterableMessage>(
  groups: readonly ThreadGroup<T>[],
  expandedThreadKeys: Iterable<string>
): ThreadRow<T>[] {
  const expanded =
    expandedThreadKeys instanceof Set
      ? expandedThreadKeys
      : new Set<string>(expandedThreadKeys);
  const rows: ThreadRow<T>[] = [];
  for (const group of groups) {
    if (group.memberCount <= 1) {
      rows.push({
        group,
        message: group.latest,
        isRepresentative: true,
        collapsed: false,
        indented: false,
      });
      continue;
    }
    const isExpanded = expanded.has(group.key);
    rows.push({
      group,
      message: group.latest,
      isRepresentative: true,
      collapsed: !isExpanded,
      indented: false,
    });
    if (isExpanded) {
      for (const member of group.members.slice(1)) {
        rows.push({
          group,
          message: member,
          isRepresentative: false,
          collapsed: false,
          indented: true,
        });
      }
    }
  }
  return rows;
}

/** J/K/↑/↓ 导航和屏幕行共用的可见顺序，绝不落入折叠组里隐藏的邮件。 */
export function flattenVisibleMessageIds<T extends QuickFilterableMessage>(
  groups: readonly ThreadGroup<T>[],
  expandedThreadKeys: Iterable<string>
): string[] {
  return flattenVisibleThreadRows(groups, expandedThreadKeys).map((row) => row.message.id);
}

/** 找到某封邮件所属的会话组（用于通知定位 / 详情页脉络条衔接 / 右键整组操作）。 */
export function findThreadGroupForMessage<T extends QuickFilterableMessage>(
  groups: readonly ThreadGroup<T>[],
  messageId: string | null | undefined
): ThreadGroup<T> | null {
  if (!messageId) return null;
  return groups.find((group) => group.messageIds.includes(messageId)) ?? null;
}

/**
 * 当前选中邮件在可见行中的游标位置。
 * 若选中的是折叠组内非最新的一封（例如从详情页脉络条打开），仍定位到该组代表行，
 * 保证 J/K 从屏幕看到的这一行继续移动。
 */
export function visibleRowIndexForMessage<T extends QuickFilterableMessage>(
  rows: readonly ThreadRow<T>[],
  messageId: string | null | undefined
): number {
  if (!messageId) return -1;
  const direct = rows.findIndex((row) => row.message.id === messageId);
  if (direct >= 0) return direct;
  return rows.findIndex(
    (row) => row.isRepresentative && row.group.messageIds.includes(messageId)
  );
}

/**
 * 一行在批量选择语义下对应的全部 message ID：
 * 折叠的多成员会话组代表行展开为整组 ID；展开态成员行与普通单独行只返回自身。
 */
export function threadRowMessageIds<T extends QuickFilterableMessage>(
  row: ThreadRow<T>
): string[] {
  if (row.isRepresentative && row.collapsed && row.group.memberCount > 1) {
    return [...row.group.messageIds];
  }
  return [row.message.id];
}

/** ⌘/Ctrl 点击一行：整组全选时取消整组，否则补齐整组（单封行即普通切换）。 */
export function toggleThreadRowSelection<T extends QuickFilterableMessage>(
  checkedIds: readonly string[],
  row: ThreadRow<T>
): string[] {
  const next = new Set(checkedIds);
  const ids = threadRowMessageIds(row);
  const allChecked = ids.every((id) => next.has(id));
  for (const id of ids) {
    if (allChecked) next.delete(id);
    else next.add(id);
  }
  return Array.from(next);
}

/**
 * Shift 区间连选：区间内每个折叠组都按整组 ID 计入，展开成员与单独行按自身计入，
 * 确保勾选框、批量计数与批量操作看到的是同一批邮件。
 */
export function selectThreadRowRange<T extends QuickFilterableMessage>(
  checkedIds: readonly string[],
  rows: readonly ThreadRow<T>[],
  anchorMessageId: string,
  targetMessageId: string
): string[] | null {
  const start = rows.findIndex((row) => row.message.id === anchorMessageId);
  const end = rows.findIndex((row) => row.message.id === targetMessageId);
  if (start === -1 || end === -1) return null;
  const [lo, hi] = start < end ? [start, end] : [end, start];
  const next = new Set(checkedIds);
  for (let i = lo; i <= hi; i += 1) {
    for (const id of threadRowMessageIds(rows[i])) next.add(id);
  }
  return Array.from(next);
}
