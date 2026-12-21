import assert from 'node:assert/strict';
import { describe, it } from 'node:test';
import {
  aiSubjectToApply,
  MAX_AI_SUBJECT_RUNES,
  sanitizeAISubject,
} from './composeAISubject.ts';

describe('sanitizeAISubject', () => {
  it('去首尾空白、换行与多余空白', () => {
    assert.equal(sanitizeAISubject('  项目排期\n确认  '), '项目排期 确认');
  });

  it('去「主题：」前缀与包裹引号', () => {
    assert.equal(sanitizeAISubject('主题：项目排期确认'), '项目排期确认');
    assert.equal(sanitizeAISubject('「项目排期确认」'), '项目排期确认');
    assert.equal(sanitizeAISubject('“主题：项目排期确认”'), '项目排期确认');
  });

  it('按 rune 截断到上限', () => {
    const long = '长'.repeat(120);
    const cleaned = sanitizeAISubject(long);
    assert.equal(Array.from(cleaned).length, MAX_AI_SUBJECT_RUNES);
    assert.equal(cleaned, '长'.repeat(MAX_AI_SUBJECT_RUNES));
  });

  it('空标题保持为空', () => {
    assert.equal(sanitizeAISubject('   '), '');
  });
});

describe('aiSubjectToApply', () => {
  it('当前标题为空时填入 AI 标题', () => {
    assert.equal(aiSubjectToApply('   ', '建议标题'), '建议标题');
  });

  it('用户已填写标题时不覆盖', () => {
    assert.equal(aiSubjectToApply('我的标题', '建议标题'), '');
  });

  it('回复/转发的 Re:/Fwd: 标题不覆盖', () => {
    assert.equal(aiSubjectToApply('Re: 原主题', '建议标题'), '');
    assert.equal(aiSubjectToApply('Fwd: 原主题', '建议标题'), '');
    assert.equal(aiSubjectToApply('  RE: 原主题  ', '建议标题'), '');
  });

  it('AI 未给出标题时保持为空', () => {
    assert.equal(aiSubjectToApply('', ''), '');
    assert.equal(aiSubjectToApply('', '  '), '');
  });
});
