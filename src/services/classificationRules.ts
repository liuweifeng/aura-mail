import type {
  ClassificationRule,
  MessageAIMeta,
  MessageSummary,
  SaveClassificationRuleInput,
} from './mailClient';

export type ClassificationRuleKind = 'vip' | 'fold' | 'override';
export type ClassificationScope = 'message' | 'sender' | 'domain';
export type CorrectionAccountScope = 'account' | 'all';

export const RULE_KIND_LABELS: Record<ClassificationRuleKind, string> = {
  vip: 'VIP',
  fold: '折叠',
  override: '纠偏',
};

export const CORRECTION_TARGETS: { value: string; label: string }[] = [
  { value: 'action', label: '待你行动' },
  { value: 'cc', label: '仅知悉' },
  { value: 'system', label: '系统通知' },
];

export const CORRECTION_SCOPES: { value: ClassificationScope; label: string }[] = [
  { value: 'message', label: '仅此封' },
  { value: 'sender', label: '今后来自此发件人' },
  { value: 'domain', label: '今后来自此域名' },
];

/** 提取并规范化真实发件邮箱；非法输入返回空串。 */
export function normalizeRuleEmail(raw?: string | null): string {
  let s = (raw || '').trim();
  const lt = s.indexOf('<');
  if (lt >= 0) {
    const gt = s.indexOf('>', lt + 1);
    if (gt >= 0) s = s.slice(lt + 1, gt);
  }
  s = s.trim().toLowerCase();
  if (!s || /\s/.test(s)) return '';
  const parts = s.split('@');
  if (parts.length !== 2 || !parts[0] || !parts[1]) return '';
  return s;
}

/** 规范化域名规则：去空白、小写、剥离可选前导 @ 与 .，拒绝非法输入。 */
export function normalizeRuleDomain(raw?: string | null): string {
  let s = (raw || '').trim().toLowerCase();
  while (s.startsWith('@')) s = s.slice(1);
  while (s.startsWith('.')) s = s.slice(1);
  s = s.replace(/\.+$/, '');
  if (!s || /[\s@/\\<>]/.test(s) || s.includes('..')) return '';
  for (const label of s.split('.')) {
    if (!label || label.startsWith('-') || label.endsWith('-') || !/^[a-z0-9-]+$/.test(label)) {
      return '';
    }
  }
  return s;
}

export function senderDomainOf(raw?: string | null): string {
  const email = normalizeRuleEmail(raw);
  if (!email) return '';
  return normalizeRuleDomain(email.slice(email.lastIndexOf('@') + 1));
}

/** 仅完全相等或子域名（带点边界）命中，防 evilcompany.example 伪造命中 company.example。 */
export function domainMatchesRule(mailDomain?: string | null, ruleDomain?: string | null): boolean {
  const mail = normalizeRuleDomain(mailDomain);
  const rule = normalizeRuleDomain(ruleDomain);
  if (!mail || !rule) return false;
  return mail === rule || mail.endsWith(`.${rule}`);
}

export function ruleKind(rule: ClassificationRule): ClassificationRuleKind {
  if (rule.isVip) return 'vip';
  if (rule.matchType === 'message_override') return 'override';
  if (rule.actionCategory === 'system') return 'fold';
  return 'override';
}

export function ruleKindLabel(rule: ClassificationRule): string {
  return RULE_KIND_LABELS[ruleKind(rule)];
}

export function ruleActionLabel(rule: ClassificationRule): string {
  if (rule.isVip) return 'VIP 必看';
  switch (rule.actionCategory) {
    case 'action':
      return '待你行动';
    case 'system':
      return '已折叠通知';
    default:
      return '仅知悉';
  }
}

export function ruleMatchLabel(rule: ClassificationRule): string {
  switch (rule.matchType) {
    case 'sender_email':
      return `发件人 ${rule.matchValue}`;
    case 'sender_domain':
      return `域名 ${rule.matchValue}`;
    case 'message_override':
      return '仅此封';
    default:
      return rule.matchValue;
  }
}

export function ruleScopeLabel(rule: ClassificationRule, accountLabel?: string): string {
  if (!rule.accountId) return '全部账号';
  return accountLabel?.trim() ? `仅 ${accountLabel.trim()}` : '仅当前账号';
}

function rulePriorityRank(rule: ClassificationRule): number {
  const global = !rule.accountId;
  switch (rule.matchType) {
    case 'message_override':
      return global ? 1 : 0;
    case 'sender_email':
      return global ? 3 : 2;
    case 'sender_domain':
      return global ? 5 : 4;
    default:
      return 99;
  }
}

export function ruleMatchesMessage(rule: ClassificationRule, msg: MessageSummary): boolean {
  if (!rule.enabled) return false;
  if (rule.accountId && rule.accountId !== msg.accountId) return false;
  switch (rule.matchType) {
    case 'message_override':
      return Boolean(rule.matchValue) && rule.matchValue.trim() === msg.id.trim();
    case 'sender_email': {
      const email = normalizeRuleEmail(msg.senderEmail);
      return Boolean(email) && email === rule.matchValue;
    }
    case 'sender_domain':
      return domainMatchesRule(senderDomainOf(msg.senderEmail), rule.matchValue);
    default:
      return false;
  }
}

/** 与后端一致的优先级：单封 > 账号发件人 > 全局发件人 > 账号域名 > 全局域名。 */
export function matchRuleForMessage(
  rules: ClassificationRule[],
  msg: MessageSummary
): ClassificationRule | undefined {
  let best: ClassificationRule | undefined;
  let bestRank = 100;
  for (const rule of rules) {
    if (!ruleMatchesMessage(rule, msg)) continue;
    const rank = rulePriorityRank(rule);
    if (
      !best ||
      rank < bestRank ||
      (rank === bestRank &&
        (rule.updatedAt > best.updatedAt ||
          (rule.updatedAt === best.updatedAt && rule.id < best.id)))
    ) {
      best = rule;
      bestRank = rank;
    }
  }
  return best;
}

/** 当前邮件有效状态是否为 VIP（命中规则层或历史 rule_vip 判定）。 */
export function isVipActiveForMessage(rules: ClassificationRule[], msg: MessageSummary): boolean {
  const effective = matchRuleForMessage(rules, msg);
  if (effective) return effective.isVip;
  return msg.ai?.decisionSource === 'rule_vip';
}

export function isFoldActiveForMessage(
  rules: ClassificationRule[],
  msg: MessageSummary,
  matchType?: 'sender_email' | 'sender_domain'
): boolean {
  const effective = matchRuleForMessage(rules, msg);
  if (!effective || effective.isVip || effective.actionCategory !== 'system') return false;
  if (matchType && effective.matchType !== matchType) return false;
  return true;
}

export function isLocalRuleDecision(ai?: MessageAIMeta | null): boolean {
  return Boolean(
    ai &&
      (ai.decisionSource?.startsWith('rule_') || ai.decisionSource === 'builtin_rule')
  );
}

/** AI / 本地规则意图徽标统一语义色：VIP 琥珀、系统待办琥珀、高优待办玫瑰、普通待办蓝、折叠中性。 */
export function aiIntentBadgeClass(ai?: MessageAIMeta | null): string {
  if (!ai) return 'bg-black/[0.045] text-zinc-500';
  const label = ai.intentLabel || '';
  if (ai.decisionSource === 'rule_vip' || label === 'VIP 必看') {
    return 'bg-amber-500/12 text-amber-800';
  }
  if (label === '系统待办') return 'bg-amber-500/12 text-amber-700';
  if (ai.category === 'action' && ai.priority === 'high') return 'bg-rose-500/12 text-rose-700';
  if (ai.category === 'action') return 'bg-blue-500/12 text-blue-700';
  return 'bg-black/[0.045] text-zinc-500';
}

/** AI 标签 Tooltip / 原因区统一文案，规则命中时明确展示本地规则来源。 */
export function aiClassificationTitle(ai?: MessageAIMeta | null, fallbackConfidence?: number): string {
  if (!ai) return '';
  if (ai.reason?.trim()) return ai.reason.trim();
  if (isLocalRuleDecision(ai)) {
    return `本地规则 · ${ai.intentLabel || '已分类'}`;
  }
  return `AI 智能分类（置信度 ${ai.confidence ?? fallbackConfidence ?? 0}%）`;
}

export function correctionScopeAvailable(
  msg: Pick<MessageSummary, 'senderEmail'>,
  scope: ClassificationScope
): boolean {
  if (scope === 'message') return true;
  if (scope === 'sender') return normalizeRuleEmail(msg.senderEmail) !== '';
  return senderDomainOf(msg.senderEmail) !== '';
}

/** 构建修正分类 / VIP / 折叠的保存输入；非法发件人或域名返回 null。 */
export function buildClassificationRuleInput(params: {
  message: Pick<MessageSummary, 'id' | 'accountId' | 'senderEmail'>;
  scope: ClassificationScope;
  actionCategory: string;
  accountScope?: CorrectionAccountScope;
  isVip?: boolean;
  priorityOverride?: string;
  note?: string;
  enabled?: boolean;
}): SaveClassificationRuleInput | null {
  const { message, scope, actionCategory } = params;
  const accountScope = params.accountScope ?? 'account';
  const accountId = accountScope === 'all' ? '' : message.accountId || '';
  let matchType = 'message_override';
  let matchValue = message.id;
  if (scope === 'sender') {
    matchType = 'sender_email';
    matchValue = normalizeRuleEmail(message.senderEmail);
    if (!matchValue) return null;
  } else if (scope === 'domain') {
    matchType = 'sender_domain';
    matchValue = senderDomainOf(message.senderEmail);
    if (!matchValue) return null;
  } else if (!matchValue) {
    return null;
  }
  const isVip = Boolean(params.isVip);
  return {
    accountId,
    matchType,
    matchValue,
    actionCategory: isVip ? 'action' : actionCategory,
    isVip,
    priorityOverride: isVip ? 'high' : params.priorityOverride ?? '',
    enabled: params.enabled ?? true,
    note: params.note ?? '',
  };
}

/** 将已存在的规则转为可保存/撤销的输入快照。 */
export function ruleToSaveInput(rule: ClassificationRule): SaveClassificationRuleInput {
  return {
    id: rule.id,
    accountId: rule.accountId,
    matchType: rule.matchType,
    matchValue: rule.matchValue,
    actionCategory: rule.actionCategory,
    isVip: rule.isVip,
    priorityOverride: rule.priorityOverride,
    enabled: rule.enabled,
    note: rule.note,
  };
}
