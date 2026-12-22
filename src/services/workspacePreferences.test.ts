import assert from 'node:assert/strict';
import { describe, it } from 'node:test';
import {
  DEFAULT_THREAD_GROUPING,
  mergeThreadGroupingPreference,
  parseThreadGroupingPreference,
} from './workspacePreferences.ts';

describe('threadGrouping 持久化编解码', () => {
  it('缺失、损坏或旧快照默认关闭会话聚合', () => {
    assert.equal(DEFAULT_THREAD_GROUPING, false);
    assert.equal(parseThreadGroupingPreference(null), false);
    assert.equal(parseThreadGroupingPreference(''), false);
    assert.equal(parseThreadGroupingPreference('not-json'), false);
    assert.equal(parseThreadGroupingPreference('[]'), false);
    assert.equal(parseThreadGroupingPreference('{"activeView":"inbox"}'), false);
    assert.equal(parseThreadGroupingPreference('{"threadGrouping":"true"}'), false);
  });

  it('读取已持久化的开关值', () => {
    assert.equal(parseThreadGroupingPreference('{"threadGrouping":true}'), true);
    assert.equal(parseThreadGroupingPreference('{"threadGrouping":false}'), false);
  });

  it('写入时保留同一 JSON 文档里的其他字段并可往返读取', () => {
    const merged = mergeThreadGroupingPreference(
      JSON.stringify({ version: 1, activeView: 'inbox', threadGrouping: false }),
      true
    );
    const parsed = JSON.parse(merged) as Record<string, unknown>;
    assert.equal(parsed.version, 1);
    assert.equal(parsed.activeView, 'inbox');
    assert.equal(parsed.threadGrouping, true);
    assert.equal(parseThreadGroupingPreference(merged), true);

    const disabled = mergeThreadGroupingPreference(merged, false);
    assert.equal(parseThreadGroupingPreference(disabled), false);
  });

  it('旧快照损坏时写入干净文档，不抛出异常', () => {
    const merged = mergeThreadGroupingPreference('{broken', true);
    assert.equal(parseThreadGroupingPreference(merged), true);
    assert.deepEqual(JSON.parse(merged), { threadGrouping: true });
  });
});
