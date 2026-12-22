import assert from 'node:assert/strict';
import test from 'node:test';
import type { MessageSummary, ThreadAISummary, ThreadSummaryItem } from './mailClient.ts';
import {
  findThreadReferenceMessage,
  shouldEnableThreadSummary,
  threadReferenceLabel,
  threadSummaryButtonLabel,
  threadSummaryCoverageText,
  threadSummaryDraftSeed,
  threadSummaryHrNotice,
  threadSummaryRefreshLabel,
  threadSummaryScopeId,
  threadSummaryScopeKey,
  threadSummarySections,
  threadSummaryStaleNotice,
  threadSummaryThreadId,
} from './threadSummary.ts';

function message(overrides: Partial<MessageSummary> = {}): MessageSummary {
  return {
    id: 'm-1',
    accountId: 'acc-1',
    folderId: 'fld-inbox',
    remoteId: 'r-1',
    subject: '主题',
    senderName: '张明',
    senderEmail: 'zhang@example.com',
    receivedAt: new Date(2026, 11, 20, 10, 0, 0).getTime(),
    bodyPreview: '',
    isRead: false,
    hasAttachments: false,
    localStarred: false,
    localArchived: false,
    bodyCached: false,
    ...overrides,
  } as unknown as MessageSummary;
}

function summary(overrides: Partial<ThreadAISummary> = {}): ThreadAISummary {
  return {
    accountId: 'acc-1',
    threadKey: 'thread-1',
    fingerprint: 'fp-1',
    overview: '整体态势',
    evolution: [],
    decisions: [],
    disagreements: [],
    blockers: [],
    myActions: [],
    messageCount: 3,
    cachedBodyCount: 2,
    truncatedCount: 0,
    filteredHrCount: 0,
    modelName: 'deepseek-chat',
    generatedAt: 1_700_000_000_000,
    stale: false,
    ...overrides,
  };
}

test('单封邮件不展示入口，多封往来才启用会话梳理', () => {
  assert.equal(shouldEnableThreadSummary(undefined), false);
  assert.equal(shouldEnableThreadSummary([]), false);
  assert.equal(shouldEnableThreadSummary([message()]), false);
  assert.equal(shouldEnableThreadSummary([message(), message({ id: 'm-2' })]), true);
});

test('会话缓存键优先 conversationGuid，缺失时回落 conversationId', () => {
  assert.equal(
    threadSummaryThreadId({ conversationGuid: 'guid-1', conversationId: 'cid-1' }),
    'guid-1'
  );
  assert.equal(
    threadSummaryThreadId({ conversationGuid: '  ', conversationId: ' cid-1 ' }),
    'cid-1'
  );
  assert.equal(threadSummaryThreadId(null), '');
});

test('同会话混杂有/无 conversationGuid 时按首个非空 guid 归一化，避免切换引用邮件时面板收起', () => {
  const mixed = [
    message({ id: 'm-1', conversationGuid: '', conversationId: 'cid-1' }),
    message({ id: 'm-2', conversationGuid: 'guid-shared', conversationId: 'cid-1' }),
  ];
  assert.equal(threadSummaryScopeId(mixed, mixed[0]), 'guid-shared');
  assert.equal(threadSummaryScopeId([...mixed].reverse(), mixed[0]), 'guid-shared');
  assert.equal(
    threadSummaryScopeId([message({ conversationGuid: '', conversationId: 'cid-only' })], null),
    'cid-only'
  );
  assert.equal(
    threadSummaryScopeId([], { conversationGuid: 'guid-fallback', conversationId: 'cid-1' }),
    'guid-fallback'
  );
  assert.equal(threadSummaryScopeId([], { conversationId: 'cid-1' }), 'cid-1');
});

test('会话作用域键：单封为空、同会话切换引用邮件保持稳定、取消后重新打开可重建一致键', () => {
  const single = [message({ id: 'm-1', conversationGuid: 'guid-single', conversationId: 'cid-1' })];
  assert.equal(threadSummaryScopeKey('acc-1', single, single[0]), '');
  assert.equal(threadSummaryScopeKey('', single, single[0]), '');
  assert.equal(threadSummaryScopeKey('acc-1', undefined, single[0]), '');

  const mixed = [
    message({ id: 'm-1', conversationGuid: '', conversationId: 'cid-1' }),
    message({ id: 'm-2', conversationGuid: 'guid-shared', conversationId: 'cid-1' }),
  ];
  const keyFromFirst = threadSummaryScopeKey('acc-1', mixed, mixed[0]);
  const keyFromSecond = threadSummaryScopeKey('acc-1', [...mixed].reverse(), mixed[1]);
  assert.equal(keyFromFirst, 'acc-1:guid-shared');
  assert.equal(keyFromSecond, keyFromFirst);
  // 取消选中清理后重新打开同一会话，仍得到一致键（App 侧据此重新读取缓存并刷新 stale）
  assert.equal(threadSummaryScopeKey('acc-1', mixed, mixed[0]), keyFromFirst);
});

test('按钮文案覆盖未缓存、已有缓存与展开态，陈旧时明确提示更新', () => {
  assert.equal(threadSummaryButtonLabel(null, false), '梳理脉络');
  assert.equal(threadSummaryButtonLabel(summary(), false), '查看脉络');
  assert.equal(threadSummaryButtonLabel(summary(), true), '收起脉络');
  assert.equal(threadSummaryRefreshLabel(null, false), '梳理脉络');
  assert.equal(threadSummaryRefreshLabel(null, true), '正在梳理…');
  assert.equal(threadSummaryRefreshLabel(summary(), false), '重新梳理');
  assert.equal(threadSummaryRefreshLabel(summary({ stale: true }), false), '更新脉络');
  assert.equal(threadSummaryRefreshLabel(summary({ stale: true }), true), '正在梳理…');
});

test('五大区块按固定顺序展示并自动隐藏空区块', () => {
  const sections = threadSummarySections(
    summary({
      evolution: [{ timeLabel: '12/20', text: '项目启动', messageId: 'm-1' }],
      decisions: [{ text: '确认预算', messageId: 'm-2' }],
      disagreements: [{ text: '  ' }],
      blockers: [{ text: '等待评审结论', messageId: 'm-3' }],
      myActions: [{ text: '回复确认排期', messageId: 'm-1', draftHint: '同意排期' }],
    })
  );
  assert.deepEqual(
    sections.map((s) => s.key),
    ['evolution', 'decisions', 'blockers', 'myActions']
  );
  assert.deepEqual(
    sections.map((s) => s.title),
    ['背景演进', '已拍板共识', '当前卡点', '需要我做的事']
  );
  assert.equal(sections[0].items[0].timeLabel, '12/20');
  assert.deepEqual(threadSummarySections(null), []);
});

test('覆盖度与隐私提示诚实展示缓存比例、截断与敏感人事跳过数量', () => {
  assert.equal(threadSummaryCoverageText(null), '');
  assert.equal(
    threadSummaryCoverageText(summary({ messageCount: 5, cachedBodyCount: 3 })),
    '基于 3/5 封已缓存正文'
  );
  assert.equal(
    threadSummaryCoverageText(
      summary({ messageCount: 25, cachedBodyCount: 19, truncatedCount: 5 })
    ),
    '基于 19/25 封已缓存正文 · 已截断 5 封更早往来'
  );
  assert.equal(threadSummaryHrNotice(0), '');
  assert.equal(threadSummaryHrNotice(undefined), '');
  assert.equal(
    threadSummaryHrNotice(2),
    '为保护隐私，已跳过 2 封敏感人事往来，仅限本机/内网模型时可完整分析'
  );
  assert.equal(threadSummaryStaleNotice(false), '');
  assert.equal(threadSummaryStaleNotice(true), '会话有新往来，点击更新');
});

test('引用标签仅对真实会话邮件可点击，无效 ID 不展示悬空入口', () => {
  const messages = [
    message({ id: 'm-1', senderName: '张明' }),
    message({
      id: 'm-2',
      senderName: '',
      senderEmail: 'li@example.com',
      receivedAt: new Date(2026, 11, 21, 9, 0, 0).getTime(),
    }),
  ];
  assert.equal(findThreadReferenceMessage(messages, 'm-1')?.id, 'm-1');
  assert.equal(findThreadReferenceMessage(messages, 'ghost-id'), null);
  assert.equal(findThreadReferenceMessage(messages, ''), null);
  assert.equal(threadReferenceLabel(messages, 'm-1'), '来自 张明 · 12/20');
  assert.equal(threadReferenceLabel(messages, 'm-2'), '来自 li@example.com · 12/21');
  assert.equal(threadReferenceLabel(messages, 'ghost-id'), '');

  // 过长发件名截断，避免破坏微标签布局
  const longName = message({ id: 'm-long', senderName: '非常非常非常非常非常长的发件人名称' });
  assert.equal(
    threadReferenceLabel([longName], 'm-long'),
    `来自 ${longName.senderName.slice(0, 12)}… · 12/20`
  );
});

test('起草回复只生成草稿预填文案，缺失 draftHint 时回退行动文本', () => {
  const withHint: ThreadSummaryItem = {
    text: '确认上线窗口',
    messageId: 'm-1',
    draftHint: '确认周五 18:00 上线',
  };
  assert.equal(threadSummaryDraftSeed(withHint), '确认周五 18:00 上线');
  assert.equal(threadSummaryDraftSeed({ text: '确认上线窗口' }), '关于：确认上线窗口');
  assert.equal(threadSummaryDraftSeed({ text: '  ' }), '');
});
