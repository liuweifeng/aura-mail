import assert from 'node:assert/strict';
import { describe, it } from 'node:test';
import { consumeEscapeKey, shouldHandleGlobalEscape } from './escapeKey.ts';

interface FakeKeyEvent {
  key: string;
  defaultPrevented: boolean;
  isComposing?: boolean;
  calls: { preventDefault: number; stopPropagation: number; stopImmediatePropagation: number };
  preventDefault(): void;
  stopPropagation(): void;
  stopImmediatePropagation(): void;
}

function makeKeyEvent(key = 'Escape', defaultPrevented = false, isComposing = false): FakeKeyEvent {
  const event: FakeKeyEvent = {
    key,
    defaultPrevented,
    isComposing,
    calls: { preventDefault: 0, stopPropagation: 0, stopImmediatePropagation: 0 },
    preventDefault() {
      event.calls.preventDefault += 1;
      event.defaultPrevented = true;
    },
    stopPropagation() {
      event.calls.stopPropagation += 1;
    },
    stopImmediatePropagation() {
      event.calls.stopImmediatePropagation += 1;
    },
  };
  return event;
}

describe('consumeEscapeKey', () => {
  it('消费 Escape 时阻止默认行为与继续传播', () => {
    const event = makeKeyEvent();
    assert.equal(consumeEscapeKey(event), true);
    assert.equal(event.defaultPrevented, true);
    assert.deepEqual(event.calls, {
      preventDefault: 1,
      stopPropagation: 1,
      stopImmediatePropagation: 1,
    });
  });

  it('不消费非 Escape 按键', () => {
    const event = makeKeyEvent('Enter');
    assert.equal(consumeEscapeKey(event), false);
    assert.deepEqual(event.calls, {
      preventDefault: 0,
      stopPropagation: 0,
      stopImmediatePropagation: 0,
    });
  });

  it('已被消费的 Escape 不重复处理', () => {
    const event = makeKeyEvent('Escape', true);
    assert.equal(consumeEscapeKey(event), false);
    assert.deepEqual(event.calls, {
      preventDefault: 0,
      stopPropagation: 0,
      stopImmediatePropagation: 0,
    });
  });

  it('中文输入法组合态下的 Escape 不消费', () => {
    const event = makeKeyEvent('Escape', false, true);
    assert.equal(consumeEscapeKey(event), false);
    assert.deepEqual(event.calls, {
      preventDefault: 0,
      stopPropagation: 0,
      stopImmediatePropagation: 0,
    });
  });
});

describe('shouldHandleGlobalEscape', () => {
  it('回归：防呆确认浮层消费 Esc 后，App 全局监听不再关闭撰写窗口', () => {
    const event = makeKeyEvent();
    assert.equal(consumeEscapeKey(event), true);
    assert.equal(shouldHandleGlobalEscape(event), false);
  });

  it('未经上层消费的 Escape 仍交给 App 全局处理', () => {
    const event = makeKeyEvent();
    assert.equal(shouldHandleGlobalEscape(event), true);
  });

  it('非 Escape 按键不进入全局 Esc 处理', () => {
    assert.equal(shouldHandleGlobalEscape({ key: 'a', defaultPrevented: false }), false);
  });
});
