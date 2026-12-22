import React, { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  Archive,
  Check,
  Clock,
  Cloud,
  FileEdit,
  Folder as FolderIcon,
  Inbox,
  Layers,
  Loader2,
  Mail,
  MailOpen,
  Paperclip,
  PenSquare,
  RefreshCw,
  Search,
  Settings2,
  ShieldAlert,
  Sparkles,
  Star,
  X,
} from 'lucide-react';
import { Portal, Z_LAYER } from './FloatingLayer';
import {
  Account,
  AskMailboxResult,
  Folder,
  formatMailTime,
  mailClient,
  SearchResult,
  StructuredQuery,
} from '../services/mailClient';
import {
  appendSearchChip,
  buildCommandPaletteItems,
  buildSearchResultItems,
  cyclePaletteMode,
  describeStructuredQuery,
  explicitAIQuestion,
  filterCommandItems,
  firstEnabledIndex,
  isImeComposingEvent,
  movePaletteIndex,
  paletteWarnings,
  PALETTE_SEARCH_DEBOUNCE_MS,
  QUICK_SEARCH_CHIPS,
  resolvePaletteInput,
  resolvePaletteKeyAction,
  switchPaletteMode,
  type CommandPaletteIconKey,
  type CommandPaletteItem,
  type CommandPaletteMode,
  type CommandPaletteSettingsSection,
  type CommandPaletteView,
} from '../services/commandPalette';
import {
  collectRagOpenableMessageIds,
  describeRagResultNotice,
  describeRagSensitiveNotice,
  describeRagUnansweredHint,
  filterRagWarnings,
  formatRagCitationTime,
  formatRagConfidence,
  moveRagActiveIndex,
  resolveRagEnterAction,
  resolveRagResultKind,
  splitAnswerWithCitations,
} from '../services/ragQa';

const MODE_TABS: { mode: CommandPaletteMode; label: string }[] = [
  { mode: 'command', label: '命令' },
  { mode: 'search', label: '结构化搜索' },
  { mode: 'ai', label: 'AI 问邮箱' },
];

const MODE_PLACEHOLDERS: Record<CommandPaletteMode, string> = {
  command: '输入命令，或直接输入关键词 / from:… 搜索邮件',
  search: '输入关键词或结构化语法，如 from:alice is:unread has:attachment after:7d',
  ai: '输入问题，按 Enter 用 AI 基于本地邮件回答…',
};

type AiAskState = {
  status: 'idle' | 'loading' | 'ready' | 'error';
  question: string;
  result: AskMailboxResult | null;
  error: string | null;
};

const EMPTY_AI_ASK_STATE: AiAskState = {
  status: 'idle',
  question: '',
  result: null,
  error: null,
};

type RagCard = {
  kind: 'citation' | 'fallback';
  messageId: string;
  ref?: string;
  subject: string;
  sender: string;
  senderEmail: string;
  receivedAt: number;
  snippet: string;
};

function PaletteItemIcon({ iconKey }: { iconKey?: CommandPaletteIconKey }) {
  const className = 'h-4 w-4';
  switch (iconKey) {
    case 'account':
      return <Mail className={className} />;
    case 'layers':
      return <Layers className={className} />;
    case 'folder':
      return <FolderIcon className={className} />;
    case 'today':
      return <Sparkles className={className} />;
    case 'inbox':
      return <Inbox className={className} />;
    case 'unread':
      return <MailOpen className={className} />;
    case 'starred':
      return <Star className={className} />;
    case 'drafts':
      return <FileEdit className={className} />;
    case 'snoozed':
      return <Clock className={className} />;
    case 'archived':
      return <Archive className={className} />;
    case 'compose':
      return <PenSquare className={className} />;
    case 'sync':
      return <RefreshCw className={className} />;
    case 'sparkles':
      return <Sparkles className={className} />;
    case 'settings':
      return <Settings2 className={className} />;
    case 'search':
      return <Search className={className} />;
    case 'cloud':
      return <Cloud className={className} />;
    case 'ai':
      return <Sparkles className={className} />;
    case 'mail':
    default:
      return <Mail className={className} />;
  }
}

export interface CommandPaletteModalProps {
  open: boolean;
  accounts: Account[];
  folders: Folder[];
  activeAccountId: string;
  activeView: string;
  activeFolderId: string | null;
  syncing: boolean;
  aiTriaging?: boolean;
  /** 对接 Step 2 会话聚合：仅当提供 onToggleConversationGrouping 时才出现切换命令。 */
  conversationGrouping?: { enabled: boolean } | null;
  onClose: () => void;
  onSelectAccount: (accountId: string) => void;
  onSelectView: (view: CommandPaletteView) => void;
  onSelectFolder: (accountId: string, folderId: string) => void;
  onCompose: () => void;
  onSync: () => void;
  onOpenSettings: (section: CommandPaletteSettingsSection) => void;
  onRunAITriage: () => void;
  onToggleConversationGrouping?: () => void;
  onOpenMessage: (messageId: string) => void;
  onOpenFullSearch: (query: string) => void;
  onSearchServerHistory: (query: string) => void;
  /**
   * PR-S3-4 跨邮件本地 RAG 问答接入点：仅在用户显式触发（Enter / 底部 AI 项）时调用。
   * 未传入该回调时面板展示中性占位且绝不发起任何 AI 请求。
   */
  onAskMailbox?: (query: string, requestId: string) => Promise<AskMailboxResult>;
  /** 可选 IPC 取消信号：取消进行中的问答请求（后端中止模型调用，不抓取或修改邮件）。 */
  onCancelAskMailbox?: (requestId: string) => void;
}

export const CommandPaletteModal: React.FC<CommandPaletteModalProps> = ({
  open,
  accounts,
  folders,
  activeAccountId,
  activeView,
  activeFolderId,
  syncing,
  aiTriaging = false,
  conversationGrouping,
  onClose,
  onSelectAccount,
  onSelectView,
  onSelectFolder,
  onCompose,
  onSync,
  onOpenSettings,
  onRunAITriage,
  onToggleConversationGrouping,
  onOpenMessage,
  onOpenFullSearch,
  onSearchServerHistory,
  onAskMailbox,
  onCancelAskMailbox,
}) => {
  const [input, setInput] = useState('');
  const [explicitMode, setExplicitMode] = useState<CommandPaletteMode | null>(null);
  const [searchResult, setSearchResult] = useState<SearchResult | null>(null);
  const [parsedQuery, setParsedQuery] = useState<StructuredQuery | null>(null);
  const [searching, setSearching] = useState(false);
  const [searchError, setSearchError] = useState<string | null>(null);
  const [activeIndex, setActiveIndex] = useState(0);
  const [aiNotice, setAiNotice] = useState<string | null>(null);
  const [aiAsk, setAiAsk] = useState<AiAskState>(EMPTY_AI_ASK_STATE);
  const [activeCitationIndex, setActiveCitationIndex] = useState(-1);
  const [composing, setComposing] = useState(false);

  const inputRef = useRef<HTMLInputElement>(null);
  const composingRef = useRef(false);
  const previousFocusRef = useRef<HTMLElement | null>(null);
  const searchSeqRef = useRef(0);
  const askSeqRef = useRef(0);
  const activeAiRequestIdRef = useRef<string | null>(null);
  const cancelAiRef = useRef(onCancelAskMailbox);
  const rawId = useId();
  const idBase = rawId.replace(/[^a-zA-Z0-9_-]/g, '');
  const titleId = `command-palette-title-${idBase}`;
  const listboxId = `command-palette-listbox-${idBase}`;
  const aiPanelId = `command-palette-ai-${idBase}`;
  const aiListboxId = `command-palette-ai-listbox-${idBase}`;
  const optionId = (index: number) => `command-palette-option-${idBase}-${index}`;

  useEffect(() => {
    cancelAiRef.current = onCancelAskMailbox;
  }, [onCancelAskMailbox]);

  const cancelInFlightAi = useCallback(() => {
    const requestId = activeAiRequestIdRef.current;
    activeAiRequestIdRef.current = null;
    if (requestId) cancelAiRef.current?.(requestId);
  }, []);

  const resolved = useMemo(
    () => resolvePaletteInput(input, explicitMode),
    [input, explicitMode]
  );
  const mode = resolved.mode;
  const searchQuery = mode === 'search' ? resolved.query.trim() : '';
  const scopeLabel =
    activeAccountId === 'all'
      ? '全部账号'
      : accounts.find((account) => account.id === activeAccountId)?.label ||
        accounts.find((account) => account.id === activeAccountId)?.email ||
        '当前账号';

  const aiResult = aiAsk.status === 'ready' ? aiAsk.result : null;
  const aiResultKind = useMemo(() => resolveRagResultKind(aiResult), [aiResult]);
  const aiOpenableIds = useMemo(() => collectRagOpenableMessageIds(aiResult), [aiResult]);
  const aiResultNotice = useMemo(() => describeRagResultNotice(aiResult), [aiResult]);
  const aiSensitiveNotice = useMemo(
    () => (aiResult ? describeRagSensitiveNotice(aiResult.filteredSensitiveCount) : null),
    [aiResult]
  );
  const aiWarnings = useMemo(
    () => (aiResult ? filterRagWarnings(aiResult.warnings, aiResult.filteredSensitiveCount) : []),
    [aiResult]
  );
  const aiUnansweredHint = useMemo(() => describeRagUnansweredHint(aiResult), [aiResult]);
  const aiConfidenceLabel = useMemo(
    () => (aiResult ? formatRagConfidence(aiResult.confidence) : ''),
    [aiResult]
  );
  const aiAnswerSegments = useMemo(
    () =>
      aiResult && aiResultKind === 'answered'
        ? splitAnswerWithCitations(aiResult.answer, aiResult.citations)
        : [],
    [aiResult, aiResultKind]
  );
  const aiCards = useMemo<RagCard[]>(() => {
    if (!aiResult) return [];
    const out: RagCard[] = [];
    const seen = new Set<string>();
    const citations = aiResult.citations ?? [];
    if (aiResultKind === 'answered' && citations.length > 0) {
      for (const citation of citations) {
        const id = (citation.messageId ?? '').trim();
        if (!id || seen.has(id)) continue;
        seen.add(id);
        out.push({
          kind: 'citation',
          messageId: id,
          ref: citation.ref,
          subject: (citation.subject ?? '').trim() || '（无主题邮件）',
          sender:
            (citation.senderName ?? '').trim() ||
            (citation.senderEmail ?? '').trim() ||
            '未知发件人',
          senderEmail: (citation.senderEmail ?? '').trim(),
          receivedAt: citation.receivedAt ?? 0,
          snippet: (citation.quote ?? '').replace(/\s+/g, ' ').trim(),
        });
      }
    }
    if (out.length === 0) {
      for (const match of aiResult.fallbackMatches ?? []) {
        const id = (match.messageId ?? '').trim();
        if (!id || seen.has(id)) continue;
        seen.add(id);
        out.push({
          kind: 'fallback',
          messageId: id,
          subject: (match.subject ?? '').trim() || '（无主题邮件）',
          sender:
            (match.senderName ?? '').trim() ||
            (match.senderEmail ?? '').trim() ||
            '未知发件人',
          senderEmail: (match.senderEmail ?? '').trim(),
          receivedAt: match.receivedAt ?? 0,
          snippet: (match.bodyPreview ?? '').replace(/\s+/g, ' ').trim(),
        });
      }
    }
    return out;
  }, [aiResult, aiResultKind]);

  const focusInput = useCallback(() => {
    const el = inputRef.current;
    if (!el) return;
    el.focus({ preventScroll: true });
  }, []);

  // 打开时重置状态并聚焦输入框；关闭时恢复先前焦点（Portal 弹层不抢走上下文）。
  useEffect(() => {
    if (!open) return;
    cancelInFlightAi();
    previousFocusRef.current =
      typeof document !== 'undefined' && document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
    setInput('');
    setExplicitMode(null);
    setSearchResult(null);
    setParsedQuery(null);
    setSearchError(null);
    setSearching(false);
    setActiveIndex(0);
    setAiNotice(null);
    askSeqRef.current += 1;
    setAiAsk(EMPTY_AI_ASK_STATE);
    setActiveCitationIndex(-1);
    setComposing(false);
    composingRef.current = false;
    const frame = window.requestAnimationFrame(() => {
      inputRef.current?.focus();
      inputRef.current?.select();
    });
    return () => {
      window.cancelAnimationFrame(frame);
      askSeqRef.current += 1;
      cancelInFlightAi();
      const previous = previousFocusRef.current;
      previousFocusRef.current = null;
      const active = typeof document !== 'undefined' ? document.activeElement : null;
      // 若同一操作已把焦点交给新打开的撰写 / 设置弹窗，就不再抢回先前焦点。
      const focusAlreadyMoved = active && active !== document.body && active !== previous;
      if (previous && previous.isConnected && !focusAlreadyMoved) {
        previous.focus({ preventScroll: true });
      }
    };
  }, [open, cancelInFlightAi]);

  const rawCommandItems = useMemo(
    () =>
      buildCommandPaletteItems({
        accounts,
        folders,
        activeAccountId,
        activeView,
        activeFolderId,
        syncing,
        aiTriaging,
        conversationGrouping: onToggleConversationGrouping
          ? conversationGrouping ?? { enabled: false }
          : null,
      }),
    [
      accounts,
      folders,
      activeAccountId,
      activeView,
      activeFolderId,
      syncing,
      aiTriaging,
      conversationGrouping,
      onToggleConversationGrouping,
    ]
  );

  const commandItems = useMemo(
    () => filterCommandItems(rawCommandItems, mode === 'command' ? resolved.query : ''),
    [rawCommandItems, mode, resolved.query]
  );

  const matchedResult =
    searchResult && searchResult.query.trim() === searchQuery ? searchResult : null;
  const matchedParsed =
    parsedQuery && parsedQuery.raw.trim() === searchQuery ? parsedQuery : null;
  const querySummary = useMemo(
    () => describeStructuredQuery(matchedParsed),
    [matchedParsed]
  );
  const warnings = useMemo(
    () => paletteWarnings(matchedParsed, matchedResult?.warnings),
    [matchedParsed, matchedResult]
  );

  const searchReady =
    mode === 'search' &&
    searchQuery.length > 0 &&
    (matchedResult !== null || searchError !== null);
  const searchItems = useMemo(() => {
    if (!searchReady) return [];
    return buildSearchResultItems({
      query: searchQuery,
      messages: matchedResult?.localMatches ?? [],
      accounts: accounts.map((account) => ({ id: account.id, label: account.label })),
      remoteAvailable: accounts.some((account) => !account.paused),
      includeRagEntry: true,
    });
  }, [searchReady, searchQuery, matchedResult, accounts]);

  const items = useMemo(
    () => (mode === 'command' ? commandItems : mode === 'search' ? searchItems : []),
    [mode, commandItems, searchItems]
  );

  // 本地结构化搜索：120ms 防抖、纯本地、零 Token、零远端请求；中文输入法组合态不检索。
  useEffect(() => {
    if (!open || mode !== 'search' || !searchQuery || composing) {
      searchSeqRef.current += 1;
      setSearching(false);
      setSearchError(null);
      return;
    }
    let cancelled = false;
    const seq = ++searchSeqRef.current;
    setSearching(true);
    setSearchError(null);
    const timer = window.setTimeout(() => {
      if (cancelled || seq !== searchSeqRef.current) return;
      void mailClient
        .parseSearchQuery(searchQuery)
        .then((parsed) => {
          if (cancelled || seq !== searchSeqRef.current) return;
          setParsedQuery(parsed);
        })
        .catch(() => {
          if (cancelled || seq !== searchSeqRef.current) return;
          setParsedQuery({ raw: searchQuery });
        });
      void mailClient
        .searchMessages({
          accountId: activeAccountId,
          query: searchQuery,
          includeRemote: false,
          limit: 30,
        })
        .then((result) => {
          if (cancelled || seq !== searchSeqRef.current) return;
          setSearchResult(result);
          setSearching(false);
        })
        .catch((err) => {
          if (cancelled || seq !== searchSeqRef.current) return;
          setSearchResult(null);
          setSearchError(err instanceof Error ? err.message : '本地检索失败');
          setSearching(false);
        });
    }, PALETTE_SEARCH_DEBOUNCE_MS);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [open, mode, searchQuery, activeAccountId, composing]);

  // 列表变化时默认选中第一项可用条目。
  useEffect(() => {
    setActiveIndex(firstEnabledIndex(items));
  }, [items]);

  useEffect(() => {
    if (!open || activeIndex < 0) return;
    const el = document.getElementById(optionId(activeIndex));
    el?.scrollIntoView({ block: 'nearest' });
    // optionId 依赖 idBase，随会话稳定
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, activeIndex, items, idBase]);

  // AI 结果变化时默认高亮第一张可打开来源卡片，并保持当前高亮卡片在可视区域内。
  useEffect(() => {
    setActiveCitationIndex(aiOpenableIds.length > 0 ? 0 : -1);
  }, [aiOpenableIds]);

  useEffect(() => {
    if (!open || mode !== 'ai' || activeCitationIndex < 0) return;
    const el = document.getElementById(
      `command-palette-ai-card-${idBase}-${activeCitationIndex}`
    );
    el?.scrollIntoView({ block: 'nearest' });
  }, [open, mode, activeCitationIndex, aiOpenableIds, idBase]);

  const switchMode = useCallback(
    (target: CommandPaletteMode) => {
      const switched = switchPaletteMode(target, input);
      setExplicitMode(switched.explicitMode);
      setInput(switched.input);
      setAiNotice(null);
      window.requestAnimationFrame(focusInput);
    },
    [input, focusInput]
  );

  const clearInput = useCallback(() => {
    cancelInFlightAi();
    setInput('');
    setAiNotice(null);
    askSeqRef.current += 1;
    setAiAsk(EMPTY_AI_ASK_STATE);
    setActiveCitationIndex(-1);
    window.requestAnimationFrame(focusInput);
  }, [focusInput, cancelInFlightAi]);

  const insertChip = useCallback(
    (chip: string) => {
      const base = switchPaletteMode('search', input).input;
      setExplicitMode('search');
      setInput(appendSearchChip(base, chip));
      setAiNotice(null);
      window.requestAnimationFrame(() => {
        const el = inputRef.current;
        if (!el) return;
        el.focus({ preventScroll: true });
        const end = el.value.length;
        el.setSelectionRange(end, end);
      });
    },
    [input]
  );

  const requestAI = useCallback(
    (rawQuestion: string) => {
      const question = rawQuestion.trim();
      if (!question) return;
      setExplicitMode('ai');
      setInput(question);
      setAiNotice(null);
      window.requestAnimationFrame(focusInput);
      cancelInFlightAi();
      if (!onAskMailbox) {
        askSeqRef.current += 1;
        setAiAsk(EMPTY_AI_ASK_STATE);
        setActiveCitationIndex(-1);
        setAiNotice(
          'AI 问邮箱尚未接入当前面板。当前不会向任何 AI 服务发起请求，可改用本地搜索查看命中。'
        );
        return;
      }
      const seq = ++askSeqRef.current;
      const requestId = `rag-${Date.now()}-${seq}`;
      activeAiRequestIdRef.current = requestId;
      setAiAsk({ status: 'loading', question, result: null, error: null });
      setActiveCitationIndex(-1);
      void onAskMailbox(question, requestId)
        .then((result) => {
          if (seq !== askSeqRef.current) return;
          activeAiRequestIdRef.current = null;
          setAiAsk({ status: 'ready', question, result, error: null });
        })
        .catch((err) => {
          if (seq !== askSeqRef.current) return;
          activeAiRequestIdRef.current = null;
          const detail = err instanceof Error ? err.message.trim() : '';
          setAiAsk({
            status: 'error',
            question,
            result: null,
            error: detail || 'AI 问答失败，请稍后重试',
          });
        });
    },
    [onAskMailbox, focusInput, cancelInFlightAi]
  );

  const cancelAIAsk = useCallback(() => {
    cancelInFlightAi();
    askSeqRef.current += 1;
    setAiAsk(EMPTY_AI_ASK_STATE);
    setActiveCitationIndex(-1);
    window.requestAnimationFrame(focusInput);
  }, [focusInput, cancelInFlightAi]);

  const openRagMessage = useCallback(
    (messageId: string) => {
      const id = messageId.trim();
      if (!id) return;
      onClose();
      onOpenMessage(id);
    },
    [onClose, onOpenMessage]
  );

  const executeItem = useCallback(
    (item: CommandPaletteItem) => {
      if (item.disabled) return;
      const action = item.action;
      switch (action.type) {
        case 'select-account':
          onClose();
          onSelectAccount(action.accountId);
          break;
        case 'select-view':
          onClose();
          onSelectView(action.view);
          break;
        case 'select-folder':
          onClose();
          onSelectFolder(action.accountId, action.folderId);
          break;
        case 'compose':
          onClose();
          onCompose();
          break;
        case 'sync':
          onClose();
          onSync();
          break;
        case 'open-settings':
          onClose();
          onOpenSettings(action.section);
          break;
        case 'run-ai-triage':
          onClose();
          onRunAITriage();
          break;
        case 'toggle-conversation-grouping':
          onClose();
          onToggleConversationGrouping?.();
          break;
        case 'open-message':
          onClose();
          onOpenMessage(action.messageId);
          break;
        case 'open-full-search':
          onClose();
          onOpenFullSearch(action.query);
          break;
        case 'search-server-history':
          onClose();
          onSearchServerHistory(action.query);
          break;
        case 'ask-ai':
          requestAI(action.query);
          break;
      }
    },
    [
      onClose,
      onSelectAccount,
      onSelectView,
      onSelectFolder,
      onCompose,
      onSync,
      onOpenSettings,
      onRunAITriage,
      onToggleConversationGrouping,
      onOpenMessage,
      onOpenFullSearch,
      onSearchServerHistory,
      requestAI,
    ]
  );

  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent<HTMLDivElement>) => {
      if (composingRef.current) return;
      const native = e.nativeEvent;
      const action = resolvePaletteKeyAction({
        key: e.key,
        isComposing: native.isComposing,
        keyCode: e.keyCode,
        shiftKey: e.shiftKey,
        metaKey: e.metaKey,
        ctrlKey: e.ctrlKey,
        altKey: e.altKey,
        inputEmpty: input.length === 0,
        itemCount: items.length,
        activeIndex,
        mode,
      });
      if (action.type === 'ignore') return;
      e.preventDefault();
      e.stopPropagation();
      if (action.type === 'clear-input') {
        clearInput();
        return;
      }
      if (action.type === 'close') {
        onClose();
        return;
      }
      if (action.type === 'cycle-mode') {
        switchMode(cyclePaletteMode(mode, action.direction));
        return;
      }
      if (mode === 'ai') {
        if (action.type === 'move') {
          if (aiOpenableIds.length > 0) {
            setActiveCitationIndex((prev) =>
              moveRagActiveIndex(aiOpenableIds.length, prev, action.delta)
            );
          }
          return;
        }
        if (action.type === 'activate') {
          const question = explicitAIQuestion(resolved) ?? '';
          const decision = resolveRagEnterAction({
            loading: aiAsk.status === 'loading',
            question,
            askedQuestion: aiAsk.question,
            hasResult: aiAsk.status === 'ready' && Boolean(aiAsk.result),
            openableCount: aiOpenableIds.length,
            activeIndex: activeCitationIndex,
          });
          if (decision === 'open') {
            const targetId = aiOpenableIds[activeCitationIndex];
            if (targetId) openRagMessage(targetId);
            return;
          }
          if (decision === 'ask') requestAI(question);
        }
        return;
      }
      if (action.type === 'move') {
        const next = movePaletteIndex(items, activeIndex, action.delta);
        if (next >= 0) setActiveIndex(next);
        return;
      }
      const item = activeIndex >= 0 ? items[activeIndex] : undefined;
      if (item) executeItem(item);
    },
    [
      input.length,
      items,
      activeIndex,
      mode,
      clearInput,
      onClose,
      switchMode,
      resolved,
      requestAI,
      executeItem,
      aiOpenableIds,
      activeCitationIndex,
      aiAsk,
      openRagMessage,
    ]
  );

  if (!open) return null;

  const renderItems = () =>
    items.map((item, index) => {
      const active = index === activeIndex;
      const showGroup = index === 0 || items[index - 1].group !== item.group;
      return (
        <React.Fragment key={item.id}>
          {showGroup && (
            <div
              role="presentation"
              className="px-2.5 pb-1 pt-2 text-[10.5px] font-medium tracking-wide text-zinc-400"
            >
              {item.group}
            </div>
          )}
          <div
            id={optionId(index)}
            role="option"
            aria-selected={active}
            aria-disabled={item.disabled || undefined}
            onMouseDown={(e) => e.preventDefault()}
            onMouseMove={() => {
              if (!item.disabled && index !== activeIndex) setActiveIndex(index);
            }}
            onClick={() => executeItem(item)}
            className={`flex min-h-[46px] cursor-pointer items-center gap-2.5 rounded-xl px-2.5 py-2 transition-colors ${
              item.disabled
                ? 'cursor-not-allowed opacity-45'
                : active
                  ? 'bg-blue-500/10'
                  : 'hover:bg-black/[0.04]'
            }`}
          >
            {item.kind === 'message' && item.message ? (
              <>
                <span
                  className={`flex h-7 w-7 shrink-0 items-center justify-center rounded-full text-[11px] font-semibold ${
                    item.message.isRead
                      ? 'bg-zinc-500/10 text-zinc-600'
                      : 'bg-blue-500/15 text-blue-700'
                  }`}
                >
                  {(item.message.sender || '?').slice(0, 1).toUpperCase()}
                </span>
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-1.5">
                    <span
                      className={`truncate text-[12.5px] ${
                        item.message.isRead ? 'text-zinc-700' : 'font-semibold text-zinc-900'
                      }`}
                    >
                      {item.message.sender}
                    </span>
                    {item.message.accountLabel && (
                      <span className="shrink-0 rounded bg-black/[0.05] px-1 py-0.5 text-[10px] text-zinc-500">
                        {item.message.accountLabel}
                      </span>
                    )}
                    {!item.message.isRead && (
                      <span
                        aria-label="未读"
                        className="h-1.5 w-1.5 shrink-0 rounded-full bg-blue-500"
                      />
                    )}
                    {item.message.isStarred && (
                      <Star
                        aria-label="星标"
                        className="h-3 w-3 shrink-0 fill-amber-400 text-amber-400"
                      />
                    )}
                    {item.message.hasAttachments && (
                      <Paperclip aria-label="含附件" className="h-3 w-3 shrink-0 text-zinc-400" />
                    )}
                    <span className="ml-auto shrink-0 text-[10.5px] tabular-nums text-zinc-400">
                      {formatMailTime(item.message.receivedAt)}
                    </span>
                  </div>
                  <div className="mt-0.5 flex items-baseline gap-1.5 text-[12px]">
                    <span className="truncate font-medium text-zinc-800">{item.label}</span>
                    {item.message.preview && (
                      <span className="hidden truncate text-[11.5px] text-zinc-400 sm:inline">
                        {item.message.preview}
                      </span>
                    )}
                  </div>
                </div>
              </>
            ) : (
              <>
                <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-xl bg-black/[0.04] text-zinc-500">
                  <PaletteItemIcon iconKey={item.iconKey} />
                </span>
                <div className="min-w-0 flex-1">
                  <div className="truncate text-[12.5px] text-zinc-800">{item.label}</div>
                  {item.subtitle && (
                    <div className="mt-0.5 truncate text-[11px] text-zinc-400">
                      {item.subtitle}
                    </div>
                  )}
                </div>
                {item.checked && (
                  <Check aria-label="当前已选中" className="h-3.5 w-3.5 shrink-0 text-blue-600" />
                )}
                {item.shortcut && (
                  <kbd className="shrink-0 rounded-md bg-black/[0.05] px-1.5 py-0.5 font-sans text-[10px] font-medium text-zinc-500">
                    {item.shortcut}
                  </kbd>
                )}
              </>
            )}
          </div>
        </React.Fragment>
      );
    });

  const question = explicitAIQuestion(resolved);
  const showCitationCards =
    aiResultKind === 'answered' && (aiResult?.citations?.length ?? 0) > 0;

  return (
    <Portal>
      <div
        onClick={onClose}
        style={{ zIndex: Z_LAYER.modal }}
        className="fixed inset-0 flex items-center justify-center bg-zinc-950/25 px-4 pb-[10vh] pt-4 backdrop-blur-[5px]"
      >
        <div
          role="dialog"
          aria-modal="true"
          aria-labelledby={titleId}
          onClick={(e) => e.stopPropagation()}
          onKeyDown={handleKeyDown}
          className="glass-capsule flex max-h-full w-full max-w-[640px] flex-col overflow-hidden rounded-3xl border border-black/[0.08]"
        >
          <h2 id={titleId} className="sr-only">
            ⌘K 全局命令面板
          </h2>

          {/* 顶部输入栏 */}
          <div className="flex shrink-0 items-center gap-2 border-b border-black/[0.06] px-4 py-3">
            <span className="shrink-0 text-zinc-400">
              {mode === 'ai' ? (
                <Sparkles className="h-4 w-4 text-indigo-500" />
              ) : (
                <Search className="h-4 w-4" />
              )}
            </span>
            <input
              ref={inputRef}
              type="text"
              value={input}
              role="combobox"
              aria-expanded={mode !== 'ai' || aiOpenableIds.length > 0}
              aria-controls={
                mode === 'ai' ? (aiResult ? aiListboxId : aiPanelId) : listboxId
              }
              aria-activedescendant={
                mode === 'ai'
                  ? aiOpenableIds.length > 0 && activeCitationIndex >= 0
                    ? `command-palette-ai-card-${idBase}-${activeCitationIndex}`
                    : undefined
                  : activeIndex >= 0 && items[activeIndex]
                    ? optionId(activeIndex)
                    : undefined
              }
              aria-autocomplete="list"
              aria-label="命令面板输入"
              autoComplete="off"
              autoCorrect="off"
              autoCapitalize="off"
              spellCheck={false}
              onChange={(e) => {
                setInput(e.target.value);
                setAiNotice(null);
              }}
              onCompositionStart={() => {
                composingRef.current = true;
                setComposing(true);
              }}
              onCompositionEnd={(e) => {
                composingRef.current = false;
                setComposing(false);
                setInput(e.currentTarget.value);
              }}
              placeholder={MODE_PLACEHOLDERS[mode]}
              className="min-w-0 flex-1 bg-transparent text-[14px] text-zinc-900 placeholder:text-zinc-400 focus:outline-none select-text"
            />
            {input && (
              <button
                type="button"
                tabIndex={-1}
                aria-label="清空输入"
                onMouseDown={(e) => e.preventDefault()}
                onClick={clearInput}
                className="rounded-lg p-1 text-zinc-400 transition hover:bg-black/[0.06] hover:text-zinc-700"
              >
                <X className="h-3.5 w-3.5" />
              </button>
            )}
            <kbd className="shrink-0 rounded-md bg-black/[0.05] px-1.5 py-0.5 font-sans text-[10px] font-medium text-zinc-400">
              ⌘K
            </kbd>
          </div>

          {/* 模式标签 + 搜索范围 */}
          <div className="flex shrink-0 items-center justify-between gap-2 border-b border-black/[0.05] px-4 py-2">
            <div role="group" aria-label="面板模式" className="flex items-center gap-1">
              {MODE_TABS.map((tab) => {
                const active = mode === tab.mode;
                return (
                  <button
                    key={tab.mode}
                    type="button"
                    tabIndex={-1}
                    aria-pressed={active}
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={() => switchMode(tab.mode)}
                    className={`rounded-lg px-2.5 py-1 text-[11.5px] transition ${
                      active
                        ? 'bg-zinc-900 font-medium text-white'
                        : 'text-zinc-500 hover:bg-black/[0.05] hover:text-zinc-800'
                    }`}
                  >
                    {tab.label}
                  </button>
                );
              })}
            </div>
            {mode === 'search' && (
              <span className="truncate text-[11px] text-zinc-400">范围：{scopeLabel}</span>
            )}
            {mode === 'ai' && (
              <span className="truncate text-[11px] text-zinc-400">显式触发 · 零自动请求</span>
            )}
          </div>

          {/* 结果区 */}
          <div
            role="tabpanel"
            aria-label={
              mode === 'command' ? '命令列表' : mode === 'search' ? '本地搜索结果' : 'AI 问邮箱'
            }
            className="min-h-0 flex-1 overflow-y-auto px-2 py-2"
          >
            {mode === 'ai' ? (
              <div id={aiPanelId} role="region" aria-label="AI 问邮箱" className="min-h-0">
                {!onAskMailbox ? (
                  <div className="mx-auto max-w-[460px] px-4 py-7 text-center">
                    <div className="mx-auto mb-3 flex h-10 w-10 items-center justify-center rounded-2xl bg-indigo-500/10 text-indigo-600">
                      <Sparkles className="h-5 w-5" />
                    </div>
                    <div className="text-[13px] font-semibold text-zinc-900">AI 问邮箱</div>
                    {question ? (
                      <p className="mt-1 text-[12px] text-zinc-600">
                        按 Enter 用 AI 基于本地邮件回答「{question}」
                      </p>
                    ) : (
                      <p className="mt-1 text-[12px] text-zinc-500">
                        输入问题后按 Enter 显式触发本地邮件问答，不会随打字自动请求。
                      </p>
                    )}
                    {aiNotice ? (
                      <p
                        role="status"
                        className="mt-3 rounded-xl border border-indigo-500/15 bg-indigo-50/60 px-3 py-2 text-[11.5px] leading-relaxed text-indigo-900"
                      >
                        {aiNotice}
                      </p>
                    ) : (
                      <p className="mt-3 text-[11.5px] leading-relaxed text-zinc-500">
                        当前版本保留显式触发入口；跨邮件本地 RAG 问答将在后续版本接入，不会向任何 AI
                        服务发起请求。
                      </p>
                    )}
                    <button
                      type="button"
                      tabIndex={-1}
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={() => {
                        setExplicitMode('search');
                        setInput(question ?? resolved.query);
                        setAiNotice(null);
                        window.requestAnimationFrame(focusInput);
                      }}
                      className="mt-3 rounded-xl border border-black/[0.08] bg-white/80 px-3 py-1.5 text-[12px] font-medium text-zinc-700 transition hover:bg-white"
                    >
                      改用本地搜索
                    </button>
                  </div>
                ) : aiAsk.status === 'loading' ? (
                  <div className="mx-auto max-w-[480px] px-4 py-8 text-center">
                    <div className="mx-auto mb-3 flex h-10 w-10 items-center justify-center rounded-2xl bg-indigo-500/10 text-indigo-600">
                      <Loader2 className="h-5 w-5 animate-spin" />
                    </div>
                    <div className="text-[13px] font-semibold text-zinc-900">
                      正在本地召回并生成回答…
                    </div>
                    <p className="mt-1 break-words text-[12px] text-zinc-600">
                      「{aiAsk.question}」
                    </p>
                    <p className="mt-2 text-[11.5px] leading-relaxed text-zinc-500">
                      只基于本机缓存邮件，最长等待 30 秒；不会向服务器拉取正文，也不会发送或修改邮件。
                    </p>
                    <button
                      type="button"
                      tabIndex={-1}
                      onMouseDown={(e) => e.preventDefault()}
                      onClick={cancelAIAsk}
                      className="mt-3 rounded-xl border border-black/[0.08] bg-white/80 px-3 py-1.5 text-[12px] font-medium text-zinc-700 transition hover:bg-white"
                    >
                      取消本次提问
                    </button>
                  </div>
                ) : aiAsk.status === 'error' ? (
                  <div className="mx-auto max-w-[480px] px-4 py-7">
                    <div
                      role="alert"
                      className="rounded-2xl border border-rose-500/20 bg-rose-50/70 px-3 py-2.5 text-[12px] text-rose-700"
                    >
                      <div className="flex items-start gap-2">
                        <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0" />
                        <div className="min-w-0 flex-1">
                          <div className="font-medium">AI 问答没有完成</div>
                          <p className="mt-1 break-words leading-relaxed">{aiAsk.error}</p>
                        </div>
                      </div>
                    </div>
                    <div className="mt-3 flex justify-center gap-2">
                      <button
                        type="button"
                        tabIndex={-1}
                        onMouseDown={(e) => e.preventDefault()}
                        onClick={() => requestAI(aiAsk.question)}
                        className="rounded-xl bg-indigo-600 px-3.5 py-1.5 text-[12px] font-medium text-white transition hover:bg-indigo-700"
                      >
                        重试
                      </button>
                      <button
                        type="button"
                        tabIndex={-1}
                        onMouseDown={(e) => e.preventDefault()}
                        onClick={() => {
                          setExplicitMode('ai');
                          setInput(aiAsk.question);
                          window.requestAnimationFrame(focusInput);
                        }}
                        className="rounded-xl border border-black/[0.08] bg-white/80 px-3 py-1.5 text-[12px] font-medium text-zinc-700 transition hover:bg-white"
                      >
                        修改问题
                      </button>
                    </div>
                    <p className="mt-3 text-center text-[11px] leading-relaxed text-zinc-500">
                      本次未生成任何回答，不会发送或修改邮件。
                    </p>
                  </div>
                ) : aiResult ? (
                  <div className="space-y-2.5 px-1 py-1">
                    {(aiSensitiveNotice || aiWarnings.length > 0) && (
                      <div className="space-y-1">
                        {aiSensitiveNotice && (
                          <div
                            role="status"
                            className="flex items-center gap-1.5 rounded-xl border border-emerald-500/15 bg-emerald-50/60 px-2.5 py-1.5 text-[11px] leading-relaxed text-emerald-800"
                          >
                            <ShieldAlert className="h-3.5 w-3.5 shrink-0" />
                            <span>{aiSensitiveNotice}</span>
                          </div>
                        )}
                        {aiWarnings.map((warning) => (
                          <div
                            key={warning}
                            role="status"
                            className="rounded-lg bg-amber-500/10 px-2 py-1 text-[11px] leading-relaxed text-amber-800"
                          >
                            {warning}
                          </div>
                        ))}
                      </div>
                    )}

                    {aiResultKind === 'answered' ? (
                      <>
                        <div className="flex flex-wrap items-center gap-1.5 px-1 text-[10.5px]">
                          <span className="inline-flex items-center gap-1 rounded-full bg-indigo-500/10 px-2 py-0.5 font-medium text-indigo-700">
                            <Sparkles className="h-3 w-3" />
                            AI 基于本地邮件回答
                          </span>
                          {aiConfidenceLabel && (
                            <span className="rounded-full bg-black/[0.05] px-2 py-0.5 text-zinc-600">
                              {aiConfidenceLabel}
                            </span>
                          )}
                          {aiResult.cached && (
                            <span className="rounded-full bg-emerald-500/10 px-2 py-0.5 text-emerald-700">
                              缓存命中 · 0 Token
                            </span>
                          )}
                          <span className="ml-auto min-w-0 max-w-[55%] truncate text-zinc-400">
                            「{aiAsk.question}」
                          </span>
                        </div>
                        <div className="break-words rounded-2xl border border-black/[0.06] bg-white/75 px-3 py-2.5 text-[12.5px] leading-relaxed text-zinc-800">
                          {aiAnswerSegments.map((segment, index) =>
                            segment.kind === 'text' ? (
                              <React.Fragment key={`ai-text-${index}`}>
                                {segment.text}
                              </React.Fragment>
                            ) : segment.messageId ? (
                              <button
                                key={`ai-cite-${index}`}
                                type="button"
                                tabIndex={-1}
                                title="打开引用来源邮件"
                                onMouseDown={(e) => e.preventDefault()}
                                onClick={() => openRagMessage(segment.messageId!)}
                                className="mx-0.5 inline-flex items-center rounded-md bg-indigo-500/10 px-1 py-0.5 align-baseline text-[11px] font-medium text-indigo-700 transition hover:bg-indigo-500/20"
                              >
                                {segment.label}
                              </button>
                            ) : (
                              <span
                                key={`ai-cite-${index}`}
                                className="mx-0.5 text-[11px] text-zinc-400"
                              >
                                {segment.label}
                              </span>
                            )
                          )}
                        </div>
                        {aiUnansweredHint && (
                          <div
                            role="note"
                            className="break-words rounded-xl border border-amber-500/15 bg-amber-50/60 px-2.5 py-1.5 text-[11.5px] leading-relaxed text-amber-900"
                          >
                            信息不足说明：{aiUnansweredHint}
                          </div>
                        )}
                      </>
                    ) : (
                      <div
                        role="status"
                        className={`break-words rounded-2xl border px-3 py-2 text-[12px] leading-relaxed ${
                          aiResultKind === 'degraded'
                            ? 'border-amber-500/20 bg-amber-50/70 text-amber-900'
                            : 'border-black/[0.08] bg-white/70 text-zinc-600'
                        }`}
                      >
                        {aiResultNotice}
                      </div>
                    )}

                    {aiCards.length > 0 ? (
                      <div>
                        <div className="mb-1 flex items-center justify-between gap-2 px-1 text-[10.5px] font-medium tracking-wide text-zinc-400">
                          <span className="truncate">
                            {showCitationCards
                              ? `引用来源（${aiCards.length}）`
                              : '本地命中的相关邮件'}
                          </span>
                          <span className="shrink-0">↑↓ 选择 · ↵ 打开</span>
                        </div>
                        <div
                          id={aiListboxId}
                          role="listbox"
                          aria-label={showCitationCards ? '引用来源' : '本地命中的相关邮件'}
                          className="space-y-1"
                        >
                          {aiCards.map((card) => {
                            const openableIndex = aiOpenableIds.indexOf(card.messageId);
                            const active =
                              openableIndex >= 0 && openableIndex === activeCitationIndex;
                            return (
                              <div
                                key={`${card.kind}-${card.messageId}`}
                                id={
                                  openableIndex >= 0
                                    ? `command-palette-ai-card-${idBase}-${openableIndex}`
                                    : undefined
                                }
                                role="option"
                                aria-selected={active}
                                onMouseDown={(e) => e.preventDefault()}
                                onMouseMove={() => {
                                  if (openableIndex >= 0 && openableIndex !== activeCitationIndex) {
                                    setActiveCitationIndex(openableIndex);
                                  }
                                }}
                                onClick={() => openRagMessage(card.messageId)}
                                className={`cursor-pointer rounded-xl border px-2.5 py-2 transition ${
                                  active
                                    ? 'border-indigo-500/30 bg-indigo-500/[0.07]'
                                    : 'border-black/[0.06] bg-white/70 hover:bg-white'
                                }`}
                              >
                                <div className="flex min-w-0 items-center gap-1.5">
                                  {card.ref && (
                                    <span className="shrink-0 rounded bg-indigo-500/10 px-1 py-0.5 text-[10px] font-medium text-indigo-700">
                                      {card.ref}
                                    </span>
                                  )}
                                  <span className="min-w-0 flex-1 truncate text-[12px] font-medium text-zinc-900">
                                    {card.subject}
                                  </span>
                                  <span className="shrink-0 text-[10.5px] tabular-nums text-zinc-400">
                                    {formatRagCitationTime(card.receivedAt) || '时间未知'}
                                  </span>
                                </div>
                                <div className="mt-0.5 flex min-w-0 items-center gap-1.5 text-[11px] text-zinc-500">
                                  <span className="shrink-0 truncate">{card.sender}</span>
                                  {card.senderEmail && card.senderEmail !== card.sender && (
                                    <span className="min-w-0 truncate text-zinc-400">
                                      {card.senderEmail}
                                    </span>
                                  )}
                                </div>
                                {card.snippet && (
                                  <p className="mt-1 line-clamp-2 break-words text-[11.5px] leading-relaxed text-zinc-600">
                                    {card.snippet}
                                  </p>
                                )}
                              </div>
                            );
                          })}
                        </div>
                      </div>
                    ) : (
                      <div
                        id={aiListboxId}
                        role="listbox"
                        aria-label="本地命中的相关邮件"
                        className="sr-only"
                      />
                    )}

                    <p className="px-1 text-[10.5px] leading-relaxed text-zinc-400">
                      回答仅基于本机缓存的邮件，可能有遗漏，请点击来源核对原文；本功能严格只读，不会发送或修改邮件。
                    </p>
                  </div>
                ) : (
                  <div className="mx-auto max-w-[480px] px-4 py-7 text-center">
                    <div className="mx-auto mb-3 flex h-10 w-10 items-center justify-center rounded-2xl bg-indigo-500/10 text-indigo-600">
                      <Sparkles className="h-5 w-5" />
                    </div>
                    <div className="text-[13px] font-semibold text-zinc-900">
                      跨邮件本地问答
                    </div>
                    {question ? (
                      <p className="mt-1 break-words text-[12px] text-zinc-600">
                        按 Enter 用 AI 基于本地缓存邮件回答「{question}」
                      </p>
                    ) : (
                      <p className="mt-1 text-[12px] text-zinc-500">
                        在输入框写下问题后按 Enter，才会显式请求本地问答，不会随打字自动请求。
                      </p>
                    )}
                    <div className="mt-3 space-y-1 text-left text-[11.5px] leading-relaxed text-zinc-500">
                      <p>· 只读取本机缓存邮件，不会向服务器拉取正文；邮件会先脱敏再送给模型。</p>
                      <p>
                        · 自动排除敏感人事邮件；回答附带可点击引用来源，严格只读、Draft-Only。
                      </p>
                    </div>
                    {aiNotice && (
                      <p
                        role="status"
                        className="mt-3 rounded-xl border border-indigo-500/15 bg-indigo-50/60 px-3 py-2 text-[11.5px] leading-relaxed text-indigo-900"
                      >
                        {aiNotice}
                      </p>
                    )}
                    {question && (
                      <button
                        type="button"
                        tabIndex={-1}
                        onMouseDown={(e) => e.preventDefault()}
                        onClick={() => requestAI(question)}
                        className="mt-4 inline-flex items-center gap-1.5 rounded-xl bg-indigo-600 px-3.5 py-1.5 text-[12px] font-medium text-white transition hover:bg-indigo-700"
                      >
                        <Sparkles className="h-3.5 w-3.5" />
                        <span>用 AI 回答</span>
                      </button>
                    )}
                  </div>
                )}
              </div>
            ) : (
              <>
                {mode === 'search' && (
                  <div className="space-y-1.5 px-1.5 pb-1.5">
                    {searchQuery && querySummary.chips.length > 0 && (
                      <div className="flex flex-wrap gap-1">
                        {querySummary.chips.map((chip) => (
                          <span
                            key={chip.key}
                            className={`rounded-full px-1.5 py-0.5 text-[10.5px] ${
                              chip.kind === 'exclude'
                                ? 'bg-rose-500/10 text-rose-700'
                                : chip.kind === 'phrase'
                                  ? 'bg-indigo-500/10 text-indigo-700'
                                  : 'bg-blue-500/10 text-blue-700'
                            }`}
                          >
                            {chip.label}
                          </span>
                        ))}
                      </div>
                    )}
                    {searchQuery && warnings.length > 0 && (
                      <div className="space-y-0.5">
                        {warnings.map((warning) => (
                          <div
                            key={warning}
                            role="status"
                            className="rounded-lg bg-amber-500/10 px-2 py-1 text-[11px] leading-relaxed text-amber-800"
                          >
                            {warning}
                          </div>
                        ))}
                      </div>
                    )}
                    <div className="flex flex-wrap items-center gap-1">
                      {QUICK_SEARCH_CHIPS.map((chip) => (
                        <button
                          key={chip.key}
                          type="button"
                          tabIndex={-1}
                          onMouseDown={(e) => e.preventDefault()}
                          onClick={() => insertChip(chip.insert)}
                          className="rounded-full border border-black/[0.06] bg-white/70 px-1.5 py-0.5 text-[10.5px] text-zinc-500 transition hover:border-blue-500/25 hover:bg-blue-50/70 hover:text-blue-700"
                        >
                          {chip.label}
                        </button>
                      ))}
                    </div>
                  </div>
                )}

                <div
                  id={listboxId}
                  role="listbox"
                  aria-label={mode === 'search' ? '本地搜索结果' : '命令列表'}
                  className="space-y-0.5"
                >
                  {mode === 'search' && searchQuery && searching && !matchedResult && !searchError && (
                    <div className="flex items-center justify-center gap-2 py-8 text-[12px] text-zinc-400">
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      <span>正在本地检索…</span>
                    </div>
                  )}
                  {mode === 'search' && searchQuery && searchError && !matchedResult && (
                    <div className="mx-2 mb-2 rounded-xl border border-rose-500/20 bg-rose-50/70 px-3 py-2 text-[12px] text-rose-700">
                      检索失败：{searchError}
                    </div>
                  )}
                  {mode === 'search' &&
                    searchQuery &&
                    !searching &&
                    !searchError &&
                    matchedResult &&
                    matchedResult.localMatches.length === 0 && (
                      <div className="px-3 py-6 text-center text-[12px] text-zinc-400">
                        没有匹配的本地邮件。可在主列表中打开完整搜索，或检索服务器历史。
                      </div>
                    )}
                  {mode === 'command' && items.length === 0 && (
                    <div className="px-3 py-8 text-center text-[12px] text-zinc-400">
                      没有匹配的命令。可直接输入关键词搜索邮件，或按 Tab 切换到结构化搜索。
                    </div>
                  )}
                  {mode === 'search' && !searchQuery && (
                    <div className="px-3 py-8 text-center text-[12px] text-zinc-400">
                      输入关键词或结构化语法检索本地邮件，零 Token、不触发 AI 请求。
                    </div>
                  )}
                  {renderItems()}
                </div>
              </>
            )}
          </div>

          {/* 底部键盘提示 */}
          <div className="flex shrink-0 items-center gap-3 border-t border-black/[0.05] px-4 py-2 text-[10.5px] text-zinc-400">
            <span className="inline-flex items-center gap-1">
              <kbd className="rounded bg-black/[0.05] px-1 py-0.5 font-sans">↑↓</kbd>
              <span>选择</span>
            </span>
            <span className="inline-flex items-center gap-1">
              <kbd className="rounded bg-black/[0.05] px-1 py-0.5 font-sans">↵</kbd>
              <span>
                {mode === 'ai'
                  ? aiAsk.status === 'ready' && aiOpenableIds.length > 0
                    ? '打开来源'
                    : '提问'
                  : '打开'}
              </span>
            </span>
            <span className="inline-flex items-center gap-1">
              <kbd className="rounded bg-black/[0.05] px-1 py-0.5 font-sans">Tab</kbd>
              <span>切换模式</span>
            </span>
            <span className="inline-flex items-center gap-1">
              <kbd className="rounded bg-black/[0.05] px-1 py-0.5 font-sans">Esc</kbd>
              <span>清空 / 关闭</span>
            </span>
          </div>
        </div>
      </div>
    </Portal>
  );
};
