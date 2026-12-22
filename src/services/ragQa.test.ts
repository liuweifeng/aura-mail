import assert from 'node:assert/strict';
import { describe, it } from 'node:test';
import {
  collectRagOpenableMessageIds,
  describeRagResultNotice,
  describeRagSensitiveNotice,
  describeRagUnansweredHint,
  filterRagWarnings,
  findCitationByRef,
  formatRagCitationTime,
  formatRagConfidence,
  moveRagActiveIndex,
  normalizeCitationRef,
  resolveRagEnterAction,
  resolveRagResultKind,
  splitAnswerWithCitations,
  type RagCitationLike,
  type RagResultLike,
} from './ragQa.ts';

const citations: RagCitationLike[] = [
  { messageId: 'msg-1', ref: '#1', subject: '预算结论', quote: '本季度冻结' },
  { messageId: 'msg-2', ref: '2', subject: '报销流程', quote: '周五提交' },
];

describe('回答内引用标记解析', () => {
  it('规范化引用序号并兼容多种写法', () => {
    assert.equal(normalizeCitationRef('#1'), '#1');
    assert.equal(normalizeCitationRef('2'), '#2');
    assert.equal(normalizeCitationRef('[#12]'), '#12');
    assert.equal(normalizeCitationRef(3), '#3');
    assert.equal(normalizeCitationRef(''), null);
    assert.equal(normalizeCitationRef('#0'), null);
    assert.equal(normalizeCitationRef('abc'), null);
    assert.equal(findCitationByRef(citations, '[#1]')?.messageId, 'msg-1');
    assert.equal(findCitationByRef(citations, '#2')?.messageId, 'msg-2');
    assert.equal(findCitationByRef(citations, '#9'), null);
  });

  it('把 [#n] 标记拆成可点击引用段，未知标记保留为普通文本', () => {
    const segments = splitAnswerWithCitations('结论见 [#1]，流程见 [#2]，另见 [#9]。', citations);
    assert.deepEqual(segments, [
      { kind: 'text', text: '结论见 ' },
      { kind: 'cite', ref: '#1', label: '[#1]', messageId: 'msg-1' },
      { kind: 'text', text: '，流程见 ' },
      { kind: 'cite', ref: '#2', label: '[#2]', messageId: 'msg-2' },
      { kind: 'text', text: '，另见 ' },
      { kind: 'cite', ref: '#9', label: '[#9]', messageId: null },
      { kind: 'text', text: '。' },
    ]);
  });

  it('无引用或空回答时安全返回', () => {
    assert.deepEqual(splitAnswerWithCitations('', citations), []);
    assert.deepEqual(splitAnswerWithCitations('没有引用的回答', []), [
      { kind: 'text', text: '没有引用的回答' },
    ]);
  });
});

describe('结果态、隐私提示与降级/空态', () => {
  const result = (patch: Partial<RagResultLike>): RagResultLike => ({
    query: '报销',
    mode: 'answered',
    answer: '',
    citations: [],
    fallbackMatches: [],
    filteredSensitiveCount: 0,
    ...patch,
  });

  it('区分 answered / degraded / empty', () => {
    assert.equal(resolveRagResultKind(null), 'empty');
    assert.equal(resolveRagResultKind(result({ mode: 'answered' })), 'answered');
    assert.equal(resolveRagResultKind(result({ mode: 'degraded' })), 'degraded');
    assert.equal(resolveRagResultKind(result({ mode: 'empty' })), 'empty');
  });

  it('诚实描述敏感人事跳过数量并过滤重复警告', () => {
    assert.equal(describeRagSensitiveNotice(0), null);
    assert.equal(describeRagSensitiveNotice(2), '已按隐私保护跳过 2 封敏感人事邮件');
    const warnings = filterRagWarnings(
      ['已按隐私保护跳过 2 封敏感人事邮件', ' 未识别的搜索语法 ', '未识别的搜索语法'],
      2
    );
    assert.deepEqual(warnings, ['未识别的搜索语法']);
    assert.deepEqual(filterRagWarnings(['第一条'], 0), ['第一条']);
  });

  it('降级态展示中性原因，空态展示引导文案', () => {
    assert.equal(
      describeRagResultNotice(result({ mode: 'degraded', degradedReason: 'AI 助手暂时无法连接，请稍后重试' })),
      'AI 助手暂时无法连接，请稍后重试'
    );
    assert.equal(
      describeRagResultNotice(result({ mode: 'empty', answer: '未在本地缓存中找到相关邮件，可尝试补充关键词。' })),
      '未在本地缓存中找到相关邮件，可尝试补充关键词。'
    );
    assert.equal(describeRagResultNotice(result({ mode: 'answered' })), '');
    assert.equal(
      describeRagUnansweredHint(result({ mode: 'answered', unansweredHint: '  缺少 10 月数据  ' })),
      '缺少 10 月数据'
    );
    assert.equal(describeRagUnansweredHint(result({ mode: 'degraded', unansweredHint: 'x' })), '');
  });

  it('可打开来源优先使用引用，无引用或降级时回退本地命中并去重', () => {
    assert.deepEqual(
      collectRagOpenableMessageIds(
        result({
          citations: [
            { messageId: 'msg-1' },
            { messageId: 'msg-1' },
            { messageId: 'msg-2' },
          ],
          fallbackMatches: [{ messageId: 'msg-3' }],
        })
      ),
      ['msg-1', 'msg-2']
    );
    assert.deepEqual(
      collectRagOpenableMessageIds(
        result({ mode: 'degraded', fallbackMatches: [{ messageId: 'msg-3' }, { messageId: 'msg-4' }] })
      ),
      ['msg-3', 'msg-4']
    );
    assert.deepEqual(collectRagOpenableMessageIds(null), []);
  });

  it('格式化置信度与引用时间', () => {
    assert.equal(formatRagConfidence('high'), '高置信度');
    assert.equal(formatRagConfidence(' Medium '), '中等置信度');
    assert.equal(formatRagConfidence('low'), '较低置信度');
    assert.equal(formatRagConfidence('unknown'), '');
    assert.equal(formatRagCitationTime(0), '');
    assert.equal(formatRagCitationTime(-1), '');
    const formatted = formatRagCitationTime(new Date(2026, 11, 20, 9, 5).getTime());
    assert.equal(formatted, '2026-12-20 09:05');
  });
});

describe('AI 模式键盘决策', () => {
  const base = {
    loading: false,
    question: '报销',
    askedQuestion: '报销',
    hasResult: true,
    openableCount: 2,
    activeIndex: 0,
  };

  it('已有回答且存在来源时 Enter 打开当前高亮来源', () => {
    assert.equal(resolveRagEnterAction(base), 'open');
  });

  it('首次提问、失败重试、问题已修改或请求中分别正确决策', () => {
    assert.equal(resolveRagEnterAction({ ...base, askedQuestion: '', hasResult: false }), 'ask');
    assert.equal(resolveRagEnterAction({ ...base, question: '预算' }), 'ask');
    assert.equal(resolveRagEnterAction({ ...base, openableCount: 0 }), 'ask');
    assert.equal(resolveRagEnterAction({ ...base, loading: true }), 'ignore');
    assert.equal(resolveRagEnterAction({ ...base, question: '   ' }), 'ignore');
    assert.equal(resolveRagEnterAction({ ...base, activeIndex: 5 }), 'ask');
  });

  it('上下键在来源列表内循环移动且空列表返回 -1', () => {
    assert.equal(moveRagActiveIndex(3, 0, 1), 1);
    assert.equal(moveRagActiveIndex(3, 2, 1), 0);
    assert.equal(moveRagActiveIndex(3, 0, -1), 2);
    assert.equal(moveRagActiveIndex(3, -1, 1), 0);
    assert.equal(moveRagActiveIndex(3, -1, -1), 2);
    assert.equal(moveRagActiveIndex(0, 0, 1), -1);
  });
});
