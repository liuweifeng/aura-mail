import assert from 'node:assert/strict';
import { describe, it } from 'node:test';
import {
  applyQuickFilters,
  effectiveListFilters,
  EMPTY_LIST_FILTERS,
  findThreadGroupForMessage,
  flattenVisibleMessageIds,
  flattenVisibleThreadRows,
  groupMessagesByThread,
  hasActiveListFilters,
  hasClearableListFilters,
  isListFilterLocked,
  resolveListFilters,
  selectThreadRowRange,
  threadRowMessageIds,
  toggleListFilter,
  toggleThreadRowSelection,
  visibleRowIndexForMessage,
} from './threadGrouping.ts';

type TestMessage = {
  id: string;
  accountId: string;
  conversationId?: string;
  conversationGuid?: string;
  receivedAt: number;
  isRead: boolean;
  hasAttachments: boolean;
  localStarred: boolean;
};

function msg(overrides: Partial<TestMessage> & { id: string }): TestMessage {
  return {
    accountId: 'acc-a',
    receivedAt: 1000,
    isRead: true,
    hasAttachments: false,
    localStarred: false,
    ...overrides,
  };
}

const GUID_HEX = '00112233445566778899aabbccddeeff';
const GUID_BASE64 = Buffer.from(GUID_HEX, 'hex').toString('base64');

describe('applyQuickFilters 与筛选组合', () => {
  const messages = [
    msg({ id: 'unread-att-star', isRead: false, hasAttachments: true, localStarred: true }),
    msg({ id: 'read-att', isRead: true, hasAttachments: true }),
    msg({ id: 'unread-plain', isRead: false }),
    msg({ id: 'read-star', isRead: true, localStarred: true }),
  ];

  it('未勾选任何芯片时保持原顺序', () => {
    assert.deepEqual(
      applyQuickFilters(messages, EMPTY_LIST_FILTERS).map((m) => m.id),
      messages.map((m) => m.id)
    );
    assert.equal(hasActiveListFilters(EMPTY_LIST_FILTERS), false);
  });

  it('单芯片与正交组合按 AND 过滤', () => {
    assert.deepEqual(
      applyQuickFilters(messages, { ...EMPTY_LIST_FILTERS, unread: true }).map((m) => m.id),
      ['unread-att-star', 'unread-plain']
    );
    assert.deepEqual(
      applyQuickFilters(messages, { ...EMPTY_LIST_FILTERS, hasAttachments: true }).map((m) => m.id),
      ['unread-att-star', 'read-att']
    );
    assert.deepEqual(
      applyQuickFilters(messages, { ...EMPTY_LIST_FILTERS, starred: true }).map((m) => m.id),
      ['unread-att-star', 'read-star']
    );
    assert.deepEqual(
      applyQuickFilters(messages, {
        unread: true,
        hasAttachments: true,
        starred: true,
      }).map((m) => m.id),
      ['unread-att-star']
    );
  });

  it('未读 / 星标视图下对应芯片固定高亮且不可清除', () => {
    const unreadView = effectiveListFilters(EMPTY_LIST_FILTERS, 'unread');
    assert.equal(unreadView.unread, true);
    assert.equal(isListFilterLocked('unread', 'unread'), true);
    assert.equal(isListFilterLocked('starred', 'unread'), false);
    assert.equal(hasClearableListFilters(unreadView, 'unread'), false);
    assert.equal(
      hasClearableListFilters(toggleListFilter(unreadView, 'hasAttachments'), 'unread'),
      true
    );
    assert.equal(isListFilterLocked('starred', 'starred'), true);
    assert.equal(effectiveListFilters(EMPTY_LIST_FILTERS, 'inbox').unread, false);
  });

  it('搜索态是全局检索：不叠加未读/星标视图锁定芯片，且用户显式筛选可清除', () => {
    // 在「未读邮件」视图搜索历史已读邮件时，不能被锁定的 unread 芯片静默筛空。
    assert.equal(resolveListFilters(EMPTY_LIST_FILTERS, 'unread', false).unread, true);
    assert.equal(resolveListFilters(EMPTY_LIST_FILTERS, 'unread', true).unread, false);
    assert.equal(resolveListFilters(EMPTY_LIST_FILTERS, 'starred', true).starred, false);

    // 搜索态不锁定视图维度，用户显式开启的芯片保留且可一键清除。
    assert.equal(isListFilterLocked('unread', ''), false);
    const explicit = resolveListFilters(
      { unread: true, hasAttachments: false, starred: false },
      'starred',
      true
    );
    assert.equal(explicit.unread, true);
    assert.equal(explicit.starred, false);
    assert.equal(hasClearableListFilters(explicit, ''), true);
  });
});

describe('groupMessagesByThread', () => {
  it('按 conversationGuid 归一化合并 EWS/EAS 双通道会话', () => {
    const groups = groupMessagesByThread([
      msg({
        id: 'eas-latest',
        conversationGuid: GUID_HEX.toUpperCase(),
        receivedAt: 3000,
        subject: 'Re: 季度复盘',
      }),
      msg({
        id: 'ews-older',
        conversationId: GUID_BASE64,
        receivedAt: 2000,
        subject: 'Re: 季度复盘',
      }),
      msg({ id: 'single', receivedAt: 1000 }),
    ]);
    assert.equal(groups.length, 2);
    assert.equal(groups[0].memberCount, 2);
    assert.equal(groups[0].latest.id, 'eas-latest');
    assert.deepEqual(groups[0].messageIds, ['eas-latest', 'ews-older']);
    assert.deepEqual(groups[1].messageIds, ['single']);
  });

  it('无 GUID 时回退 conversationId（Graph / imap:<root>）', () => {
    const groups = groupMessagesByThread([
      msg({ id: 'root-1', conversationId: 'imap:root-topic', receivedAt: 2000 }),
      msg({ id: 'root-2', conversationId: 'imap:root-topic', receivedAt: 1000 }),
      msg({ id: 'graph-1', conversationId: 'graph-thread-id', receivedAt: 1500 }),
      msg({ id: 'graph-2', conversationId: 'graph-thread-id', receivedAt: 900 }),
      msg({ id: 'graph-other', conversationId: 'graph-thread-other', receivedAt: 800 }),
    ]);
    const byKey = new Map(groups.map((group) => [group.latest.id, group]));
    assert.deepEqual(byKey.get('root-1')?.messageIds, ['root-1', 'root-2']);
    assert.deepEqual(byKey.get('graph-1')?.messageIds, ['graph-1', 'graph-2']);
    assert.deepEqual(byKey.get('graph-other')?.messageIds, ['graph-other']);
  });

  it('无会话标识时不按主题误合并，同名「周报」保持独立行', () => {
    const groups = groupMessagesByThread([
      msg({ id: 'weekly-a', receivedAt: 2000 }),
      msg({ id: 'weekly-b', receivedAt: 1000 }),
    ]);
    assert.equal(groups.length, 2);
    assert.deepEqual(
      groups.map((group) => group.messageIds),
      [['weekly-a'], ['weekly-b']]
    );
  });

  it('跨账号隔离：相同 conversationId 不同账号绝不合并', () => {
    const groups = groupMessagesByThread([
      msg({ id: 'a-1', accountId: 'acc-a', conversationId: 'shared-root', receivedAt: 2000 }),
      msg({ id: 'b-1', accountId: 'acc-b', conversationId: 'shared-root', receivedAt: 1900 }),
      msg({ id: 'a-2', accountId: 'acc-a', conversationId: 'shared-root', receivedAt: 1000 }),
    ]);
    assert.equal(groups.length, 2);
    const accountA = groups.find((group) => group.latest.accountId === 'acc-a');
    const accountB = groups.find((group) => group.latest.accountId === 'acc-b');
    assert.deepEqual(accountA?.messageIds, ['a-1', 'a-2']);
    assert.deepEqual(accountB?.messageIds, ['b-1']);
  });

  it('组内按最新时间降序并汇总未读 / 附件 / 星标状态', () => {
    const messages = [
      msg({
        id: 'thread-old',
        conversationGuid: GUID_HEX,
        receivedAt: 1000,
        isRead: false,
        hasAttachments: true,
        localStarred: true,
      }),
      msg({
        id: 'thread-new',
        conversationGuid: GUID_HEX,
        receivedAt: 5000,
        isRead: true,
      }),
      msg({ id: 'other', conversationGuid: 'ffffffffffffffffffffffffffffffff', receivedAt: 3000 }),
    ];
    const groups = groupMessagesByThread(messages);
    assert.equal(groups.length, 2);
    assert.equal(groups[0].latest.id, 'thread-new');
    assert.equal(groups[0].memberCount, 2);
    assert.equal(groups[0].hasUnread, true);
    assert.equal(groups[0].hasAttachments, true);
    assert.equal(groups[0].hasStarred, true);
    assert.equal(groups[1].latest.id, 'other');
    assert.equal(groups[1].hasUnread, false);
    assert.equal(findThreadGroupForMessage(groups, 'thread-old')?.key, groups[0].key);
    assert.equal(findThreadGroupForMessage(groups, 'missing'), null);
  });
});

describe('flattenVisibleMessageIds 与屏幕可见行', () => {
  const messages = [
    msg({ id: 't1-old', conversationGuid: GUID_HEX, receivedAt: 1000 }),
    msg({ id: 't1-new', conversationGuid: GUID_HEX, receivedAt: 3000 }),
    msg({ id: 'solo', conversationId: 'imap:solo', receivedAt: 2000 }),
  ];
  const groups = groupMessagesByThread(messages);

  it('折叠态只显示各会话最新一封，展开态显示全部成员', () => {
    assert.deepEqual(flattenVisibleMessageIds(groups, []), ['t1-new', 'solo']);
    assert.deepEqual(flattenVisibleMessageIds(groups, [groups[0].key]), [
      't1-new',
      't1-old',
      'solo',
    ]);
    const rows = flattenVisibleThreadRows(groups, [groups[0].key]);
    assert.equal(rows[0].isRepresentative, true);
    assert.equal(rows[0].collapsed, false);
    assert.equal(rows[1].indented, true);
    assert.equal(rows[1].isRepresentative, false);
    assert.equal(rows[2].message.id, 'solo');
  });

  it('J/K 游标按可见行移动，折叠组隐藏成员不会落入导航', () => {
    const collapsed = flattenVisibleMessageIds(groups, []);
    assert.equal(collapsed.indexOf('t1-old'), -1);
    assert.equal(collapsed[collapsed.indexOf('t1-new') + 1], 'solo');

    const expandedRows = flattenVisibleThreadRows(groups, [groups[0].key]);
    assert.equal(visibleRowIndexForMessage(expandedRows, 't1-old'), 1);
    assert.equal(visibleRowIndexForMessage(expandedRows, 'solo'), 2);
    assert.equal(visibleRowIndexForMessage(expandedRows, 'missing'), -1);

    // 从详情页脉络条选中折叠组里较旧一封时，游标仍落在代表行，J/K 继续按屏幕行移动。
    const collapsedRows = flattenVisibleThreadRows(groups, []);
    assert.equal(visibleRowIndexForMessage(collapsedRows, 't1-old'), 0);
    assert.equal(visibleRowIndexForMessage(collapsedRows, null), -1);
  });
});

describe('折叠会话组的批量选择语义', () => {
  const messages = [
    msg({ id: 't1-new', conversationGuid: GUID_HEX, receivedAt: 4000 }),
    msg({ id: 't1-mid', conversationGuid: GUID_HEX, receivedAt: 2500 }),
    msg({ id: 't1-old', conversationGuid: GUID_HEX, receivedAt: 1000 }),
    msg({ id: 's1', conversationId: 'imap:solo', receivedAt: 3000 }),
  ];
  const groups = groupMessagesByThread(messages);
  const collapsedRows = flattenVisibleThreadRows(groups, []);
  const expandedRows = flattenVisibleThreadRows(groups, [groups[0].key]);
  const repRow = collapsedRows.find((row) => row.message.id === 't1-new')!;

  it('⌘/Ctrl 点击折叠代表行选择/取消整组，部分已选时补齐整组', () => {
    assert.deepEqual(threadRowMessageIds(repRow).sort(), ['t1-mid', 't1-new', 't1-old']);
    assert.deepEqual(toggleThreadRowSelection([], repRow).sort(), ['t1-mid', 't1-new', 't1-old']);
    assert.deepEqual(
      toggleThreadRowSelection(['t1-old'], repRow).sort(),
      ['t1-mid', 't1-new', 't1-old']
    );
    assert.deepEqual(toggleThreadRowSelection(['t1-new', 't1-mid', 't1-old'], repRow), []);
  });

  it('单独行与展开成员行只切换自身', () => {
    const soloRow = collapsedRows.find((row) => row.message.id === 's1')!;
    assert.deepEqual(threadRowMessageIds(soloRow), ['s1']);
    assert.deepEqual(toggleThreadRowSelection([], soloRow), ['s1']);
    const memberRow = expandedRows.find((row) => row.message.id === 't1-mid')!;
    assert.deepEqual(threadRowMessageIds(memberRow), ['t1-mid']);
    assert.deepEqual(toggleThreadRowSelection([], memberRow), ['t1-mid']);
  });

  it('Shift 区间连选会展开区间内折叠组的全部成员，且不波及区间外会话', () => {
    assert.deepEqual(
      selectThreadRowRange([], collapsedRows, 't1-new', 's1')?.sort(),
      ['s1', 't1-mid', 't1-new', 't1-old']
    );
    assert.deepEqual(
      selectThreadRowRange([], collapsedRows, 's1', 't1-new')?.sort(),
      ['s1', 't1-mid', 't1-new', 't1-old']
    );
    assert.deepEqual(selectThreadRowRange([], collapsedRows, 's1', 's1'), ['s1']);
  });

  it('Shift 区间在展开态按屏幕可见行计入，不回卷隐藏成员', () => {
    // 展开后行序：t1-new、t1-mid、t1-old、s1
    assert.deepEqual(
      selectThreadRowRange([], expandedRows, 't1-mid', 't1-old'),
      ['t1-mid', 't1-old']
    );
    assert.deepEqual(
      selectThreadRowRange(['external'], expandedRows, 't1-old', 's1')?.sort(),
      ['external', 's1', 't1-old']
    );
    assert.equal(selectThreadRowRange([], collapsedRows, 'missing', 's1'), null);
  });
});
