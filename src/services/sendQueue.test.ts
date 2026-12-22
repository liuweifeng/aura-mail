import assert from 'node:assert/strict';
import { describe, it } from 'node:test';
import {
  applyPendingSendList,
  applySendQueueEvent,
  buildRestoredComposeFromCancel,
  composeModeFromQueueKind,
  createRecoveryFromPendingView,
  createSendIdempotencyKey,
  DEFAULT_UNDO_SEND_SECONDS,
  dismissSendQueueFailure,
  EMPTY_SEND_QUEUE_UI_STATE,
  formatSendFailureHint,
  formatSendQueueCountdown,
  formatSendQueueSubject,
  normalizeUndoSendSeconds,
  remainingSendSeconds,
  SEND_QUEUE_FAILURE_MAX,
  shouldRotateSendIdempotencyKey,
  SEND_QUEUE_TOAST_MAX_ACTIVE,
  sendQueueProgressPercent,
  UNDO_SEND_SECONDS_OPTIONS,
  visibleSendQueueItems,
  withoutSendQueueItem,
} from './sendQueue.ts';
import type { PendingSendViewLike, SendQueueUpdatedLike } from './sendQueue.ts';

function queueView(overrides: Partial<PendingSendViewLike> = {}): PendingSendViewLike {
  return {
    id: 'send-1',
    idempotencyKey: 'key-1',
    kind: 'send',
    accountId: 'acc-1',
    draftId: 'draft-1',
    subject: '季度评审材料',
    toSummary: ['bob@example.test'],
    sendAtMs: 10800,
    createdAtMs: 10000,
    state: 'queued',
    ...overrides,
  };
}

function eventPayload(
  item: PendingSendViewLike | undefined,
  items: PendingSendViewLike[]
): SendQueueUpdatedLike {
  return { item, items, activeCount: items.length, timestamp: 10500 };
}

describe('撤销发送设置规范化', () => {
  it('允许 0/5/8/10，异常值统一回落默认 8 秒', () => {
    assert.deepEqual([...UNDO_SEND_SECONDS_OPTIONS], [0, 5, 8, 10]);
    assert.equal(DEFAULT_UNDO_SEND_SECONDS, 8);
    for (const value of UNDO_SEND_SECONDS_OPTIONS) {
      assert.equal(normalizeUndoSendSeconds(value), value);
      assert.equal(normalizeUndoSendSeconds(String(value)), value);
    }
    for (const bad of [1, 3, 7, 30, -5, '', 'abc', null, undefined, NaN]) {
      assert.equal(normalizeUndoSendSeconds(bad), 8, `非法值 ${String(bad)} 应回落 8 秒`);
    }
  });
});

describe('倒计时与进度', () => {
  it('剩余秒数向上取整且不为负', () => {
    assert.equal(remainingSendSeconds(10800, 10000), 1);
    assert.equal(remainingSendSeconds(18000, 10000), 8);
    assert.equal(remainingSendSeconds(10001, 10000), 1);
    assert.equal(remainingSendSeconds(10000, 10000), 0);
    assert.equal(remainingSendSeconds(9000, 10000), 0);
  });

  it('倒计时文案在到期后显示即将发送', () => {
    assert.equal(formatSendQueueCountdown(18000, 10000), '8s');
    assert.equal(formatSendQueueCountdown(10001, 10000), '1s');
    assert.equal(formatSendQueueCountdown(10000, 10000), '即将发送');
    assert.equal(formatSendQueueCountdown(Number.NaN, 10000), '即将发送');
  });

  it('线性进度在 0%~100% 之间钳制，关闭延迟视为 100%', () => {
    assert.equal(sendQueueProgressPercent(18000, 10000, 10000), 0);
    assert.equal(sendQueueProgressPercent(18000, 10000, 14000), 50);
    assert.equal(sendQueueProgressPercent(18000, 10000, 18000), 100);
    assert.equal(sendQueueProgressPercent(18000, 10000, 25000), 100);
    assert.equal(sendQueueProgressPercent(10000, 10000, 10000), 100);
    assert.equal(sendQueueProgressPercent(9000, 10000, 10000), 100);
  });
});

describe('状态文案与幂等键', () => {
  it('空主题回退为（无主题），失败提示明确提醒避免重复发送', () => {
    assert.equal(formatSendQueueSubject(''), '（无主题）');
    assert.equal(formatSendQueueSubject('  周报  '), '周报');
    assert.match(formatSendFailureHint('SMTP 连接中断，发送结果未知'), /结果未知/);
    assert.match(formatSendFailureHint('SMTP 连接中断，发送结果未知'), /草稿已保留/);
    assert.match(formatSendFailureHint('SMTP 连接中断，发送结果未知'), /避免重复发送/);
    assert.match(formatSendFailureHint(''), /发送结果未知/);
    assert.match(formatSendFailureHint(''), /避免重复发送/);
  });

  it('确定性拒绝后允许轮换幂等键，但「请勿重复发送」必须保留原键', () => {
    assert.equal(shouldRotateSendIdempotencyKey('该账号当前已暂停使用，请在设置中恢复后再发送'), true);
    assert.equal(shouldRotateSendIdempotencyKey('保存待发草稿失败：database busy'), true);
    assert.equal(shouldRotateSendIdempotencyKey('该发送请求已提交，请勿重复发送'), false);
    assert.equal(shouldRotateSendIdempotencyKey(''), false);
    assert.equal(shouldRotateSendIdempotencyKey(undefined), false);
  });

  it('每次生成不同的幂等键', () => {
    const keys = new Set<string>();
    for (let i = 0; i < 20; i++) {
      const key = createSendIdempotencyKey();
      assert.ok(key.length >= 16, `幂等键过短：${key}`);
      keys.add(key);
    }
    assert.equal(keys.size, 20);
  });
});

describe('applySendQueueEvent 队列事件状态归并', () => {
  it('入队事件去重并按创建时间排序，重复推送不产生重复条目', () => {
    const first = queueView({ id: 'send-b', createdAtMs: 2000, sendAtMs: 10000 });
    const second = queueView({ id: 'send-a', createdAtMs: 1000, sendAtMs: 9000 });
    let state = applySendQueueEvent(EMPTY_SEND_QUEUE_UI_STATE, eventPayload(first, [first]));
    state = applySendQueueEvent(state, eventPayload(second, [second, first]));
    state = applySendQueueEvent(state, eventPayload({ ...first }, [second, first, first]));
    assert.deepEqual(
      state.active.map((item) => item.id),
      ['send-a', 'send-b']
    );
    assert.equal(state.failures.length, 0);
  });

  it('派发中事件更新状态并保留在活跃队列', () => {
    const queued = queueView();
    let state = applySendQueueEvent(EMPTY_SEND_QUEUE_UI_STATE, eventPayload(queued, [queued]));
    const dispatching = { ...queued, state: 'dispatching' as const, dispatchedAtMs: 10400 };
    state = applySendQueueEvent(state, eventPayload(dispatching, [dispatching]));
    assert.equal(state.active.length, 1);
    assert.equal(state.active[0].state, 'dispatching');
    assert.equal(state.failures.length, 0);
  });

  it('发送成功事件移除活跃条目且不产生失败警示', () => {
    const queued = queueView();
    let state = applySendQueueEvent(EMPTY_SEND_QUEUE_UI_STATE, eventPayload(queued, [queued]));
    state = applySendQueueEvent(state, eventPayload({ ...queued, state: 'sent' }, []));
    assert.equal(state.active.length, 0);
    assert.equal(state.failures.length, 0);
  });

  it('发送失败事件转为可关闭警示条并去重，保留草稿与错误原因', () => {
    const queued = queueView();
    let state = applySendQueueEvent(EMPTY_SEND_QUEUE_UI_STATE, eventPayload(queued, [queued]));
    const failed = { ...queued, state: 'failed' as const, error: 'SMTP 连接中断，发送结果未知' };
    state = applySendQueueEvent(state, eventPayload(failed, []));
    state = applySendQueueEvent(state, eventPayload(failed, []));
    assert.equal(state.active.length, 0);
    assert.equal(state.failures.length, 1);
    assert.equal(state.failures[0].queueId, queued.id);
    assert.equal(state.failures[0].draftId, queued.draftId);
    assert.match(state.failures[0].error, /结果未知/);
    assert.match(state.failures[0].error, /草稿已保留/);
  });

  it('失败警示最多保留固定条数并可按队列 ID 关闭', () => {
    let state = EMPTY_SEND_QUEUE_UI_STATE;
    for (let i = 0; i < SEND_QUEUE_FAILURE_MAX + 2; i++) {
      const item = queueView({ id: `fail-${i}` });
      state = applySendQueueEvent(
        state,
        eventPayload({ ...item, state: 'failed', error: `错误 ${i}` }, [])
      );
    }
    assert.equal(state.failures.length, SEND_QUEUE_FAILURE_MAX);
    assert.equal(state.failures[0].queueId, `fail-${SEND_QUEUE_FAILURE_MAX + 1}`);
    state = dismissSendQueueFailure(state, state.failures[0].queueId);
    assert.equal(state.failures.length, SEND_QUEUE_FAILURE_MAX - 1);
  });

  it('撤销事件移除活跃条目并同步清理同 ID 失败警示', () => {
    const queued = queueView();
    let state = applySendQueueEvent(EMPTY_SEND_QUEUE_UI_STATE, eventPayload(queued, [queued]));
    state = applySendQueueEvent(state, eventPayload({ ...queued, state: 'failed', error: 'x' }, []));
    state = applySendQueueEvent(state, eventPayload({ ...queued, state: 'canceled' }, []));
    assert.equal(state.active.length, 0);
    assert.equal(state.failures.length, 0);
  });

  it('事件 items 列表可纠正本地残留条目', () => {
    const a = queueView({ id: 'a' });
    const b = queueView({ id: 'b', createdAtMs: 2000, sendAtMs: 10000 });
    let state = applyPendingSendList(EMPTY_SEND_QUEUE_UI_STATE, [a, b]);
    assert.equal(state.active.length, 2);
    state = applySendQueueEvent(state, eventPayload(undefined, [b]));
    assert.deepEqual(
      state.active.map((item) => item.id),
      ['b']
    );
  });

  it('withoutSendQueueItem 用于撤销后的即时乐观移除', () => {
    const a = queueView({ id: 'a' });
    const b = queueView({ id: 'b', createdAtMs: 2000, sendAtMs: 10000 });
    const state = { active: [a, b], failures: [] };
    const next = withoutSendQueueItem(state, 'a');
    assert.deepEqual(
      next.active.map((item) => item.id),
      ['b']
    );
  });

  it('Toast 最多展示 3 条并返回隐藏条数', () => {
    const items = [1, 2, 3, 4, 5].map((n) =>
      queueView({ id: `s-${n}`, createdAtMs: n * 100, sendAtMs: n * 100 + 5000 })
    );
    const { visible, hiddenCount } = visibleSendQueueItems(items);
    assert.equal(visible.length, SEND_QUEUE_TOAST_MAX_ACTIVE);
    assert.equal(hiddenCount, 2);
  });
});

describe('撤销恢复撰写窗口快照', () => {
  const cancelResult = {
    cancelled: true,
    queueId: 'send-1',
    draftId: 'draft-1',
    draft: {
      id: 'draft-1',
      accountId: 'acc-1',
      replyToMessageId: 'msg-1',
      to: 'bob@example.test',
      cc: 'carol@example.test',
      bcc: '',
      subject: 'Re: 项目排期确认',
      body: '原始编辑区正文',
      remoteId: 'remote-draft-1',
      syncedToServer: false,
      updatedAt: 123456,
      attachments: [],
    },
    snapshot: {
      kind: 'reply-all',
      accountId: 'acc-1',
      draftId: 'draft-1',
      messageId: 'msg-1',
      replyAll: true,
      to: ['bob@example.test'],
      cc: ['carol@example.test'],
      subject: 'Re: 项目排期确认',
      body: '最终发送正文',
      importance: 'high',
      attachments: [
        { path: '/tmp/report.pdf', name: 'report.pdf', sizeBytes: 1024, contentType: 'application/pdf' },
      ],
      inlineAttachments: [
        { contentId: 'cid-1', path: '/tmp/image.png', name: 'image.png', contentType: 'image/png' },
      ],
    },
  };

  it('未撤销成功时返回 null', () => {
    assert.equal(buildRestoredComposeFromCancel({ ...cancelResult, cancelled: false }), null);
    assert.equal(buildRestoredComposeFromCancel(null), null);
  });

  it('优先使用后端草稿正文并合并前端恢复的附件与内联图预览', () => {
    const restored = buildRestoredComposeFromCancel(cancelResult, {
      mode: 'reply-all',
      replyToMessageId: 'msg-1',
      draft: { ...cancelResult.draft, body: '不应覆盖后端草稿' },
      attachments: [
        { path: '/tmp/report.pdf', name: 'report.pdf', sizeBytes: 1024, contentType: 'application/pdf' },
      ],
      inlineImages: [
        {
          contentId: 'cid-1',
          path: '/tmp/image.png',
          name: 'image.png',
          contentType: 'image/png',
          previewDataUrl: 'data:image/png;base64,AAAA',
        },
      ],
      highImportance: true,
      includeRichSignature: false,
      editorMode: 'split',
    });
    assert.ok(restored);
    assert.equal(restored?.mode, 'reply-all');
    assert.equal(restored?.draft.id, 'draft-1');
    assert.equal(restored?.draft.body, '原始编辑区正文');
    assert.equal(restored?.draft.to, 'bob@example.test');
    assert.equal(restored?.draft.cc, 'carol@example.test');
    assert.equal(restored?.draft.subject, 'Re: 项目排期确认');
    assert.equal(restored?.draft.remoteId, 'remote-draft-1');
    assert.equal(restored?.draft.updatedAt, 123456);
    assert.equal(restored?.attachments.length, 1);
    assert.equal(restored?.inlineImages.length, 1);
    assert.equal(restored?.inlineImages[0].previewDataUrl, 'data:image/png;base64,AAAA');
    assert.equal(restored?.highImportance, true);
    assert.equal(restored?.includeRichSignature, false);
    assert.equal(restored?.editorMode, 'split');
  });

  it('没有前端恢复快照时仍可从后端草稿与快照恢复附件元信息', () => {
    const restored = buildRestoredComposeFromCancel({
      ...cancelResult,
      draft: undefined,
    });
    assert.ok(restored);
    assert.equal(restored?.mode, 'reply-all');
    assert.equal(restored?.draft.subject, 'Re: 项目排期确认');
    assert.equal(restored?.draft.body, '最终发送正文');
    assert.equal(restored?.draft.to, 'bob@example.test');
    assert.equal(restored?.draft.cc, 'carol@example.test');
    assert.equal(restored?.attachments.length, 1);
    assert.equal(restored?.inlineImages.length, 1);
    assert.equal(restored?.inlineImages[0].contentId, 'cid-1');
    assert.equal(restored?.inlineImages[0].previewDataUrl, '');
    assert.equal(restored?.highImportance, true);
    assert.equal(restored?.includeRichSignature, true);
  });

  it('显式空正文时不得回落到带纯文本签名的发送快照正文', () => {
    const restored = buildRestoredComposeFromCancel({
      ...cancelResult,
      draft: { ...cancelResult.draft, body: '' },
      snapshot: {
        ...cancelResult.snapshot,
        body: '\n\n--\n示例用户\n示例公司',
      },
    }, {
      mode: 'forward',
      draft: { id: 'draft-1', body: '' },
    });
    assert.ok(restored);
    assert.equal(restored?.draft.body, '');
    assert.equal(restored?.mode, 'forward');
  });

  it('kind 到撰写模式映射覆盖 send/reply/reply-all/forward', () => {
    assert.equal(composeModeFromQueueKind('send'), 'compose');
    assert.equal(composeModeFromQueueKind('reply'), 'reply');
    assert.equal(composeModeFromQueueKind('reply-all'), 'reply-all');
    assert.equal(composeModeFromQueueKind('forward'), 'forward');
    assert.equal(composeModeFromQueueKind('unknown'), 'compose');
  });

  it('失败条目兜底恢复快照保留附件与内联图元信息', () => {
    const view = queueView({
      kind: 'forward',
      messageId: 'msg-9',
      attachments: [
        { path: '/tmp/a.pdf', name: 'a.pdf', sizeBytes: 10, contentType: 'application/pdf' },
      ],
      inlineAttachments: [
        { contentId: 'cid-2', path: '/tmp/b.png', name: 'b.png', contentType: 'image/png' },
      ],
    });
    const recovery = createRecoveryFromPendingView(view);
    assert.equal(recovery.mode, 'forward');
    assert.equal(recovery.replyToMessageId, 'msg-9');
    assert.equal(recovery.attachments?.length, 1);
    assert.equal(recovery.inlineImages?.length, 1);
    assert.equal(recovery.inlineImages?.[0].previewDataUrl, '');
    assert.equal(recovery.draft?.id, 'draft-1');
  });
});
