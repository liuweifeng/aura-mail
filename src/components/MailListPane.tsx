import React, { useCallback, useMemo, useState } from 'react';
import {
  Archive,
  BellOff,
  Calendar,
  Check,
  CheckCircle2,
  Clock,
  Cloud,
  CloudDownload,
  Copy,
  FileEdit,
  FolderInput,
  Forward,
  Loader2,
  Mail,
  MailCheck,
  MailOpen,
  MessagesSquare,
  Paperclip,
  Plus,
  Printer,
  Reply,
  ReplyAll,
  Search,
  ShieldCheck,
  Sparkles,
  Star,
  Tag,
  Trash2,
  X,
} from 'lucide-react';
import {
  Account,
  ClassificationRule,
  Folder,
  formatMailTime,
  getCategoryChipStyle,
  LocalDraft,
  MAIL_DRAG_MIME,
  MailDragPayload,
  MessageSummary,
  SearchResult,
} from '../services/mailClient';
import {
  aiIntentBadgeClass,
  aiClassificationTitle,
  correctionScopeAvailable,
  isFoldActiveForMessage,
  isVipActiveForMessage,
} from '../services/classificationRules';
import { useContactProfiles } from '../services/contactProfiles';
import { searchBodyState, draftsForAccount, localDraftSelectionId } from '../services/listSelection';
import {
  applyQuickFilters,
  findThreadGroupForMessage,
  flattenVisibleThreadRows,
  groupMessagesByThread,
  hasActiveListFilters,
  hasClearableListFilters,
  isListFilterLocked,
  ListFilterKey,
  ListFilters,
  selectThreadRowRange,
  ThreadGroup,
  toggleThreadRowSelection,
} from '../services/threadGrouping';
import { useScrollSelectedMessage } from '../hooks/useScrollSelectedMessage';
import { SidebarView } from './MailSidebar';
import { ContextMenu, ContextMenuItem } from './ContextMenu';
import { closeAllFloatingLayers } from './FloatingLayer';
import { copyTextToClipboard } from '../utils/clipboard';
import { formatSnoozeLabel } from '../services/snoozePresets';

interface MailListPaneProps {
  activeView: SidebarView;
  activeAccountId: string;
  activeFolder: Folder | null;
  accounts: Account[];
  messages: MessageSummary[];
  drafts: LocalDraft[];
  serverDrafts?: MessageSummary[];
  categoryColorMap?: Record<string, string>;
  selectedMessageId: string | null;
  checkedMessageIds: string[];
  listFilters: ListFilters;
  onToggleListFilter: (key: ListFilterKey) => void;
  onClearListFilters: () => void;
  threadGrouping: boolean;
  onToggleThreadGrouping: () => void;
  expandedThreadKeys: string[];
  onToggleThreadExpanded: (threadKey: string) => void;
  searchQuery: string;
  searchResult: SearchResult | null;
  searchError?: string | null;
  searching: boolean;
  loadingOlder: boolean;
  syncHint: string | null;
  scrollToken?: string;
  listLoading?: boolean;
  listLoadError?: string | null;
  onRetryList?: () => void;
  onRunSearch: (includeRemote: boolean) => void;
  onClearSearch: () => void;
  onSelectMessage: (msg: MessageSummary) => void;
  onCheckedChange: (ids: string[]) => void;
  onToggleStar: (messageId: string) => void;
  onToggleRead: (messageId: string, isRead: boolean) => void;
  onArchiveLocal: (messageId: string, archived: boolean) => void;
  onOpenSnoozePicker: (messageId: string, anchorRect?: DOMRect) => void;
  onRequestDelete: (msgs: MessageSummary[]) => void;
  onRequestMove: (msgs: MessageSummary[]) => void;
  onBatchSetRead: (ids: string[], isRead: boolean) => void;
  onQuickReply: (msg: MessageSummary, replyAll: boolean) => void;
  onQuickForward: (msg: MessageSummary) => void;
  onLoadOlder: () => void;
  onOpenDraft: (draft: LocalDraft) => void;
  onOpenServerDraft?: (messageId: string) => void;
  onDeleteDraft: (draftId: string) => void;
  onOpenConnectAccount: () => void;
  onRunAITriage?: () => void;
  aiTriaging?: boolean;
  onBatchStar?: (msgs: MessageSummary[], starred: boolean) => void;
  onBatchArchiveLocal?: (ids: string[], archived: boolean) => void;
  onPrintMessage?: (msg: MessageSummary) => void;
  onToast?: (msg: string) => void;
  classificationRules?: ClassificationRule[];
  onToggleVip?: (msg: MessageSummary) => void;
  onToggleFold?: (msg: MessageSummary, matchType: 'sender_email' | 'sender_domain') => void;
  onCorrectClassification?: (msg: MessageSummary) => void;
}

const VIEW_LABELS: Record<SidebarView, string> = {
  today: '今日聚焦',
  inbox: '收件箱',
  unread: '未读邮件',
  starred: '星标邮件',
  drafts: '草稿箱',
  snoozed: '稍后处理',
  archived: '本地归档',
  folder: '文件夹',
};

export const MailListPane: React.FC<MailListPaneProps> = ({
  activeView,
  activeAccountId,
  activeFolder,
  accounts,
  messages,
  drafts,
  serverDrafts = [],
  categoryColorMap,
  selectedMessageId,
  checkedMessageIds,
  listFilters,
  onToggleListFilter,
  onClearListFilters,
  threadGrouping,
  onToggleThreadGrouping,
  expandedThreadKeys,
  onToggleThreadExpanded,
  searchQuery,
  searchResult,
  searchError = null,
  searching,
  loadingOlder,
  syncHint,
  scrollToken = '',
  listLoading = false,
  listLoadError = null,
  onRetryList,
  onRunSearch,
  onClearSearch,
  onSelectMessage,
  onCheckedChange,
  onToggleStar,
  onToggleRead,
  onArchiveLocal,
  onOpenSnoozePicker,
  onRequestDelete,
  onRequestMove,
  onBatchSetRead,
  onQuickReply,
  onQuickForward,
  onLoadOlder,
  onOpenDraft,
  onOpenServerDraft,
  onDeleteDraft,
  onOpenConnectAccount,
  onRunAITriage,
  aiTriaging = false,
  onBatchStar,
  onBatchArchiveLocal,
  onPrintMessage,
  onToast,
  classificationRules = [],
  onToggleVip,
  onToggleFold,
  onCorrectClassification,
}) => {
  const [lastAnchorId, setLastAnchorId] = useState<string | null>(null);
  const [contextMenu, setContextMenu] = useState<{
    x: number;
    y: number;
    targetMsgs: MessageSummary[];
    primary: MessageSummary;
    group?: { key: string; members: MessageSummary[] };
  } | null>(null);

  useScrollSelectedMessage(selectedMessageId, scrollToken);

  const getAccount = (accountId: string) => accounts.find((a) => a.id === accountId);
  const title =
    activeView === 'folder' && activeFolder
      ? activeFolder.displayName
      : VIEW_LABELS[activeView];

  const isSentLikeFolder =
    activeView === 'folder' &&
    (activeFolder?.folderType === 'sent' || activeFolder?.folderType === 'drafts');

  const matchedSearch =
    searchResult && searchResult.query.trim() === searchQuery.trim() ? searchResult : null;
  const searchState = searchBodyState({
    query: searchQuery,
    resultQuery: searchResult?.query,
    hasResult: matchedSearch !== null,
    searching,
    error: searchError,
  });
  const isSearchMode = searchState === 'results' && matchedSearch !== null;
  const searchLocalMatches =
    isSearchMode && matchedSearch
      ? applyQuickFilters(matchedSearch.localMatches, listFilters)
      : [];
  const searchRemoteMatches =
    isSearchMode && matchedSearch
      ? applyQuickFilters(matchedSearch.remoteMatches, listFilters)
      : [];
  // 搜索进行中或失败时不能把隐藏的文件夹邮件当成当前列表，否则旧勾选会挂到这些邮件上
  const visibleMessages: MessageSummary[] = isSearchMode
    ? [...searchLocalMatches, ...searchRemoteMatches]
    : searchState === 'idle'
      ? messages
      : [];
  const searchEngaged = searchState !== 'idle';
  const filterBarVisible =
    searchEngaged || (activeView !== 'drafts' && activeView !== 'today');
  const groupingActive =
    threadGrouping && !searchEngaged && activeView !== 'drafts' && activeView !== 'today';
  const expandedSet = useMemo(() => new Set(expandedThreadKeys), [expandedThreadKeys]);
  const threadGroups = useMemo(
    () => (groupingActive ? groupMessagesByThread(visibleMessages) : []),
    [groupingActive, visibleMessages]
  );
  const visibleRows = useMemo(
    () => (groupingActive ? flattenVisibleThreadRows(threadGroups, expandedSet) : []),
    [expandedSet, groupingActive, threadGroups]
  );
  const visibleRowMessages: MessageSummary[] = useMemo(() => {
    if (!groupingActive) return visibleMessages;
    return visibleRows.map((row) => row.message);
  }, [groupingActive, visibleMessages, visibleRows]);
  // 搜索是跨视图全局检索，筛选芯片不再被「未读 / 星标视图」锁死，用户随时可清除。
  const filterLockView = searchEngaged ? '' : activeView;
  const clearableFilters = hasClearableListFilters(listFilters, filterLockView);
  const scopedDrafts = draftsForAccount(activeAccountId, drafts, serverDrafts);

  const profileAccountId =
    activeFolder?.accountId ||
    visibleMessages[0]?.accountId ||
    accounts.find((a) => !a.paused)?.id ||
    'all';
  const avatarLookupEmails = visibleMessages.slice(0, 40).map((m) =>
    isSentLikeFolder && m.to && m.to.length > 0 ? m.to[0].email || m.senderEmail : m.senderEmail
  );
  const contactProfiles = useContactProfiles(profileAccountId, avatarLookupEmails);

  const checkedSet = new Set(checkedMessageIds);
  const checkedMsgs = visibleMessages.filter((m) => checkedSet.has(m.id));

  const handleRowClick = (e: React.MouseEvent, msg: MessageSummary) => {
    const row = groupingActive
      ? visibleRows.find((candidate) => candidate.message.id === msg.id)
      : undefined;
    // ⌘ / Ctrl 多选
    if (e.metaKey || e.ctrlKey) {
      e.preventDefault();
      if (row) {
        onCheckedChange(toggleThreadRowSelection(checkedMessageIds, row));
      } else {
        const next = new Set(checkedMessageIds);
        if (next.has(msg.id)) next.delete(msg.id);
        else next.add(msg.id);
        onCheckedChange(Array.from(next));
      }
      setLastAnchorId(msg.id);
      return;
    }
    // Shift 区间连选
    if (e.shiftKey && lastAnchorId) {
      e.preventDefault();
      if (groupingActive) {
        const rangeIds = selectThreadRowRange(
          checkedMessageIds,
          visibleRows,
          lastAnchorId,
          msg.id
        );
        if (rangeIds) {
          onCheckedChange(rangeIds);
          return;
        }
      }
      const start = visibleRowMessages.findIndex((m) => m.id === lastAnchorId);
      const end = visibleRowMessages.findIndex((m) => m.id === msg.id);
      if (start !== -1 && end !== -1) {
        const [lo, hi] = start < end ? [start, end] : [end, start];
        const rangeIds = visibleRowMessages.slice(lo, hi + 1).map((m) => m.id);
        onCheckedChange(Array.from(new Set([...checkedMessageIds, ...rangeIds])));
        return;
      }
    }
    if (checkedMessageIds.length > 0) {
      onCheckedChange([]);
    }
    setLastAnchorId(msg.id);
    onSelectMessage(msg);
  };

  const handleToggleCheckbox = (
    e: React.MouseEvent,
    msg: MessageSummary,
    groupIds?: string[]
  ) => {
    e.stopPropagation();
    const next = new Set(checkedMessageIds);
    if (groupIds && groupIds.length > 1) {
      const allChecked = groupIds.every((id) => next.has(id));
      for (const id of groupIds) {
        if (allChecked) next.delete(id);
        else next.add(id);
      }
    } else if (next.has(msg.id)) {
      next.delete(msg.id);
    } else {
      next.add(msg.id);
    }
    onCheckedChange(Array.from(next));
    setLastAnchorId(msg.id);
  };

  const handleDragStart = (e: React.DragEvent, msg: MessageSummary) => {
    const dragIds =
      checkedSet.has(msg.id) && checkedMsgs.length > 0
        ? checkedMsgs.filter((m) => m.accountId === msg.accountId).map((m) => m.id)
        : [msg.id];
    const payload: MailDragPayload = {
      accountId: msg.accountId,
      messageIds: dragIds,
    };
    const serialized = JSON.stringify(payload);
    e.dataTransfer.setData(MAIL_DRAG_MIME, serialized);
    e.dataTransfer.setData('text/plain', serialized);
    e.dataTransfer.effectAllowed = 'move';
  };

  const renderMessageRow = (
    msg: MessageSummary,
    options?: {
      group?: ThreadGroup<MessageSummary>;
      isRepresentative?: boolean;
      collapsed?: boolean;
    }
  ) => {
    const group = options?.group;
    const isRepresentative = options?.isRepresentative ?? false;
    const collapsed = options?.collapsed ?? false;
    const summaryUnread = group && isRepresentative ? group.hasUnread : !msg.isRead;
    const summaryStarred = group && isRepresentative ? group.hasStarred : msg.localStarred;
    const summaryAttachments =
      group && isRepresentative ? group.hasAttachments : msg.hasAttachments;
    const selected =
      selectedMessageId === msg.id ||
      (collapsed && Boolean(group?.messageIds.includes(selectedMessageId ?? '')));
    const collapsedGroupIds =
      collapsed && group && group.memberCount > 1 ? group.messageIds : undefined;
    const isChecked = collapsedGroupIds
      ? collapsedGroupIds.every((id) => checkedSet.has(id))
      : checkedSet.has(msg.id);
    const acc = getAccount(msg.accountId);

    // 「已发送邮件 / 草稿」优先展示收件人，其余视图展示发件人
    const displayParty =
      isSentLikeFolder && msg.to && msg.to.length > 0
        ? `收件人：${msg.to.map((r) => r.name || r.email).join('、')}`
        : msg.senderName;
    const avatarEmail = (
      isSentLikeFolder && msg.to && msg.to.length > 0
        ? msg.to[0].email || msg.senderEmail
        : msg.senderEmail
    )
      .trim()
      .toLowerCase();
    const avatarProfile = avatarEmail ? contactProfiles[avatarEmail] : undefined;
    const initial = (
      (isSentLikeFolder && msg.to?.[0]?.name) ||
      msg.senderName ||
      msg.senderEmail ||
      '?'
    )
      .slice(0, 1)
      .toUpperCase();

    const activeAccountCount = accounts.filter((a) => !a.paused).length;
    const showAccountTag = activeAccountCount > 1 && activeView !== 'folder' && Boolean(acc);

    return (
      <div
        key={msg.id}
        data-msg-id={msg.id}
        data-scroll-msg-id={
          collapsed && group && selected && selectedMessageId && selectedMessageId !== msg.id
            ? selectedMessageId
            : undefined
        }
        draggable
        onDragStart={(e) => handleDragStart(e, msg)}
        onClick={(e) => handleRowClick(e, msg)}
        onContextMenu={(e) => {
          e.preventDefault();
          e.stopPropagation();
          const targets =
            checkedSet.has(msg.id) && checkedMsgs.length > 1 ? checkedMsgs : [msg];
          const threadGroup = groupingActive
            ? findThreadGroupForMessage(threadGroups, msg.id)
            : null;
          closeAllFloatingLayers();
          setContextMenu({
            x: e.clientX,
            y: e.clientY,
            targetMsgs: targets,
            primary: msg,
            group:
              threadGroup &&
              threadGroup.memberCount > 1 &&
              targets.length === 1 &&
              !expandedSet.has(threadGroup.key)
                ? { key: threadGroup.key, members: threadGroup.members }
                : undefined,
          });
        }}
        className={`group relative flex cursor-pointer items-start gap-2.5 rounded-2xl border px-3 py-2.5 transition-[background-color,border-color,box-shadow] ${
          isChecked
            ? 'border-blue-500/45 bg-blue-50/85 shadow-xs'
            : selected
              ? 'border-blue-500/35 bg-blue-50/65 shadow-xs'
              : 'border-black/[0.045] bg-white/80 hover:border-black/[0.1] hover:bg-white'
        }`}
      >
        {/* 头像 / 多选勾选框叠加切换（仅悬停头像本身或已进入多选态时切换，避免滑过邮件行时头像消失） */}
        <div
          onClick={(e) => handleToggleCheckbox(e, msg, collapsedGroupIds)}
          title="点击头像勾选多选（也支持按住 ⌘ / Shift 整行多选）"
          className="group/avatar relative mt-0.5 h-8 w-8 shrink-0"
        >
          <div
            className={`flex h-8 w-8 items-center justify-center overflow-hidden rounded-full bg-zinc-900/[0.06] text-[12px] font-semibold text-zinc-700 transition-opacity ${
              isChecked || checkedMessageIds.length > 0
                ? 'opacity-0'
                : 'group-hover/avatar:opacity-0'
            }`}
          >
            {avatarProfile?.hasPhoto && avatarProfile.avatarDataUrl ? (
              <img
                src={avatarProfile.avatarDataUrl}
                alt={displayParty}
                className="h-full w-full object-cover"
              />
            ) : (
              initial
            )}
          </div>
          <div
            className={`absolute inset-0 flex items-center justify-center rounded-full transition-all ${
              isChecked
                ? 'bg-blue-600 text-white opacity-100 shadow-xs'
                : checkedMessageIds.length > 0
                  ? 'border-[1.5px] border-zinc-400/80 bg-zinc-50 text-zinc-400 opacity-100 hover:border-blue-500 hover:bg-blue-50/80 hover:text-blue-600'
                  : 'border-[1.5px] border-blue-400/80 bg-blue-50/80 text-blue-600 opacity-0 group-hover/avatar:opacity-100'
            }`}
          >
            <Check className="h-3.5 w-3.5" />
          </div>
          {summaryUnread && !isChecked && (
            <span
              title="未读邮件"
              className="pointer-events-none absolute -top-0.5 -right-0.5 h-2.5 w-2.5 rounded-full bg-blue-500 ring-2 ring-white"
            />
          )}
        </div>

        <div className="min-w-0 flex-1">
          {/* 固定高度 h-5，悬停切快捷按钮不产生布局抖动 */}
          <div className="relative flex h-5 items-center justify-between gap-2">
            <div className="flex min-w-0 items-center gap-1.5">
              <span
                className={`truncate text-[13px] ${
                  summaryUnread ? 'font-semibold text-zinc-950' : 'font-medium text-zinc-600'
                }`}
              >
                {displayParty}
              </span>
              {showAccountTag && acc && (
                <span className="shrink-0 rounded bg-black/[0.045] px-1 py-0.2 text-[9.5px] font-normal text-zinc-500">
                  {acc.label}
                </span>
              )}
              {group && isRepresentative && group.memberCount > 1 && (
                <button
                  type="button"
                  aria-expanded={!collapsed}
                  aria-label={
                    collapsed
                      ? `展开会话往来，共 ${group.memberCount} 封`
                      : `收起会话往来，共 ${group.memberCount} 封`
                  }
                  title={
                    collapsed
                      ? `展开会话往来（共 ${group.memberCount} 封）`
                      : `收起会话往来（共 ${group.memberCount} 封）`
                  }
                  onClick={(e) => {
                    e.stopPropagation();
                    onToggleThreadExpanded(group.key);
                  }}
                  className={`inline-flex h-4 min-w-4 shrink-0 items-center justify-center rounded-full px-1 text-[10px] font-semibold tabular-nums transition ${
                    collapsed
                      ? 'bg-black/[0.06] text-zinc-600 hover:bg-black/[0.1]'
                      : 'bg-blue-500/10 text-blue-700 hover:bg-blue-500/15'
                  }`}
                >
                  {group.memberCount}
                </button>
              )}
              {msg.importance === 'high' && (
                <span
                  title="高重要性邮件"
                  className="inline-flex h-3.5 w-3.5 shrink-0 items-center justify-center rounded-full bg-rose-500/12 text-[10px] font-bold text-rose-600"
                >
                  !
                </span>
              )}
              {msg.meeting && (
                <span
                  title={
                    msg.meeting.messageType === 'cancellation'
                      ? '会议已取消'
                      : msg.meeting.messageType === 'response'
                        ? '会议回执'
                        : '会议邀请'
                  }
                >
                  <Calendar
                    className={`h-3 w-3 shrink-0 ${
                      msg.meeting.messageType === 'cancellation'
                        ? 'text-rose-500'
                        : 'text-blue-500'
                    }`}
                  />
                </span>
              )}
              {(msg.lastVerb === 'replied' || msg.lastVerb === 'replied_all') && (
                <span title={msg.lastVerb === 'replied_all' ? '已回复全部' : '已回复'}>
                  <Reply className="h-3 w-3 shrink-0 text-zinc-400" />
                </span>
              )}
              {msg.lastVerb === 'forwarded' && (
                <span title="已转发">
                  <Forward className="h-3 w-3 shrink-0 text-zinc-400" />
                </span>
              )}
              {summaryStarred && (
                <Star className="h-3 w-3 shrink-0 fill-amber-400 text-amber-400" />
              )}
              {!summaryStarred && msg.flagStatus === 'complete' && (
                <span title="旗标已完成">
                  <CheckCircle2 className="h-3 w-3 shrink-0 text-emerald-500" />
                </span>
              )}
            </div>

            <div className="relative flex h-5 shrink-0 items-center justify-end">
              <span className="flex items-center gap-1 text-[11px] tabular-nums text-zinc-400 transition-opacity group-hover:opacity-0">
                {summaryAttachments && <Paperclip className="h-3 w-3 text-zinc-400" />}
                {formatMailTime(msg.receivedAt)}
              </span>

              <div
                onClick={(e) => e.stopPropagation()}
                className="pointer-events-none absolute right-0 flex items-center gap-0.5 opacity-0 transition-opacity group-hover:pointer-events-auto group-hover:opacity-100"
              >
                <button
                  onClick={() => onToggleStar(msg.id)}
                  title="星标邮件 (S)"
                  className="rounded-md p-1 text-zinc-400 hover:bg-black/[0.06] hover:text-amber-500"
                >
                  <Star
                    className={`h-3.5 w-3.5 ${
                      msg.localStarred ? 'fill-amber-400 text-amber-400' : ''
                    }`}
                  />
                </button>
                <button
                  onClick={() => onRequestMove([msg])}
                  title="移动到文件夹…"
                  className="rounded-md p-1 text-zinc-400 hover:bg-black/[0.06] hover:text-blue-600"
                >
                  <FolderInput className="h-3.5 w-3.5" />
                </button>
                <button
                  onClick={() => onArchiveLocal(msg.id, !msg.localArchived)}
                  title={msg.localArchived ? '取消本地归档' : '仅本地归档 (E)'}
                  className="rounded-md p-1 text-zinc-400 hover:bg-black/[0.06] hover:text-emerald-600"
                >
                  {msg.localArchived ? (
                    <Check className="h-3.5 w-3.5" />
                  ) : (
                    <Archive className="h-3.5 w-3.5" />
                  )}
                </button>
                <button
                  onClick={() => onRequestDelete([msg])}
                  title="删除（移入服务器「已删除邮件」）"
                  className="rounded-md p-1 text-zinc-400 hover:bg-rose-50 hover:text-rose-600"
                >
                  <Trash2 className="h-3.5 w-3.5" />
                </button>
              </div>
            </div>
          </div>

          <div
            className={`mt-0.5 truncate text-[12.5px] ${
              summaryUnread ? 'font-medium text-zinc-900' : 'text-zinc-700'
            }`}
          >
            {msg.subject}
          </div>

          <div className="mt-0.5 flex items-center justify-between gap-2">
            <p className="line-clamp-1 text-[11.5px] text-zinc-500">
              {msg.ai?.oneLineAsk || msg.bodyPreview || '（无预览文本，点击按需拉取正文）'}
            </p>
            {activeView === 'snoozed' && msg.localSnoozedUntil && (
              <span
                title={`稍后至 ${formatSnoozeLabel(msg.localSnoozedUntil, new Date())}，到期自动移回收件箱`}
                className="inline-flex h-4 shrink-0 items-center gap-1 rounded-full bg-amber-500/12 px-1.5 text-[10px] font-medium text-amber-700"
              >
                <Clock className="h-2.5 w-2.5 shrink-0" />
                <span className="max-w-[104px] truncate">
                  {formatSnoozeLabel(msg.localSnoozedUntil, new Date())}
                </span>
              </span>
            )}
            <span
              title={msg.bodyCached ? '正文已缓存到本地，离线可读' : '打开时按需拉取正文（节省本地空间）'}
              className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                msg.bodyCached ? 'bg-emerald-400' : 'bg-zinc-300'
              }`}
            />
          </div>

          {(msg.ai?.intentLabel || (msg.categories && msg.categories.length > 0)) && (
            <div className="mt-1 flex flex-wrap items-center gap-1">
              {msg.ai?.intentLabel && (
                <span
                  title={aiClassificationTitle(msg.ai, msg.ai.confidence)}
                  className={`inline-flex items-center gap-1 rounded-full px-1.5 py-0.2 text-[10px] font-medium ${aiIntentBadgeClass(msg.ai)}`}
                >
                  <Sparkles className="h-2.5 w-2.5 shrink-0" />
                  <span>{msg.ai.intentLabel}</span>
                </span>
              )}
              {(msg.categories || []).slice(0, 2).map((cat) => {
                const st = getCategoryChipStyle(cat, categoryColorMap);
                return (
                  <span
                    key={cat}
                    className={`inline-flex max-w-[110px] items-center gap-1 rounded-full border px-1.5 py-0.2 text-[10px] font-medium ${st.bg} ${st.text}`}
                  >
                    <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${st.dot}`} />
                    <span className="truncate">{cat}</span>
                  </span>
                );
              })}
              {msg.categories && msg.categories.length > 2 && (
                <span className="text-[10px] text-zinc-400">+{msg.categories.length - 2}</span>
              )}
            </div>
          )}
        </div>
      </div>
    );
  };

  const copyWithToast = useCallback(
    (text: string, okMsg: string) => {
      void copyTextToClipboard(text).then((ok) => {
        onToast?.(ok ? okMsg : '复制失败，请重试');
      });
    },
    [onToast]
  );

  const accountCanServerWrite = (accountId: string) => {
    const acc = getAccount(accountId);
    return Boolean(acc && !acc.readOnlyMode && !acc.paused);
  };

  const contextMenuItems: ContextMenuItem[] = (() => {
    if (!contextMenu) return [];
    const { targetMsgs, primary } = contextMenu;
    const ids = targetMsgs.map((m) => m.id);
    const inDeletedFolder =
      activeView === 'folder' && activeFolder?.folderType === 'deleted';
    if (targetMsgs.length > 1) {
      const allStarred = targetMsgs.every((m) => m.localStarred);
      const allArchived = targetMsgs.every((m) => m.localArchived);
      const accountsWritable = targetMsgs.every((m) => accountCanServerWrite(m.accountId));
      return [
        {
          id: 'batch-read',
          label: `将 ${targetMsgs.length} 封标为${primary.isRead ? '未读' : '已读'}`,
          icon: primary.isRead ? (
            <MailOpen className="h-3.5 w-3.5" />
          ) : (
            <MailCheck className="h-3.5 w-3.5" />
          ),
          disabled: !accountsWritable,
          onSelect: () => onBatchSetRead(ids, !primary.isRead),
        },
        {
          id: 'batch-star',
          label: allStarred
            ? `取消 ${targetMsgs.length} 封星标`
            : `为 ${targetMsgs.length} 封加星标`,
          icon: <Star className="h-3.5 w-3.5" />,
          disabled: !onBatchStar,
          onSelect: () => onBatchStar?.(targetMsgs, !allStarred),
        },
        {
          id: 'batch-archive',
          label: allArchived ? '取消本地归档' : '归档（仅本地）',
          icon: <Archive className="h-3.5 w-3.5" />,
          disabled: !onBatchArchiveLocal,
          onSelect: () => onBatchArchiveLocal?.(ids, !allArchived),
        },
        {
          id: 'batch-move',
          label: `移动 ${targetMsgs.length} 封到文件夹…`,
          icon: <FolderInput className="h-3.5 w-3.5" />,
          disabled: !accountsWritable,
          onSelect: () => onRequestMove(targetMsgs),
        },
        { id: 'batch-sep', separator: true },
        {
          id: 'batch-delete',
          label: `删除 ${targetMsgs.length} 封邮件…`,
          icon: <Trash2 className="h-3.5 w-3.5" />,
          danger: true,
          disabled: !accountsWritable || inDeletedFolder,
          onSelect: () => onRequestDelete(targetMsgs),
        },
      ];
    }
    const accountWritable = accountCanServerWrite(primary.accountId);
    const vipActive = isVipActiveForMessage(classificationRules, primary);
    const foldSenderActive = isFoldActiveForMessage(classificationRules, primary, 'sender_email');
    const foldDomainActive = isFoldActiveForMessage(classificationRules, primary, 'sender_domain');
    const senderRuleAvailable = correctionScopeAvailable(primary, 'sender');
    const domainRuleAvailable = correctionScopeAvailable(primary, 'domain');
    return [
      {
        id: 'open',
        label: '打开邮件',
        icon: <Mail className="h-3.5 w-3.5" />,
        onSelect: () => onSelectMessage(primary),
      },
      { id: 'sep-1', separator: true },
      {
        id: 'reply',
        label: '回复',
        icon: <Reply className="h-3.5 w-3.5" />,
        disabled: !accountWritable,
        onSelect: () => onQuickReply(primary, false),
      },
      {
        id: 'reply-all',
        label: '回复全部',
        icon: <ReplyAll className="h-3.5 w-3.5" />,
        disabled: !accountWritable,
        onSelect: () => onQuickReply(primary, true),
      },
      {
        id: 'forward',
        label: '转发',
        icon: <Forward className="h-3.5 w-3.5" />,
        disabled: !accountWritable,
        onSelect: () => onQuickForward(primary),
      },
      { id: 'sep-2', separator: true },
      {
        id: 'toggle-read',
        label: primary.isRead ? '标为未读' : '标为已读',
        icon: primary.isRead ? (
          <MailOpen className="h-3.5 w-3.5" />
        ) : (
          <MailCheck className="h-3.5 w-3.5" />
        ),
        disabled: !accountWritable,
        onSelect: () => onToggleRead(primary.id, !primary.isRead),
      },
      {
        id: 'toggle-star',
        label: primary.localStarred ? '取消星标' : '加星标',
        icon: <Star className="h-3.5 w-3.5" />,
        shortcut: 'S',
        onSelect: () => onToggleStar(primary.id),
      },
      {
        id: 'snooze',
        label: '稍后处理',
        icon: <Clock className="h-3.5 w-3.5" />,
        shortcut: 'L',
        onSelect: () =>
          onOpenSnoozePicker(
            primary.id,
            contextMenu ? new DOMRect(contextMenu.x, contextMenu.y, 0, 0) : undefined
          ),
      },
      {
        id: 'archive',
        label: primary.localArchived ? '取消归档（仅本地）' : '归档（仅本地）',
        icon: <Archive className="h-3.5 w-3.5" />,
        shortcut: 'E',
        onSelect: () => onArchiveLocal(primary.id, !primary.localArchived),
      },
      {
        id: 'move',
        label: '移动到文件夹…',
        icon: <FolderInput className="h-3.5 w-3.5" />,
        disabled: !accountWritable,
        onSelect: () => onRequestMove(targetMsgs),
      },
      ...(contextMenu.group
        ? (() => {
            const members = contextMenu.group.members;
            const memberIds = members.map((m) => m.id);
            const groupWritable = members.every((m) => accountCanServerWrite(m.accountId));
            const items: ContextMenuItem[] = [
              { id: 'thread-sep', separator: true },
              {
                id: 'thread-set-read',
                label: `将该会话全部标为已读（共 ${members.length} 封）`,
                icon: <MailCheck className="h-3.5 w-3.5" />,
                disabled: !groupWritable,
                onSelect: () => onBatchSetRead(memberIds, true),
              },
              {
                id: 'thread-archive',
                label: `本地归档整组（共 ${members.length} 封）`,
                icon: <Archive className="h-3.5 w-3.5" />,
                disabled: !onBatchArchiveLocal,
                onSelect: () => onBatchArchiveLocal?.(memberIds, true),
              },
            ];
            return items;
          })()
        : []),
      ...(onToggleVip || onToggleFold || onCorrectClassification
        ? [{ id: 'classify-sep', separator: true }]
        : []),
      ...(onToggleVip
        ? [
            {
              id: 'toggle-vip',
              label: vipActive ? '取消 VIP' : '设为 VIP（始终待你行动）',
              icon: <Star className={`h-3.5 w-3.5 ${vipActive ? 'fill-amber-400 text-amber-500' : ''}`} />,
              onSelect: () => onToggleVip(primary),
            },
          ]
        : []),
      ...(onToggleFold
        ? [
            {
              id: 'fold-sender',
              label: foldSenderActive ? '取消折叠此发件人通知' : '始终折叠此发件人通知',
              icon: <BellOff className="h-3.5 w-3.5" />,
              disabled: !senderRuleAvailable,
              onSelect: () => onToggleFold(primary, 'sender_email'),
            },
            {
              id: 'fold-domain',
              label: foldDomainActive ? '取消折叠此域名通知' : '始终折叠此域名通知',
              icon: <BellOff className="h-3.5 w-3.5" />,
              disabled: !domainRuleAvailable,
              onSelect: () => onToggleFold(primary, 'sender_domain'),
            },
          ]
        : []),
      ...(onCorrectClassification
        ? [
            {
              id: 'correct-classification',
              label: '修正分类…',
              icon: <Tag className="h-3.5 w-3.5" />,
              onSelect: () => onCorrectClassification(primary),
            },
          ]
        : []),
      { id: 'sep-3', separator: true },
      {
        id: 'copy-sender',
        label: '复制发件人',
        icon: <Copy className="h-3.5 w-3.5" />,
        disabled: !primary.senderEmail?.trim(),
        onSelect: () => copyWithToast(primary.senderEmail.trim(), '已复制发件人地址'),
      },
      {
        id: 'copy-subject',
        label: '复制主题',
        icon: <Copy className="h-3.5 w-3.5" />,
        disabled: !primary.subject?.trim(),
        onSelect: () => copyWithToast(primary.subject, '已复制邮件主题'),
      },
      {
        id: 'print',
        label: '打印…',
        icon: <Printer className="h-3.5 w-3.5" />,
        shortcut: '⌘P',
        disabled: !onPrintMessage,
        onSelect: () => onPrintMessage?.(primary),
      },
      { id: 'sep-4', separator: true },
      {
        id: 'delete',
        label: '删除到已删除邮件…',
        icon: <Trash2 className="h-3.5 w-3.5" />,
        danger: true,
        disabled: !accountWritable || inDeletedFolder,
        onSelect: () => onRequestDelete(targetMsgs),
      },
    ];
  })();

  const showAITriage = !isSearchMode && onRunAITriage && activeView !== 'drafts' && messages.length > 0;

  return (
    <section className="flex h-full flex-col border-r border-black/[0.06] bg-white/50">
      {/* 顶部标题栏与可拖拽区域 */}
      <div className="native-titlebar-height app-drag-region flex shrink-0 items-center justify-between gap-3 border-b border-black/[0.05] px-4">
        <div className={`flex min-w-0 items-center gap-2 ${syncHint ? 'max-w-[50%] shrink-0' : ''}`}>
          <h1 className="min-w-0 truncate text-[14px] font-semibold text-zinc-900">
            {isSearchMode ? '搜索结果' : title}
          </h1>
          {isSearchMode ? (
            <span className="shrink-0 whitespace-nowrap rounded-full bg-blue-500/10 px-1.5 py-0.5 text-[11px] font-medium tabular-nums text-blue-700">
              {visibleMessages.length}
            </span>
          ) : (
            <span className="shrink-0 whitespace-nowrap rounded-full bg-black/[0.05] px-1.5 py-0.5 text-[11px] font-medium tabular-nums text-zinc-500">
              {activeView === 'drafts'
                ? scopedDrafts.local.length + scopedDrafts.server.length
                : messages.length}
            </span>
          )}
        </div>
        {(syncHint || showAITriage) && (
          <div className={`app-no-drag flex items-center gap-1.5 ${syncHint ? 'min-w-0' : 'shrink-0'}`}>
            {syncHint && (
              <span className="truncate text-[11px] text-blue-600" title={syncHint}>{syncHint}</span>
            )}
            {showAITriage && (
              <button
                type="button"
                disabled={aiTriaging}
                onClick={onRunAITriage}
                title="使用 AI 自动整理当前列表中的邮件"
                className="inline-flex h-6 shrink-0 items-center gap-1 whitespace-nowrap rounded-lg border border-black/[0.06] bg-white/80 px-2 text-[11px] font-medium text-zinc-600 transition hover:border-blue-500/30 hover:bg-blue-50/70 hover:text-blue-700 disabled:opacity-50"
              >
                {aiTriaging ? (
                  <Loader2 className="h-3 w-3 animate-spin text-blue-600" />
                ) : (
                  <Sparkles className="h-3 w-3 text-indigo-500" />
                )}
                <span>智能分类</span>
              </button>
            )}
          </div>
        )}
      </div>

      {/* 快捷筛选芯片与可选会话聚合开关：固定高度 h-9，避免切换时布局抖动 */}
      {filterBarVisible && (
        <div
          role="group"
          aria-label="快捷筛选"
          className="flex h-9 shrink-0 items-center justify-between gap-2 border-b border-black/[0.04] px-3.5"
        >
          <div className="flex min-w-0 items-center gap-1.5">
            {(
              [
                { key: 'unread', label: '未读' },
                { key: 'hasAttachments', label: '有附件' },
                { key: 'starred', label: '星标' },
              ] as { key: ListFilterKey; label: string }[]
            ).map(({ key, label }) => {
              const active = listFilters[key];
              const locked = isListFilterLocked(key, filterLockView);
              return (
                <button
                  key={key}
                  type="button"
                  aria-pressed={active}
                  disabled={locked}
                  title={
                    locked
                      ? `当前视图已按${label}筛选`
                      : searchEngaged
                        ? `按${label}筛选搜索结果（可组合）`
                        : `按${label}筛选（可组合）`
                  }
                  onClick={() => {
                    if (!locked) onToggleListFilter(key);
                  }}
                  className={`inline-flex h-6 items-center rounded-full border px-2.5 text-[11px] font-medium transition ${
                    active
                      ? 'border-blue-500/30 bg-blue-500/10 text-blue-700'
                      : 'border-black/[0.07] bg-white/70 text-zinc-600 hover:border-black/[0.12] hover:bg-white hover:text-zinc-900'
                  } ${locked ? 'cursor-default' : ''}`}
                >
                  {label}
                </button>
              );
            })}
            {clearableFilters && (
              <button
                type="button"
                onClick={onClearListFilters}
                title="清除全部快捷筛选"
                className="rounded-full px-1.5 py-0.5 text-[11px] font-medium text-zinc-500 transition hover:bg-black/[0.05] hover:text-zinc-800"
              >
                清除
              </button>
            )}
          </div>
          {!searchEngaged && (
            <button
              type="button"
              aria-pressed={threadGrouping}
              aria-label={threadGrouping ? '切换为平铺列表' : '按会话聚合'}
              title={threadGrouping ? '切换为平铺列表' : '按会话聚合（折叠 Re: 往来）'}
              onClick={onToggleThreadGrouping}
              className={`inline-flex h-6 w-6 shrink-0 items-center justify-center rounded-lg border transition ${
                threadGrouping
                  ? 'border-blue-500/30 bg-blue-500/10 text-blue-600'
                  : 'border-transparent text-zinc-400 hover:bg-black/[0.05] hover:text-zinc-700'
              }`}
            >
              <MessagesSquare className="h-3.5 w-3.5" />
            </button>
          )}
        </div>
      )}

      {/* 搜索激活态轻状态条（统一由左侧全局搜索框输入，此处仅展示双轨检索状态与快捷操作） */}
      {searchState !== 'idle' && (
        <div className="flex shrink-0 items-center justify-between gap-2 border-b border-blue-500/12 bg-blue-50/50 px-3.5 py-1.5 text-[11.5px]">
          <div className="flex min-w-0 items-center gap-1.5 text-zinc-600">
            {searchState === 'pending' ? (
              <Loader2 className="h-3 w-3 shrink-0 animate-spin text-blue-600" />
            ) : (
              <Search className={`h-3 w-3 shrink-0 ${searchState === 'error' ? 'text-rose-500' : 'text-blue-500'}`} />
            )}
            <span className="truncate">
              {searchState === 'pending'
                ? '正在检索…'
                : searchState === 'error'
                  ? '检索失败'
                  : `关键词「${searchQuery.trim()}」`}
            </span>
          </div>
          <div className="flex shrink-0 items-center gap-1.5">
            {accounts.length > 0 && (
              <button
                type="button"
                disabled={searching}
                onClick={() => onRunSearch(true)}
                className="inline-flex items-center gap-1 rounded-md bg-white/90 px-2 py-0.5 text-[11px] font-medium text-blue-600 ring-1 ring-blue-500/20 transition hover:bg-blue-50 disabled:opacity-50"
              >
                <Cloud className="h-3 w-3" />
                <span>搜服务器历史</span>
              </button>
            )}
            <button
              type="button"
              onClick={onClearSearch}
              title="退出搜索"
              className="rounded-md p-0.5 text-zinc-400 transition hover:bg-black/[0.06] hover:text-zinc-700"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
        </div>
      )}

      {/* 批量多选操作条 */}
      {checkedMsgs.length > 0 && (
        <div className="flex shrink-0 items-center justify-between gap-2 border-b border-blue-500/15 bg-blue-50/75 px-3 py-1.5 text-[11.5px]">
          <span className="font-semibold text-blue-900">已选 {checkedMsgs.length} 封</span>
          <div className="flex items-center gap-1">
            <button
              onClick={() => onBatchSetRead(checkedMsgs.map((m) => m.id), true)}
              title="批量标为已读"
              className="rounded-lg px-2 py-1 font-medium text-zinc-700 hover:bg-white/80"
            >
              已读
            </button>
            <button
              onClick={() => onBatchSetRead(checkedMsgs.map((m) => m.id), false)}
              title="批量标为未读"
              className="rounded-lg px-2 py-1 font-medium text-zinc-700 hover:bg-white/80"
            >
              未读
            </button>
            <button
              onClick={() => onRequestMove(checkedMsgs)}
              title="批量移动到文件夹"
              className="inline-flex items-center gap-1 rounded-lg px-2 py-1 font-medium text-blue-700 hover:bg-white/80"
            >
              <FolderInput className="h-3 w-3" />
              <span>移动</span>
            </button>
            <button
              onClick={() => onRequestDelete(checkedMsgs)}
              title="批量移入服务器已删除邮件"
              className="inline-flex items-center gap-1 rounded-lg px-2 py-1 font-medium text-rose-600 hover:bg-rose-50"
            >
              <Trash2 className="h-3 w-3" />
              <span>删除</span>
            </button>
            <button
              onClick={() => onCheckedChange([])}
              title="取消多选"
              className="rounded-lg p-1 text-zinc-400 hover:bg-white/80 hover:text-zinc-700"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </div>
        </div>
      )}

      {/* 列表主体 */}
      <div className="min-h-0 flex-1 overflow-y-auto px-3 py-2.5">
        {accounts.length === 0 && activeView !== 'drafts' && !isSearchMode ? (
          <div className="mx-auto mt-10 max-w-[300px] rounded-2xl border border-black/[0.06] bg-white/85 p-5 text-center shadow-xs">
            <div className="mx-auto mb-3 flex h-10 w-10 items-center justify-center rounded-2xl bg-blue-500/10 text-blue-600">
              <Mail className="h-5 w-5" />
            </div>
            <h2 className="text-[14px] font-semibold text-zinc-900">
              接入你的邮箱
            </h2>
            <p className="mt-1.5 text-[12px] leading-relaxed text-zinc-500">
              采用滑动窗口 + 按需拉取正文/附件机制，大邮箱也不占本地硬盘。
            </p>
            <button
              onClick={onOpenConnectAccount}
              className="mt-4 inline-flex w-full items-center justify-center gap-1.5 rounded-xl bg-zinc-900 px-3.5 py-2 text-[12.5px] font-medium text-white transition hover:bg-zinc-800"
            >
              <Plus className="h-4 w-4" />
              <span>立即接入账号</span>
            </button>
            <div className="mt-3 inline-flex items-center gap-1 text-[11px] text-emerald-700">
              <ShieldCheck className="h-3.5 w-3.5" />
              <span>支持 Outlook (Graph)、自建 Exchange (EWS / ActiveSync) 与通用 IMAP 邮箱</span>
            </div>
          </div>
        ) : searchState === 'pending' ? (
          <div className="mt-12 flex items-center justify-center gap-2 text-[12.5px] text-zinc-400">
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
            <span>正在检索…</span>
          </div>
        ) : searchState === 'error' ? (
          <div className="mx-auto mt-12 max-w-[280px] text-center">
            <p className="text-[13px] font-medium text-zinc-700">检索失败</p>
            <p className="mt-1 text-[12px] leading-relaxed text-zinc-500">{searchError || '请稍后重试'}</p>
            <button
              type="button"
              onClick={() => onRunSearch(false)}
              className="mt-3 inline-flex items-center gap-1.5 rounded-xl border border-black/[0.07] bg-white/80 px-3 py-1.5 text-[12px] font-medium text-zinc-700 transition hover:bg-white"
            >
              重试
            </button>
          </div>
        ) : activeView === 'drafts' && !isSearchMode ? (
          (() => {
            const remoteOnlyDrafts = scopedDrafts.server;
            if (scopedDrafts.local.length === 0 && remoteOnlyDrafts.length === 0) {
              return (
                <div className="mt-12 text-center text-[12.5px] text-zinc-400">
                  暂无草稿，按 <kbd className="rounded bg-black/[0.05] px-1.5 py-0.5">C</kbd> 新建。
                </div>
              );
            }
            return (
              <div className="space-y-2.5">
                {scopedDrafts.local.length > 0 && (
                  <div className="space-y-1.5">
                    {scopedDrafts.local.map((d) => {
                      const selected = selectedMessageId === localDraftSelectionId(d.id);
                      return (
                      <div
                        key={d.id}
                        data-msg-id={localDraftSelectionId(d.id)}
                        onClick={() => onOpenDraft(d)}
                        className={`group flex cursor-pointer items-start justify-between gap-2 rounded-2xl border px-3 py-2.5 transition ${
                          selected
                            ? 'border-blue-500/35 bg-blue-50/65 shadow-xs'
                            : 'border-black/[0.05] bg-white/85 hover:border-blue-500/30 hover:bg-white'
                        }`}
                      >
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-1.5 text-[12.5px] font-medium text-zinc-900">
                            <FileEdit className="h-3.5 w-3.5 shrink-0 text-blue-500" />
                            <span className="truncate">{d.subject || '（无主题草稿）'}</span>
                            {d.source === 'mcp-agent' && (
                              <span
                                title={
                                  d.sourceAgent
                                    ? `由本机 Agent（${d.sourceAgent}）通过 Local MCP 生成`
                                    : '由本机 Agent 通过 Local MCP 生成'
                                }
                                className="shrink-0 rounded-full bg-indigo-500/12 px-1.5 py-0.5 text-[10px] font-medium text-indigo-700"
                              >
                                Agent 拟稿
                              </span>
                            )}
                            {d.syncedToServer ? (
                              <span className="shrink-0 rounded-full bg-emerald-500/10 px-1.5 py-0.5 text-[10px] font-medium text-emerald-700">
                                已同步服务器
                              </span>
                            ) : (
                              <span className="shrink-0 rounded-full bg-zinc-500/10 px-1.5 py-0.5 text-[10px] font-medium text-zinc-500">
                                本地草稿
                              </span>
                            )}
                          </div>
                          <div className="mt-0.5 flex items-center justify-between gap-2 text-[11.5px] text-zinc-500">
                            <span className="truncate">收件人：{d.to || '未填写'}</span>
                            <span className="shrink-0 text-[10.5px] tabular-nums text-zinc-400">
                              {formatMailTime(d.updatedAt)}
                            </span>
                          </div>
                          <div className="mt-0.5 line-clamp-1 text-[11.5px] text-zinc-400">
                            {d.body || '（空白正文）'}
                          </div>
                        </div>
                        <button
                          onClick={(e) => {
                            e.stopPropagation();
                            onDeleteDraft(d.id);
                          }}
                          title="删除草稿"
                          className="rounded-lg p-1.5 text-zinc-400 opacity-0 transition group-hover:opacity-100 hover:bg-rose-50 hover:text-rose-600"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                      );
                    })}
                  </div>
                )}

                {remoteOnlyDrafts.length > 0 && (
                  <div>
                    <div className="mb-1.5 flex items-center gap-1.5 px-1 text-[11px] font-medium text-zinc-400">
                      <Cloud className="h-3 w-3 text-blue-500" />
                      <span>服务器草稿箱（点击继续编辑 · {remoteOnlyDrafts.length}）</span>
                    </div>
                    <div className="space-y-1.5">
                      {remoteOnlyDrafts.map((m) => {
                        const selected = selectedMessageId === m.id;
                        return (
                        <div
                          key={m.id}
                          data-msg-id={m.id}
                          onClick={() => onOpenServerDraft?.(m.id)}
                          className={`group flex cursor-pointer items-start justify-between gap-2 rounded-2xl border px-3 py-2.5 transition ${
                            selected
                              ? 'border-blue-500/35 bg-blue-50/70 shadow-xs'
                              : 'border-blue-500/12 bg-blue-50/35 hover:border-blue-500/30 hover:bg-white'
                          }`}
                        >
                          <div className="min-w-0 flex-1">
                            <div className="flex items-center gap-1.5 text-[12.5px] font-medium text-zinc-900">
                              <Cloud className="h-3.5 w-3.5 shrink-0 text-blue-500" />
                              <span className="truncate">{m.subject || '（无主题草稿）'}</span>
                              <span className="shrink-0 rounded-full bg-blue-500/10 px-1.5 py-0.5 text-[10px] font-medium text-blue-700">
                                远端草稿
                              </span>
                            </div>
                            <div className="mt-0.5 flex items-center justify-between gap-2 text-[11.5px] text-zinc-500">
                              <span className="truncate">
                                收件人：
                                {m.to && m.to.length > 0
                                  ? m.to.map((r) => r.name || r.email).join('、')
                                  : '未填写'}
                              </span>
                              <span className="shrink-0 text-[10.5px] tabular-nums text-zinc-400">
                                {formatMailTime(m.receivedAt)}
                              </span>
                            </div>
                            <div className="mt-0.5 line-clamp-1 text-[11.5px] text-zinc-400">
                              {m.bodyPreview || '（点击拉取服务器草稿继续编辑）'}
                            </div>
                          </div>
                        </div>
                        );
                      })}
                    </div>
                  </div>
                )}
              </div>
            );
          })()
        ) : isSearchMode && matchedSearch ? (
          hasActiveListFilters(listFilters) && visibleMessages.length === 0 ? (
            <div className="mx-auto mt-12 max-w-[280px] text-center">
              <p className="text-[13px] font-medium text-zinc-700">
                当前筛选条件下没有匹配邮件
              </p>
              {clearableFilters && (
                <button
                  type="button"
                  onClick={onClearListFilters}
                  className="mt-3 inline-flex items-center gap-1.5 rounded-xl border border-black/[0.07] bg-white/80 px-3 py-1.5 text-[12px] font-medium text-zinc-700 transition hover:bg-white"
                >
                  清除筛选
                </button>
              )}
            </div>
          ) : (
            <div className="space-y-4">
              <div>
                <div className="mb-1.5 px-1 text-[11px] font-medium text-zinc-400">
                  本地窗口命中 ({searchLocalMatches.length})
                </div>
                {searchLocalMatches.length === 0 ? (
                  <div className="rounded-xl border border-dashed border-zinc-200 py-5 text-center text-[12px] text-zinc-400">
                    本地近期窗口无匹配结果
                  </div>
                ) : (
                  <div className="space-y-1.5">
                    {searchLocalMatches.map((m) => renderMessageRow(m))}
                  </div>
                )}
              </div>

              {matchedSearch.remoteSearched && (
                <div>
                  <div className="mb-1.5 flex items-center justify-between px-1 text-[11px] font-medium text-zinc-400">
                    <span>服务器历史邮件命中 ({searchRemoteMatches.length})</span>
                    <span className="text-[10.5px] text-blue-600">点击即按需拉取正文</span>
                  </div>
                  {matchedSearch.remoteError && (
                    <div className="mb-2 rounded-xl bg-rose-50 px-3 py-2 text-[11.5px] text-rose-700">
                      {matchedSearch.remoteError}
                    </div>
                  )}
                  {searchRemoteMatches.length === 0 ? (
                    <div className="rounded-xl border border-dashed border-zinc-200 py-5 text-center text-[12px] text-zinc-400">
                      服务器未发现额外的历史匹配邮件
                    </div>
                  ) : (
                    <div className="space-y-1.5">
                      {searchRemoteMatches.map((m) => renderMessageRow(m))}
                    </div>
                  )}
                </div>
              )}
            </div>
          )
        ) : messages.length === 0 ? (
          listLoading ? (
            <div className="mt-12 flex items-center justify-center gap-2 text-[12.5px] text-zinc-400">
              <Loader2 className="h-3.5 w-3.5 animate-spin" />
              <span>正在加载…</span>
            </div>
          ) : listLoadError ? (
            <div className="mx-auto mt-12 max-w-[280px] text-center">
              <p className="text-[13px] font-medium text-zinc-700">列表加载失败</p>
              <p className="mt-1 text-[12px] leading-relaxed text-zinc-500">{listLoadError}</p>
              <button
                type="button"
                onClick={onRetryList}
                className="mt-3 inline-flex items-center gap-1.5 rounded-xl border border-black/[0.07] bg-white/80 px-3 py-1.5 text-[12px] font-medium text-zinc-700 transition hover:bg-white"
              >
                重试
              </button>
            </div>
          ) : clearableFilters ? (
            <div className="mx-auto mt-12 max-w-[280px] text-center">
              <p className="text-[13px] font-medium text-zinc-700">
                当前筛选条件下没有匹配邮件
              </p>
              <button
                type="button"
                onClick={onClearListFilters}
                className="mt-3 inline-flex items-center gap-1.5 rounded-xl border border-black/[0.07] bg-white/80 px-3 py-1.5 text-[12px] font-medium text-zinc-700 transition hover:bg-white"
              >
                清除筛选
              </button>
            </div>
          ) : (
            <div className="mt-12 text-center text-[12.5px] text-zinc-400">
              当前视图暂无邮件
            </div>
          )
        ) : (
          <div className="space-y-1.5">
            {groupingActive
              ? threadGroups.map((group) => {
                  const isExpanded = expandedSet.has(group.key);
                  const collapsed = group.memberCount > 1 && !isExpanded;
                  return (
                    <div key={group.key} className="space-y-1.5">
                      {renderMessageRow(group.latest, {
                        group,
                        isRepresentative: true,
                        collapsed,
                      })}
                      {isExpanded && group.members.length > 1 && (
                        <div className="ml-3 space-y-1.5 border-l-2 border-black/[0.06] pl-2">
                          {group.members.slice(1).map((member) =>
                            renderMessageRow(member, {
                              group,
                              isRepresentative: false,
                              collapsed: false,
                            })
                          )}
                        </div>
                      )}
                    </div>
                  );
                })
              : messages.map((m) => renderMessageRow(m))}

            {(activeView === 'folder' || activeView === 'inbox') && accounts.length > 0 && (
              <div className="pt-2 pb-4 text-center">
                <button
                  disabled={loadingOlder}
                  onClick={onLoadOlder}
                  className="inline-flex items-center gap-1.5 rounded-xl border border-black/[0.07] bg-white/80 px-3.5 py-1.5 text-[12px] font-medium text-zinc-600 transition hover:bg-white hover:text-zinc-900 disabled:opacity-50"
                >
                  {loadingOlder ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <CloudDownload className="h-3.5 w-3.5 text-blue-500" />
                  )}
                  <span>{loadingOlder ? '正在从服务器按需拉取更早邮件…' : '按需加载更早邮件'}</span>
                </button>
              </div>
            )}
          </div>
        )}
      </div>

      {/* 邮件列表统一右键菜单：Portal 顶层渲染，脱离滚动容器/overflow/层叠上下文 */}
      <ContextMenu
        position={contextMenu ? { x: contextMenu.x, y: contextMenu.y } : null}
        onClose={() => setContextMenu(null)}
        items={contextMenuItems}
        minWidth={204}
        ariaLabel="邮件操作"
      />
    </section>
  );
};
