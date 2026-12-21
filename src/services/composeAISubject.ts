/**
 * AI 拟稿返回的邮件标题清洗与应用规则。
 * 标题只在用户当前标题为空时自动填入，回复/转发已有 Re:/Fwd: 标题一律不覆盖。
 */

/** AI 建议标题的最大长度，按 rune（Unicode 码点）计，兼容中英文混排。 */
export const MAX_AI_SUBJECT_RUNES = 80;

const SUBJECT_PREFIX = /^(?:主题|标题|subject)\s*[:：]\s*/i;
const WRAPPING_QUOTE_PAIRS: ReadonlyArray<readonly [string, string]> = [
  ['“', '”'],
  ['「', '」'],
  ['『', '』'],
  ['《', '》'],
  ['【', '】'],
  ['[', ']'],
  ['"', '"'],
  ["'", "'"],
];

/**
 * 清洗 AI 生成的标题：去首尾空白与换行、去「主题：」前缀、去包裹引号并按 rune 截断。
 * 清洗后为空时返回空字符串，调用方据此不应用。
 */
export function sanitizeAISubject(raw: string): string {
  let value = (raw || '').replace(/[\r\n\t]+/g, ' ').trim();
  value = value.split(/\s+/).join(' ');
  for (;;) {
    const prev = value;
    value = value.replace(SUBJECT_PREFIX, '').trim();
    for (const [open, close] of WRAPPING_QUOTE_PAIRS) {
      if (
        value.startsWith(open) &&
        value.endsWith(close) &&
        Array.from(value).length >= Array.from(open).length + Array.from(close).length + 1
      ) {
        value = value.slice(open.length, value.length - close.length).trim();
        break;
      }
    }
    if (value === prev) break;
  }
  const runes = Array.from(value);
  if (runes.length > MAX_AI_SUBJECT_RUNES) {
    value = runes.slice(0, MAX_AI_SUBJECT_RUNES).join('').trim();
  }
  return value;
}

/**
 * 返回应该填入的 AI 标题；用户已有标题（含回复/转发的 Re:/Fwd:）时返回空字符串。
 * 该函数不判断撰写模式，因为已有标题的判定已覆盖回复/转发场景。
 */
export function aiSubjectToApply(currentSubject: string, aiSubject: string): string {
  if (currentSubject.trim()) return '';
  return sanitizeAISubject(aiSubject);
}
