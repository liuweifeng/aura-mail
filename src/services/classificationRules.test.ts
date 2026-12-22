import assert from 'node:assert/strict';
import test from 'node:test';
import type { ClassificationRule, MessageSummary } from './mailClient.ts';
import {
  aiIntentBadgeClass,
  aiClassificationTitle,
  buildClassificationRuleInput,
  correctionScopeAvailable,
  domainMatchesRule,
  isFoldActiveForMessage,
  isVipActiveForMessage,
  matchRuleForMessage,
  normalizeRuleDomain,
  normalizeRuleEmail,
  ruleActionLabel,
  ruleKind,
  ruleKindLabel,
  ruleMatchLabel,
  ruleScopeLabel,
  ruleToSaveInput,
  senderDomainOf,
} from './classificationRules.ts';

function rule(overrides: Partial<ClassificationRule>): ClassificationRule {
  return {
    id: 'rule-1',
    accountId: 'acc-1',
    matchType: 'sender_email',
    matchValue: 'boss@partner.example',
    actionCategory: 'action',
    isVip: false,
    priorityOverride: '',
    enabled: true,
    note: '',
    createdAt: 1,
    updatedAt: 1,
    ...overrides,
  };
}

function message(overrides: Partial<MessageSummary> = {}): MessageSummary {
  return {
    id: 'm-1',
    accountId: 'acc-1',
    folderId: 'fld-inbox',
    remoteId: 'r-1',
    subject: '主题',
    senderName: '老板',
    senderEmail: 'boss@partner.example',
    receivedAt: 1,
    bodyPreview: '',
    isRead: false,
    hasAttachments: false,
    localStarred: false,
    localArchived: false,
    bodyCached: false,
    ...overrides,
  } as unknown as MessageSummary;
}

test('域名匹配安全：严格边界，evilcompany.example 不命中 company.example', () => {
  assert.equal(domainMatchesRule('mail.company.example', 'company.example'), true);
  assert.equal(domainMatchesRule('company.example', 'company.example'), true);
  assert.equal(domainMatchesRule('evilcompany.example', 'company.example'), false);
  assert.equal(domainMatchesRule('notcompany.example', 'company.example'), false);
  assert.equal(normalizeRuleDomain('  @.Partner.Example. '), 'partner.example');
  for (const bad of ['', 'a b.example', 'a@b.example', 'bad/domain', '-bad.example', 'bad-.example']) {
    assert.equal(normalizeRuleDomain(bad), '', `非法域名 ${bad} 应被拒绝`);
  }
  assert.equal(normalizeRuleEmail('  Boss <Boss@Partner.Example> '), 'boss@partner.example');
  assert.equal(normalizeRuleEmail('不是邮箱'), '');
  assert.equal(normalizeRuleEmail('a@b@c.example'), '');
  assert.equal(senderDomainOf('boss@partner.example'), 'partner.example');
});

test('规则优先级：单封 > 账号发件人 > 全局发件人 > 账号域名 > 全局域名', () => {
  const msg = message();
  const globalDomain = rule({
    id: 'global-domain',
    accountId: '',
    matchType: 'sender_domain',
    matchValue: 'partner.example',
    actionCategory: 'system',
  });
  const accountDomain = rule({
    id: 'account-domain',
    accountId: 'acc-1',
    matchType: 'sender_domain',
    matchValue: 'partner.example',
    actionCategory: 'cc',
  });
  const globalSender = rule({
    id: 'global-sender',
    accountId: '',
    matchType: 'sender_email',
    matchValue: 'boss@partner.example',
    actionCategory: 'cc',
  });
  const accountSender = rule({
    id: 'account-sender',
    accountId: 'acc-1',
    matchType: 'sender_email',
    matchValue: 'boss@partner.example',
    actionCategory: 'action',
  });
  const override = rule({
    id: 'override',
    matchType: 'message_override',
    matchValue: 'm-1',
    actionCategory: 'system',
  });

  const ordered: [ClassificationRule[], string][] = [
    [[globalDomain], 'global-domain'],
    [[globalDomain, accountDomain], 'account-domain'],
    [[globalDomain, accountDomain, globalSender], 'global-sender'],
    [[globalDomain, accountDomain, globalSender, accountSender], 'account-sender'],
    [[globalDomain, accountDomain, globalSender, accountSender, override], 'override'],
  ];
  for (const [rules, expectedId] of ordered) {
    assert.equal(matchRuleForMessage(rules, msg)?.id, expectedId);
  }
  // 禁用规则不参与匹配
  assert.equal(
    matchRuleForMessage([{ ...override, enabled: false }, globalDomain], msg)?.id,
    'global-domain'
  );
  // 伪造域名不命中域名规则
  const spoof = message({ senderEmail: 'attacker@evilcompany.example' });
  assert.equal(matchRuleForMessage([rule({ matchType: 'sender_domain', matchValue: 'company.example' })], spoof), undefined);
});

test('规则标签与作用域文案清晰可读', () => {
  assert.equal(ruleKind(rule({ isVip: true })), 'vip');
  assert.equal(ruleKind(rule({ actionCategory: 'system' })), 'fold');
  assert.equal(
    ruleKind(rule({ matchType: 'message_override', actionCategory: 'system' })),
    'override'
  );
  assert.equal(ruleKind(rule({ actionCategory: 'cc' })), 'override');
  assert.equal(ruleKindLabel(rule({ isVip: true })), 'VIP');
  assert.equal(ruleKindLabel(rule({ actionCategory: 'system' })), '折叠');
  assert.equal(ruleActionLabel(rule({ isVip: true })), 'VIP 必看');
  assert.equal(ruleActionLabel(rule({ actionCategory: 'action' })), '待你行动');
  assert.equal(ruleActionLabel(rule({ actionCategory: 'cc' })), '仅知悉');
  assert.equal(ruleActionLabel(rule({ actionCategory: 'system' })), '已折叠通知');
  assert.equal(ruleMatchLabel(rule({ matchType: 'sender_email' })), '发件人 boss@partner.example');
  assert.equal(ruleMatchLabel(rule({ matchType: 'sender_domain', matchValue: 'partner.example' })), '域名 partner.example');
  assert.equal(ruleMatchLabel(rule({ matchType: 'message_override' })), '仅此封');
  assert.equal(ruleScopeLabel(rule({ accountId: '' })), '全部账号');
  assert.equal(ruleScopeLabel(rule({ accountId: 'acc-1' })), '仅当前账号');
  assert.equal(ruleScopeLabel(rule({ accountId: 'acc-1' }), '公司邮箱'), '仅 公司邮箱');
  assert.deepEqual(ruleToSaveInput(rule({ id: 'r-9', isVip: true })), {
    id: 'r-9',
    accountId: 'acc-1',
    matchType: 'sender_email',
    matchValue: 'boss@partner.example',
    actionCategory: 'action',
    isVip: true,
    priorityOverride: '',
    enabled: true,
    note: '',
  });
});

test('VIP / 折叠状态与 AI 标签 Tooltip 透明展示本地规则', () => {
  const msg = message();
  const vipRule = rule({ isVip: true, actionCategory: 'action' });
  const foldRule = rule({ id: 'fold-1', actionCategory: 'system', matchType: 'sender_email' });
  assert.equal(isVipActiveForMessage([vipRule], msg), true);
  assert.equal(isVipActiveForMessage([foldRule], msg), false);
  assert.equal(isFoldActiveForMessage([foldRule], msg, 'sender_email'), true);
  assert.equal(isFoldActiveForMessage([foldRule], msg, 'sender_domain'), false);
  assert.equal(
    isVipActiveForMessage([], message({ ai: { messageId: 'm-1', decisionSource: 'rule_vip' } } as never)),
    true
  );
  assert.equal(
    aiClassificationTitle({
      messageId: 'm-1',
      reason: '本地规则 · VIP 必看（发件人 boss@partner.example）',
      decisionSource: 'rule_vip',
    }),
    '本地规则 · VIP 必看（发件人 boss@partner.example）'
  );
  assert.equal(
    aiClassificationTitle({ messageId: 'm-1', intentLabel: '已折叠通知', decisionSource: 'rule_sender' }),
    '本地规则 · 已折叠通知'
  );
  assert.equal(
    aiClassificationTitle({ messageId: 'm-1', intentLabel: '待答复', confidence: 88, decisionSource: 'ai' }),
    'AI 智能分类（置信度 88%）'
  );
  // 徽标语义色统一口径：VIP/系统待办琥珀、高优待办玫瑰、普通待办蓝、折叠中性。
  assert.match(
    aiIntentBadgeClass({ messageId: 'm-1', intentLabel: 'VIP 必看', category: 'action', priority: 'high', decisionSource: 'rule_vip' }),
    /amber/
  );
  assert.match(
    aiIntentBadgeClass({ messageId: 'm-1', intentLabel: '系统待办', category: 'action', priority: 'low' }),
    /amber/
  );
  assert.match(
    aiIntentBadgeClass({ messageId: 'm-1', intentLabel: '待答复', category: 'action', priority: 'high' }),
    /rose/
  );
  assert.match(
    aiIntentBadgeClass({ messageId: 'm-1', intentLabel: '待答复', category: 'action', priority: 'medium' }),
    /blue/
  );
  assert.match(
    aiIntentBadgeClass({ messageId: 'm-1', intentLabel: '已折叠通知', category: 'system', priority: 'low', decisionSource: 'rule_sender' }),
    /zinc/
  );
});

test('修正分类输入构建：非法发件人/域名禁用，VIP 强制高优待你行动', () => {
  const msg = message();
  assert.equal(correctionScopeAvailable(msg, 'message'), true);
  assert.equal(correctionScopeAvailable(msg, 'sender'), true);
  assert.equal(correctionScopeAvailable(msg, 'domain'), true);
  const noEmail = message({ senderEmail: '没有邮箱' });
  assert.equal(correctionScopeAvailable(noEmail, 'message'), true);
  assert.equal(correctionScopeAvailable(noEmail, 'sender'), false);
  assert.equal(correctionScopeAvailable(noEmail, 'domain'), false);
  assert.equal(
    buildClassificationRuleInput({ message: noEmail, scope: 'sender', actionCategory: 'cc' }),
    null
  );
  assert.equal(
    buildClassificationRuleInput({ message: noEmail, scope: 'domain', actionCategory: 'cc' }),
    null
  );

  const onlyThis = buildClassificationRuleInput({
    message: msg,
    scope: 'message',
    actionCategory: 'system',
    accountScope: 'account',
  });
  assert.deepEqual(onlyThis, {
    accountId: 'acc-1',
    matchType: 'message_override',
    matchValue: 'm-1',
    actionCategory: 'system',
    isVip: false,
    priorityOverride: '',
    enabled: true,
    note: '',
  });

  const senderVip = buildClassificationRuleInput({
    message: msg,
    scope: 'sender',
    actionCategory: 'cc',
    accountScope: 'all',
    isVip: true,
  });
  assert.equal(senderVip?.matchType, 'sender_email');
  assert.equal(senderVip?.matchValue, 'boss@partner.example');
  assert.equal(senderVip?.accountId, '');
  assert.equal(senderVip?.actionCategory, 'action');
  assert.equal(senderVip?.priorityOverride, 'high');
  assert.equal(senderVip?.isVip, true);

  const domainFold = buildClassificationRuleInput({
    message: msg,
    scope: 'domain',
    actionCategory: 'system',
    accountScope: 'account',
  });
  assert.equal(domainFold?.matchType, 'sender_domain');
  assert.equal(domainFold?.matchValue, 'partner.example');
  assert.equal(domainFold?.accountId, 'acc-1');
});
