/**
 * ⌘K 全局命令面板的纯逻辑层：模式路由、命令构建与模糊过滤、键盘导航与派发决策，
 * 以及结构化搜索结果的轻量展示辅助（仅提示与快捷芯片，语法语义始终以 Go 单源解析器为准）。
 * 不依赖 React / DOM，便于 Node 单测直连。
 */

export type CommandPaletteMode = 'command' | 'search' | 'ai';

export const COMMAND_PALETTE_MODE_ORDER: readonly CommandPaletteMode[] = ['command', 'search', 'ai'];

/** 搜索模式本地检索防抖：方案要求 0ms–120ms 内完成，不触发任何网络或模型请求。 */
export const PALETTE_SEARCH_DEBOUNCE_MS = 120;

export type CommandPaletteView =
  | 'today'
  | 'inbox'
  | 'unread'
  | 'starred'
  | 'drafts'
  | 'snoozed'
  | 'archived';

export type CommandPaletteSettingsSection =
  | 'accounts'
  | 'appearance'
  | 'cache'
  | 'safety'
  | 'ai-roadmap'
  | 'mcp'
  | 'updates';

export type CommandPaletteIconKey =
  | 'account'
  | 'layers'
  | 'folder'
  | 'today'
  | 'inbox'
  | 'unread'
  | 'starred'
  | 'drafts'
  | 'snoozed'
  | 'archived'
  | 'compose'
  | 'sync'
  | 'sparkles'
  | 'settings'
  | 'search'
  | 'cloud'
  | 'mail'
  | 'ai';

export type CommandPaletteAction =
  | { type: 'select-account'; accountId: string }
  | { type: 'select-view'; view: CommandPaletteView }
  | { type: 'select-folder'; accountId: string; folderId: string }
  | { type: 'compose' }
  | { type: 'sync' }
  | { type: 'open-settings'; section: CommandPaletteSettingsSection }
  | { type: 'run-ai-triage' }
  | { type: 'toggle-conversation-grouping' }
  | { type: 'open-message'; messageId: string }
  | { type: 'open-full-search'; query: string }
  | { type: 'search-server-history'; query: string }
  | { type: 'ask-ai'; query: string };

export interface CommandPaletteMessageMeta {
  sender: string;
  senderEmail: string;
  preview: string;
  receivedAt: number;
  accountLabel: string;
  isRead: boolean;
  isStarred: boolean;
  hasAttachments: boolean;
}

export interface CommandPaletteItem {
  id: string;
  kind: 'command' | 'message' | 'jump' | 'ai';
  group: string;
  label: string;
  subtitle?: string;
  keywords?: string[];
  shortcut?: string;
  checked?: boolean;
  disabled?: boolean;
  iconKey?: CommandPaletteIconKey;
  action: CommandPaletteAction;
  message?: CommandPaletteMessageMeta;
}

// ---- 模式路由与显式触发 ----

export interface ResolvedPaletteInput {
  mode: CommandPaletteMode;
  /** 当前模式实际使用的查询文本（已剥离 `>` / `?` / `？` 模式前缀）。 */
  query: string;
  commandRequestedByPrefix: boolean;
  aiRequestedByPrefix: boolean;
}

/**
 * 解析输入栏当前应处的模式：
 * - `>` 前缀显式进入命令模式；
 * - `?` / `？` 前缀显式指向 AI 问答（仍须按 Enter 或点击底部显式项才会触发，绝不随打字自动请求）；
 * - 显式切换过模式标签时尊重标签选择；
 * - 默认空输入为命令模式，有输入为本地结构化搜索模式（零 Token）。
 */
export function resolvePaletteInput(
  input: string,
  explicitMode: CommandPaletteMode | null
): ResolvedPaletteInput {
  const raw = input ?? '';
  const trimmedStart = raw.replace(/^\s+/, '');
  if (trimmedStart.startsWith('>')) {
    return {
      mode: 'command',
      query: trimmedStart.slice(1).trim(),
      commandRequestedByPrefix: true,
      aiRequestedByPrefix: false,
    };
  }
  if (trimmedStart.startsWith('?') || trimmedStart.startsWith('？')) {
    return {
      mode: 'ai',
      query: trimmedStart.slice(1).trim(),
      commandRequestedByPrefix: false,
      aiRequestedByPrefix: true,
    };
  }
  if (explicitMode) {
    return {
      mode: explicitMode,
      query: raw.trim(),
      commandRequestedByPrefix: false,
      aiRequestedByPrefix: false,
    };
  }
  const query = raw.trim();
  return {
    mode: query ? 'search' : 'command',
    query,
    commandRequestedByPrefix: false,
    aiRequestedByPrefix: false,
  };
}

/** Tab / 点击模式标签时按「命令 → 搜索 → AI 问答」循环切换。 */
export function cyclePaletteMode(
  mode: CommandPaletteMode,
  direction: 1 | -1 = 1
): CommandPaletteMode {
  const index = COMMAND_PALETTE_MODE_ORDER.indexOf(mode);
  const next = (index + direction + COMMAND_PALETTE_MODE_ORDER.length) % COMMAND_PALETTE_MODE_ORDER.length;
  return COMMAND_PALETTE_MODE_ORDER[next];
}

/** 切换到指定模式时剥离已有的 `>` / `?` / `？` 前缀并复用原查询文本。 */
export function switchPaletteMode(
  target: CommandPaletteMode,
  input: string
): { explicitMode: CommandPaletteMode; input: string } {
  const raw = input ?? '';
  const trimmedStart = raw.replace(/^\s+/, '');
  let next = raw;
  if (
    trimmedStart.startsWith('>') ||
    trimmedStart.startsWith('?') ||
    trimmedStart.startsWith('？')
  ) {
    next = trimmedStart.slice(1).replace(/^\s+/, '');
  }
  return { explicitMode: target, input: next };
}

/** 仅当处于 AI 模式且问题非空时返回问题；作为 Enter / 底部显式项的唯一 AI 触发闸门。 */
export function explicitAIQuestion(resolved: ResolvedPaletteInput): string | null {
  if (resolved.mode !== 'ai') return null;
  const question = resolved.query.trim();
  return question || null;
}

// ---- 键盘与快捷键判定 ----

export interface PaletteKeyboardEventLike {
  key: string;
  isComposing?: boolean;
  keyCode?: number;
  shiftKey?: boolean;
  metaKey?: boolean;
  ctrlKey?: boolean;
  altKey?: boolean;
}

/** 中文输入法组合态保护：组合期间的 Enter / Esc / 方向键全部交还输入法处理。 */
export function isImeComposingEvent(e: PaletteKeyboardEventLike): boolean {
  return Boolean(e.isComposing) || e.keyCode === 229;
}

/** ⌘K / Ctrl+K 全局命令面板快捷键（IME 组合态不触发）。 */
export function isPaletteShortcut(e: PaletteKeyboardEventLike): boolean {
  if (isImeComposingEvent(e)) return false;
  if (!(e.metaKey || e.ctrlKey) || e.altKey) return false;
  return (e.key || '').toLowerCase() === 'k';
}

export type PaletteKeyAction =
  | { type: 'ignore' }
  | { type: 'clear-input' }
  | { type: 'close' }
  | { type: 'move'; delta: 1 | -1 }
  | { type: 'activate' }
  | { type: 'cycle-mode'; direction: 1 | -1 };

export interface PaletteKeyActionInput extends PaletteKeyboardEventLike {
  inputEmpty: boolean;
  itemCount: number;
  activeIndex: number;
  mode: CommandPaletteMode;
}

/**
 * 面板内键盘语义：↑/↓ 移动、Enter 派发、Tab/Shift+Tab 切换模式、
 * Esc 先清空输入再关闭；所有带修饰键的组合键与 IME 组合态一律忽略。
 */
export function resolvePaletteKeyAction(e: PaletteKeyActionInput): PaletteKeyAction {
  if (isImeComposingEvent(e)) return { type: 'ignore' };
  if (e.metaKey || e.ctrlKey || e.altKey) return { type: 'ignore' };
  if (e.key === 'Escape') {
    return e.inputEmpty ? { type: 'close' } : { type: 'clear-input' };
  }
  if (e.key === 'Tab') {
    return { type: 'cycle-mode', direction: e.shiftKey ? -1 : 1 };
  }
  if (e.key === 'ArrowDown') return { type: 'move', delta: 1 };
  if (e.key === 'ArrowUp') return { type: 'move', delta: -1 };
  if (e.key === 'Enter') {
    if (e.mode === 'ai') return { type: 'activate' };
    if (e.itemCount === 0) return { type: 'ignore' };
    return { type: 'activate' };
  }
  return { type: 'ignore' };
}

export function firstEnabledIndex(items: readonly { disabled?: boolean }[]): number {
  return items.findIndex((item) => !item.disabled);
}

/** 在可选项之间循环移动（跳过禁用项）；上下方向键永不把焦点停在禁用项上。 */
export function movePaletteIndex(
  items: readonly { disabled?: boolean }[],
  activeIndex: number,
  delta: number
): number {
  const enabled = items
    .map((item, index) => (item.disabled ? -1 : index))
    .filter((index) => index >= 0);
  if (enabled.length === 0) return -1;
  const currentPos = enabled.indexOf(activeIndex);
  if (currentPos === -1) {
    if (delta >= 0) {
      return enabled.find((index) => index > activeIndex) ?? enabled[0];
    }
    const before = enabled.filter((index) => index < activeIndex);
    return before.length > 0 ? before[before.length - 1] : enabled[enabled.length - 1];
  }
  const step = delta >= 0 ? 1 : -1;
  return enabled[(currentPos + step + enabled.length) % enabled.length];
}

// ---- 命令构建与模糊过滤 ----

export interface CommandPaletteAccountLike {
  id: string;
  label: string;
  email: string;
  paused?: boolean;
}

export interface CommandPaletteFolderLike {
  id: string;
  accountId: string;
  displayName: string;
  folderType: string;
}

export interface CommandPaletteContext {
  accounts: readonly CommandPaletteAccountLike[];
  folders: readonly CommandPaletteFolderLike[];
  activeAccountId: string;
  activeView: string;
  activeFolderId: string | null;
  syncing?: boolean;
  aiTriaging?: boolean;
  /** 对接 Step 2 会话聚合：仅当上层提供开关时才出现该命令。 */
  conversationGrouping?: { enabled: boolean } | null;
}

const VIEW_COMMANDS: {
  id: CommandPaletteView;
  label: string;
  shortcut: string;
  iconKey: CommandPaletteIconKey;
  keywords: string[];
}[] = [
  { id: 'today', label: '今日聚焦', shortcut: '⌘1', iconKey: 'today', keywords: ['today', 'focus', '今日', '聚焦', '指挥台'] },
  { id: 'inbox', label: '收件箱', shortcut: '⌘2', iconKey: 'inbox', keywords: ['inbox', '收件箱'] },
  { id: 'unread', label: '未读邮件', shortcut: '⌘3', iconKey: 'unread', keywords: ['unread', '未读'] },
  { id: 'starred', label: '星标邮件', shortcut: '⌘4', iconKey: 'starred', keywords: ['starred', 'star', '星标'] },
  { id: 'drafts', label: '草稿箱', shortcut: '⌘5', iconKey: 'drafts', keywords: ['drafts', 'draft', '草稿'] },
  { id: 'snoozed', label: '稍后处理', shortcut: '⌘6', iconKey: 'snoozed', keywords: ['snoozed', 'snooze', '稍后'] },
  { id: 'archived', label: '本地归档', shortcut: '⌘7', iconKey: 'archived', keywords: ['archived', 'archive', '归档'] },
];

const SETTINGS_COMMANDS: {
  id: CommandPaletteSettingsSection;
  label: string;
  keywords: string[];
}[] = [
  { id: 'accounts', label: '邮箱账号', keywords: ['accounts', 'account', '账号', '邮箱', '添加账号', '发件人'] },
  { id: 'ai-roadmap', label: 'AI 助手', keywords: ['ai', 'assistant', 'ai 助手', 'ai助手', '模型', '摘要', '拟稿'] },
  { id: 'mcp', label: 'MCP 与 Agent', keywords: ['mcp', 'agent', 'mcp 与 agent', '本地 agent', 'mcp server'] },
  { id: 'appearance', label: '外观与字体', keywords: ['appearance', '外观', '字体', '主题', '缩放', '字号'] },
  { id: 'cache', label: '同步与空间', keywords: ['cache', '同步', '空间', '缓存', '通知', '菜单栏'] },
  { id: 'safety', label: '隐私与安全', keywords: ['safety', '隐私', '安全', '只读', '凭证'] },
  { id: 'updates', label: '软件更新', keywords: ['updates', '更新', '版本', '升级'] },
];

/**
 * 构建命令模式的全部条目（顺序即分组展示顺序）：
 * 操作 → 账号 → 视图 → 文件夹 → 设置。严禁包含发送 / 删除 / 移动等破坏性命令（永久 Draft-Only）。
 */
export function buildCommandPaletteItems(context: CommandPaletteContext): CommandPaletteItem[] {
  const items: CommandPaletteItem[] = [];
  const activeAccounts = context.accounts.filter((account) => !account.paused);
  const accountLabel = (accountId: string) => {
    const found = context.accounts.find((account) => account.id === accountId);
    if (!found) return accountId;
    return (found.label || found.email || accountId).trim();
  };

  // 操作
  items.push({
    id: 'action:compose',
    kind: 'command',
    group: '操作',
    label: '撰写新邮件',
    subtitle: '打开空白草稿（发送前始终由你显式确认）',
    keywords: ['compose', 'new', 'write', 'mail', '撰写', '新邮件', '写信'],
    shortcut: 'C',
    iconKey: 'compose',
    action: { type: 'compose' },
  });
  items.push({
    id: 'action:sync',
    kind: 'command',
    group: '操作',
    label: '立即同步邮件',
    subtitle: context.syncing
      ? '正在同步…'
      : context.activeAccountId !== 'all'
        ? `同步账号「${accountLabel(context.activeAccountId)}」`
        : '同步全部启用账号',
    keywords: ['sync', 'refresh', 'now', '同步', '刷新', '收取'],
    shortcut: '⌘⇧R',
    iconKey: 'sync',
    disabled: Boolean(context.syncing) || activeAccounts.length === 0,
    action: { type: 'sync' },
  });
  items.push({
    id: 'action:ai-triage',
    kind: 'command',
    group: '操作',
    label: '对当前列表运行智能分类',
    subtitle: context.aiTriaging ? '正在分类…' : '使用 AI 整理当前列表（最多 40 封）',
    keywords: ['ai', 'triage', 'classify', '智能分类', '分类', '整理'],
    iconKey: 'sparkles',
    disabled: Boolean(context.aiTriaging),
    action: { type: 'run-ai-triage' },
  });
  if (context.conversationGrouping) {
    const enabled = Boolean(context.conversationGrouping.enabled);
    items.push({
      id: 'action:toggle-conversation-grouping',
      kind: 'command',
      group: '操作',
      label: '切换会话聚合',
      subtitle: enabled ? '当前：按会话聚合，按此切回平铺列表' : '当前：平铺列表，按此按会话聚合',
      keywords: ['conversation', 'thread', 'group', '会话', '聚合', '线程'],
      iconKey: 'layers',
      checked: enabled,
      action: { type: 'toggle-conversation-grouping' },
    });
  }

  // 账号
  if (context.accounts.length > 0) {
    items.push({
      id: 'account:all',
      kind: 'command',
      group: '账号',
      label: '全部账号',
      subtitle: '聚合查看所有启用账号',
      keywords: ['all', '账号聚合', '全部', '全部账号', '聚合'],
      iconKey: 'layers',
      checked: context.activeAccountId === 'all',
      action: { type: 'select-account', accountId: 'all' },
    });
  }
  for (const account of context.accounts) {
    const label = (account.label || account.email || account.id).trim();
    items.push({
      id: `account:${account.id}`,
      kind: 'command',
      group: '账号',
      label,
      subtitle: account.paused ? `${account.email} · 已暂停，可在设置中恢复` : account.email,
      keywords: [account.id, label, account.email],
      iconKey: 'account',
      checked: context.activeAccountId === account.id,
      disabled: Boolean(account.paused),
      action: { type: 'select-account', accountId: account.id },
    });
  }

  // 视图
  for (const view of VIEW_COMMANDS) {
    items.push({
      id: `view:${view.id}`,
      kind: 'command',
      group: '视图',
      label: view.label,
      keywords: view.keywords,
      shortcut: view.shortcut,
      iconKey: view.iconKey,
      checked: context.activeView === view.id && context.activeFolderId === null,
      action: { type: 'select-view', view: view.id },
    });
  }

  // 文件夹
  for (const folder of context.folders) {
    const owner = accountLabel(folder.accountId);
    items.push({
      id: `folder:${folder.id}`,
      kind: 'command',
      group: '文件夹',
      label: folder.displayName,
      subtitle: owner,
      keywords: [folder.displayName, owner, folder.folderType, 'folder', '文件夹'],
      iconKey: 'folder',
      checked: context.activeView === 'folder' && context.activeFolderId === folder.id,
      action: { type: 'select-folder', accountId: folder.accountId, folderId: folder.id },
    });
  }

  // 设置
  for (const section of SETTINGS_COMMANDS) {
    items.push({
      id: `settings:${section.id}`,
      kind: 'command',
      group: '设置',
      label: `打开设置 · ${section.label}`,
      keywords: ['settings', 'setting', '设置', ...section.keywords],
      iconKey: 'settings',
      action: { type: 'open-settings', section: section.id },
    });
  }
  // PR-S3-1 的「VIP 与分类规则」位于 AI 助手分区；这里先行提供直达命令与别名检索入口。
  items.push({
    id: 'settings:vip-rules',
    kind: 'command',
    group: '设置',
    label: '打开设置 · VIP 与分类规则',
    subtitle: '位于 AI 助手分区（本地 VIP 与分类规则）',
    keywords: ['vip', '规则', '分类', '分类规则', 'vip 与分类规则', '筛选', '折叠'],
    iconKey: 'settings',
    action: { type: 'open-settings', section: 'ai-roadmap' },
  });

  return items;
}

/** 单条命令的模糊匹配分：先子串（越靠前越高），再按顺序子序列兜底；0 表示不匹配。 */
export function fuzzyMatchScore(query: string, text: string): number {
  const normalizedQuery = (query ?? '').trim().toLowerCase();
  if (!normalizedQuery) return 1;
  const haystack = (text ?? '').toLowerCase();
  if (!haystack) return 0;
  const tokens = normalizedQuery.split(/\s+/).filter(Boolean);
  let total = 0;
  for (const token of tokens) {
    const substringIndex = haystack.indexOf(token);
    if (substringIndex >= 0) {
      total +=
        100 +
        token.length * 2 +
        (substringIndex === 0 ? 20 : 0) -
        Math.min(substringIndex, 20);
      continue;
    }
    let position = 0;
    let gaps = 0;
    let lastFound = -1;
    for (const char of token) {
      const found = haystack.indexOf(char, position);
      if (found === -1) return 0;
      if (lastFound !== -1) gaps += found - lastFound - 1;
      lastFound = found;
      position = found + 1;
    }
    total += Math.max(1, 40 - Math.min(gaps, 39));
  }
  return total;
}

function commandItemScore(item: CommandPaletteItem, query: string): number {
  const haystack = [
    item.label,
    item.subtitle ?? '',
    item.group,
    ...(item.keywords ?? []),
  ].join(' ');
  return fuzzyMatchScore(query, haystack);
}

/** 命令模糊过滤：空查询返回全部；非空时保持分组顺序，仅保留命中项并在组内按得分排序。 */
export function filterCommandItems(
  items: readonly CommandPaletteItem[],
  query: string
): CommandPaletteItem[] {
  const trimmed = (query ?? '').trim();
  if (!trimmed) return [...items];
  const groupOrder: string[] = [];
  for (const item of items) {
    if (!groupOrder.includes(item.group)) groupOrder.push(item.group);
  }
  const scored = items
    .map((item, index) => ({ item, index, score: commandItemScore(item, trimmed) }))
    .filter((entry) => entry.score > 0);
  scored.sort((a, b) => {
    const groupDelta = groupOrder.indexOf(a.item.group) - groupOrder.indexOf(b.item.group);
    if (groupDelta !== 0) return groupDelta;
    if (b.score !== a.score) return b.score - a.score;
    return a.index - b.index;
  });
  return scored.map((entry) => entry.item);
}

// ---- 结构化搜索展示辅助 ----

export interface StructuredQueryLike {
  raw: string;
  keywords?: string[];
  phrases?: string[];
  excluded?: string[];
  from?: string[];
  to?: string[];
  subject?: string[];
  hasAttachment?: boolean;
  isUnread?: boolean;
  isStarred?: boolean;
  isArchived?: boolean;
  isSnoozed?: boolean;
  isVip?: boolean;
  folders?: string[];
  after?: number;
  before?: number;
  warnings?: string[];
}

export interface PaletteQueryChip {
  key: string;
  label: string;
  kind: 'filter' | 'phrase' | 'exclude';
}

export interface PaletteQuerySummary {
  chips: PaletteQueryChip[];
  warnings: string[];
}

const FOLDER_LABELS: Record<string, string> = {
  inbox: '收件箱',
  sent: '已发送',
  drafts: '草稿箱',
  archive: '归档',
  junk: '垃圾邮件',
  deleted: '已删除',
  custom: '自定义文件夹',
};

/** 把本地时区零点时间戳格式化为 YYYY-MM-DD（仅用于结构化条件轻提示）。 */
export function formatPaletteTimestamp(unixMs: number): string {
  const date = new Date(unixMs);
  if (Number.isNaN(date.getTime())) return '';
  const pad = (value: number) => String(value).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

/** 将 Go 单源解析结果整理为前端轻提示芯片与温和警示，不做任何语法二次解释。 */
export function describeStructuredQuery(
  parsed: StructuredQueryLike | null | undefined
): PaletteQuerySummary {
  const chips: PaletteQueryChip[] = [];
  if (!parsed) return { chips, warnings: [] };
  const push = (key: string, label: string, kind: PaletteQueryChip['kind'] = 'filter') => {
    chips.push({ key, label, kind });
  };
  (parsed.from ?? []).forEach((value, index) => push(`from:${index}`, `发件人：${value}`));
  (parsed.to ?? []).forEach((value, index) => push(`to:${index}`, `收件人：${value}`));
  (parsed.subject ?? []).forEach((value, index) => push(`subject:${index}`, `主题：${value}`));
  if (parsed.hasAttachment) push('has:attachment', '含附件');
  if (parsed.isUnread === true) push('is:unread', '未读');
  if (parsed.isUnread === false) push('is:read', '已读');
  if (parsed.isStarred) push('is:starred', '星标');
  if (parsed.isArchived) push('is:archived', '本地归档');
  if (parsed.isSnoozed) push('is:snoozed', '稍后处理');
  if (parsed.isVip) push('is:vip', 'VIP');
  (parsed.folders ?? []).forEach((folder, index) =>
    push(`in:${index}`, `目录：${FOLDER_LABELS[folder] ?? folder}`)
  );
  if (parsed.after && parsed.after > 0) {
    push('after', `晚于 ${formatPaletteTimestamp(parsed.after)}`);
  }
  if (parsed.before && parsed.before > 0) {
    push('before', `早于 ${formatPaletteTimestamp(parsed.before)}`);
  }
  (parsed.phrases ?? []).forEach((phrase, index) =>
    push(`phrase:${index}`, `短语：“${phrase}”`, 'phrase')
  );
  (parsed.excluded ?? []).forEach((value, index) =>
    push(`excluded:${index}`, `排除：${value}`, 'exclude')
  );
  const warnings: string[] = [];
  for (const warning of parsed.warnings ?? []) {
    const text = warning.trim();
    if (text && !warnings.includes(text)) warnings.push(text);
  }
  return { chips, warnings };
}

/** 合并解析与搜索回传的警示并去重，避免面板重复展示同一句提示。 */
export function paletteWarnings(
  parsed: StructuredQueryLike | null | undefined,
  resultWarnings?: readonly string[]
): string[] {
  const warnings: string[] = [];
  for (const warning of [...(parsed?.warnings ?? []), ...(resultWarnings ?? [])]) {
    const text = (warning ?? '').trim();
    if (text && !warnings.includes(text)) warnings.push(text);
  }
  return warnings;
}

export interface QuickSearchChip {
  key: string;
  label: string;
  insert: string;
}

/** 结构化搜索快捷语法芯片（仅插入字面量，具体语义仍由 Go 单源解析器解释）。 */
export const QUICK_SEARCH_CHIPS: readonly QuickSearchChip[] = [
  { key: 'from', label: '发件人', insert: 'from:' },
  { key: 'to', label: '收件人', insert: 'to:' },
  { key: 'subject', label: '主题', insert: 'subject:' },
  { key: 'attachment', label: '含附件', insert: 'has:attachment' },
  { key: 'unread', label: '未读', insert: 'is:unread' },
  { key: 'starred', label: '星标', insert: 'is:starred' },
  { key: 'inbox', label: '收件箱', insert: 'in:inbox' },
  { key: 'after', label: '近 7 天', insert: 'after:7d' },
  { key: 'exclude', label: '排除词', insert: '-' },
];

/** 在搜索输入末尾追加快捷芯片；未完成的 `from:` / `-` 不补尾随空格，便于直接续写。 */
export function appendSearchChip(input: string, chip: string): string {
  const base = (input ?? '').replace(/\s+$/g, '');
  const prefix = base ? `${base} ` : '';
  const needsTrailingSpace =
    chip !== '-' && !chip.endsWith(':') && !chip.endsWith('"') && !chip.endsWith('“');
  return `${prefix}${chip}${needsTrailingSpace ? ' ' : ''}`;
}

// ---- 搜索结果条目构建 ----

export interface PaletteMessageLike {
  id: string;
  accountId: string;
  senderName?: string;
  senderEmail?: string;
  subject?: string;
  bodyPreview?: string;
  receivedAt?: number;
  isRead?: boolean;
  localStarred?: boolean;
  hasAttachments?: boolean;
}

export interface CommandPaletteSearchItemInput {
  query: string;
  messages: readonly PaletteMessageLike[];
  accounts?: readonly { id: string; label: string }[];
  remoteAvailable?: boolean;
  /** 保留 PR-S3-4 的 RAG 入口；默认展示（仅显式触发，绝不自动发起请求）。 */
  includeRagEntry?: boolean;
}

/**
 * 构建结构化搜索模式的条目：本地邮件命中 → 在主列表打开完整搜索 / 搜服务器历史跳转项
 * → 底部「用 AI 基于本地邮件回答…」显式 RAG 入口（PR-S3-4 接入）。
 */
export function buildSearchResultItems(
  input: CommandPaletteSearchItemInput
): CommandPaletteItem[] {
  const query = (input.query ?? '').trim();
  if (!query) return [];
  const accountLabels = new Map(
    (input.accounts ?? []).map((account) => [account.id, account.label || account.id])
  );
  const items: CommandPaletteItem[] = [];
  for (const message of input.messages) {
    const sender = (message.senderName || message.senderEmail || '').trim() || '未知发件人';
    const subject = (message.subject || '').trim() || '（无主题邮件）';
    const preview = (message.bodyPreview || '').replace(/\s+/g, ' ').trim();
    items.push({
      id: `message:${message.id}`,
      kind: 'message',
      group: '邮件',
      label: subject,
      subtitle: preview ? `${sender} · ${preview}` : sender,
      keywords: [sender, message.senderEmail ?? '', subject, preview, '邮件'],
      iconKey: 'mail',
      action: { type: 'open-message', messageId: message.id },
      message: {
        sender,
        senderEmail: message.senderEmail ?? '',
        preview,
        receivedAt: message.receivedAt ?? 0,
        accountLabel: accountLabels.get(message.accountId) ?? '',
        isRead: Boolean(message.isRead),
        isStarred: Boolean(message.localStarred),
        hasAttachments: Boolean(message.hasAttachments),
      },
    });
  }
  items.push({
    id: 'jump:open-full-search',
    kind: 'jump',
    group: '继续搜索',
    label: '在主列表中打开完整搜索结果',
    subtitle: `「${query}」`,
    keywords: ['open', 'full', 'list', '主列表', '完整搜索', query],
    iconKey: 'search',
    action: { type: 'open-full-search', query },
  });
  items.push({
    id: 'jump:search-server-history',
    kind: 'jump',
    group: '继续搜索',
    label: '搜服务器历史',
    subtitle: '通过 Graph / EWS / ActiveSync / IMAP 检索更早邮件',
    keywords: ['remote', 'server', 'history', '服务器', '历史', query],
    iconKey: 'cloud',
    disabled: !input.remoteAvailable,
    action: { type: 'search-server-history', query },
  });
  if (input.includeRagEntry !== false) {
    items.push({
      id: 'ai:ask-mailbox',
      kind: 'ai',
      group: 'AI 问邮箱',
      label: `用 AI 基于本地邮件回答“${query}”`,
      subtitle: '显式触发 · 本地召回 · 不自动发送或删除邮件',
      keywords: ['ai', 'ask', 'rag', '问答', '问邮箱', query],
      iconKey: 'ai',
      action: { type: 'ask-ai', query },
    });
  }
  return items;
}
