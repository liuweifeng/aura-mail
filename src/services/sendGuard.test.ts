import assert from 'node:assert/strict';
import { describe, it } from 'node:test';
import {
  detectExternalRecipientsWarning,
  detectMissingAttachmentWarning,
  evaluateSendGuards,
  extractEmailDomain,
  isPublicMailDomain,
  MAX_DISPLAYED_EXTERNAL_DOMAINS,
  PUBLIC_MAIL_DOMAINS,
  stripQuotedAndSignature,
  summarizeExternalRecipients,
} from './sendGuard.ts';

describe('stripQuotedAndSignature', () => {
  it('截断 -- 签名分隔符（含标准尾随空格）', () => {
    assert.equal(stripQuotedAndSignature('正文内容\n\n--\n签名里的附件说明'), '正文内容');
    assert.equal(stripQuotedAndSignature('正文内容\n-- \n签名里的附件说明'), '正文内容');
  });

  it('移除 > 引用行但保留用户新写的内容', () => {
    assert.equal(
      stripQuotedAndSignature('我的回复\n> 请查收附件\n>> 嵌套引用'),
      '我的回复'
    );
  });

  it('在 Original Message / 在…写道： / 发件人: 引用块处截断', () => {
    assert.equal(
      stripQuotedAndSignature('我的回复\n\n--- Original Message ---\n请查收附件'),
      '我的回复'
    );
    assert.equal(
      stripQuotedAndSignature('我的回复\n\n在 2026年12月22日 10:00，对方 <a@corp.example> 写道：\n请查收附件'),
      '我的回复'
    );
    assert.equal(
      stripQuotedAndSignature('我的回复\n\n发件人: 对方\n主题: 附件\n请查收附件'),
      '我的回复'
    );
    assert.equal(
      stripQuotedAndSignature('我的回复\n\n发件人：对方\n主题: 附件\n请查收附件'),
      '我的回复'
    );
  });

  it('不把 Markdown 分隔线 --- 误判为签名分隔符', () => {
    assert.equal(stripQuotedAndSignature('正文\n\n---\n结尾'), '正文\n\n---\n结尾');
  });
});

describe('detectMissingAttachmentWarning', () => {
  it('中文附件提及命中', () => {
    for (const body of [
      '请查收附件',
      '详见附件中的排期',
      '随信附上合同扫描件',
      '附表已更新',
      '附文件一份',
      '已附上材料',
      '随信附寄目录',
      '详见附图',
      '见附图',
      '附带文档请查收',
    ]) {
      const warning = detectMissingAttachmentWarning(body, false);
      assert.ok(warning, `应命中：${body}`);
      assert.equal(warning.kind, 'missing-attachment');
    }
  });

  it('英文附件提及大小写不敏感命中', () => {
    for (const body of [
      'Please see attached file.',
      'Find attached the report.',
      'ENCLOSED is the invoice.',
      'Attachment: report.pdf',
      'See attached',
    ]) {
      const warning = detectMissingAttachmentWarning(body, false);
      assert.ok(warning, `应命中：${body}`);
      assert.equal(warning.kind, 'missing-attachment');
    }
  });

  it('引用行、签名与旧邮件引用块中的附件提及不误报', () => {
    for (const body of [
      '收到，谢谢\n\n--\n签名里的附件说明',
      '收到，谢谢\n\n> 请查收附件',
      '收到，谢谢\n\n--- Original Message ---\n请查收附件',
      '收到，谢谢\n\n在 2026年12月22日，对方写道：\n请查收附件',
      '收到，谢谢\n\n发件人: 对方\n请查收附件',
    ]) {
      assert.equal(detectMissingAttachmentWarning(body, false), null, `不应命中：${body}`);
    }
  });

  it('用户新写正文命中时，不受后续引用影响', () => {
    const warning = detectMissingAttachmentWarning('请查收附件\n\n> 原邮件', false);
    assert.ok(warning);
  });

  it('否定分句不误报，但同段其他肯定分句仍可命中', () => {
    for (const body of [
      '无附件',
      '本邮件没有附件',
      '无需附件，谢谢',
      '暂不附附件',
      '正文不含附件',
      'No attachment needed',
      'Please send without attachments',
      'WITHOUT ATTACHMENT',
    ]) {
      assert.equal(detectMissingAttachmentWarning(body, false), null, `不应命中：${body}`);
    }
    assert.ok(detectMissingAttachmentWarning('无需附件，请查收附件', false));
  });

  it('已有附件或草稿附件时直接放行', () => {
    assert.equal(detectMissingAttachmentWarning('请查收附件', true), null);
  });

  it('仅有内联图片时保留提示并注明未添加常规附件', () => {
    const warning = detectMissingAttachmentWarning('请查收附件', false, true);
    assert.ok(warning);
    assert.match(warning.detail, /未添加常规附件/);
    assert.match(warning.detail, /内联图片/);
  });

  it('未提及附件时不提示', () => {
    assert.equal(detectMissingAttachmentWarning('你好，周三下午见。', false), null);
    assert.equal(detectMissingAttachmentWarning('   ', false), null);
  });

  it('Markdown 分隔线不会截断后续附件提及', () => {
    assert.ok(detectMissingAttachmentWarning('请查收附件\n\n---\n结尾', false));
  });
});

describe('外部域名识别', () => {
  it('提取邮箱域名大小写不敏感，忽略无效输入', () => {
    assert.equal(extractEmailDomain('Alice <Alice@Corp.Example>'), 'corp.example');
    assert.equal(extractEmailDomain('  bob@Partner.Example.  '), 'partner.example');
    assert.equal(extractEmailDomain('not-an-email'), '');
    assert.equal(extractEmailDomain('user@'), '');
    assert.equal(extractEmailDomain(''), '');
  });

  it('公共邮箱域集合识别大小写不敏感', () => {
    for (const domain of PUBLIC_MAIL_DOMAINS) {
      assert.equal(isPublicMailDomain(domain.toUpperCase()), true);
    }
    assert.equal(isPublicMailDomain('corp.example'), false);
  });

  it('企业自定义域名账号发给外部域名会命中提醒', () => {
    const warning = detectExternalRecipientsWarning(
      'alice@Corp.Example',
      ['BOB@Partner.Example', 'carol@corp.example'],
      [],
      []
    );
    assert.ok(warning);
    assert.equal(warning.kind, 'external-recipients');
    assert.equal(warning.title, '收件人包含 1 个外部域名');
    assert.match(warning.detail, /partner\.example/);
    assert.match(warning.detail, /corp\.example/);
    assert.doesNotMatch(warning.detail, /BOB@/);
  });

  it('多条收件人按域名聚合去重并合并来源标签', () => {
    const summary = summarizeExternalRecipients(
      'alice@corp.example',
      ['a@partner.example', 'b@partner.example'],
      ['c@vendor.example', 'd@partner.example'],
      []
    );
    assert.deepEqual(summary.externalDomains, ['partner.example', 'vendor.example']);
    assert.deepEqual(summary.displayedDomainEntries, [
      { domain: 'partner.example', sources: ['to', 'cc'] },
      { domain: 'vendor.example', sources: ['cc'] },
    ]);
    const warning = detectExternalRecipientsWarning(
      'alice@corp.example',
      ['a@partner.example', 'b@partner.example'],
      ['c@vendor.example', 'd@partner.example'],
      []
    );
    assert.ok(warning);
    assert.equal(warning.title, '收件人包含 2 个外部域名');
    assert.match(warning.detail, /partner\.example（收件人、抄送）/);
    assert.match(warning.detail, /vendor\.example（抄送）/);
  });

  it('抄送外部域名会命中提醒', () => {
    const warning = detectExternalRecipientsWarning(
      'alice@corp.example',
      ['bob@corp.example'],
      ['carol@vendor.example'],
      []
    );
    assert.ok(warning);
    assert.match(warning.detail, /vendor\.example（抄送）/);
  });

  it('密送外部域名会命中并明确提示密送对象也属于外部域名', () => {
    const summary = summarizeExternalRecipients(
      'alice@corp.example',
      ['bob@corp.example'],
      [],
      ['eve@partner.example']
    );
    assert.equal(summary.bccExternal, true);
    const warning = detectExternalRecipientsWarning(
      'alice@corp.example',
      ['bob@corp.example'],
      [],
      ['eve@partner.example']
    );
    assert.ok(warning);
    assert.match(warning.detail, /partner\.example（密送）/);
    assert.match(warning.detail, /密送对象也属于外部域名/);
  });

  it('内部同域收件人与内部密送不触发', () => {
    assert.equal(
      detectExternalRecipientsWarning(
        'alice@corp.example',
        ['bob@corp.example'],
        ['carol@corp.example'],
        ['dave@corp.example']
      ),
      null
    );
  });

  it('子域名视为外部域名', () => {
    const warning = detectExternalRecipientsWarning('alice@corp.example', ['bob@sub.corp.example'], [], []);
    assert.ok(warning);
  });

  it('公共邮箱发件账号免弹窗，但摘要仍可用于撰写框轻标提示', () => {
    for (const sender of [
      'user@gmail.com',
      'user@outlook.com',
      'user@hotmail.com',
      'user@live.com',
      'user@icloud.com',
      'user@qq.com',
      'user@163.com',
      'user@126.com',
      'user@foxmail.com',
    ]) {
      assert.equal(
        detectExternalRecipientsWarning(sender, ['bob@corp.example'], [], []),
        null,
        `${sender} 不应弹窗`
      );
      const summary = summarizeExternalRecipients(sender, ['bob@corp.example'], [], []);
      assert.equal(summary.isPublicSender, true);
      assert.deepEqual(summary.externalDomains, ['corp.example']);
    }
  });

  it('发件邮箱为空或无效时不做外部域名判断', () => {
    assert.equal(detectExternalRecipientsWarning('', ['bob@partner.example'], [], []), null);
    assert.equal(detectExternalRecipientsWarning('invalid', ['bob@partner.example'], [], []), null);
  });

  it('超过 5 个外部域名时最多展开 5 个并显示等 N 个外部域名', () => {
    const to = ['a@d1.example', 'b@d2.example', 'c@d3.example'];
    const cc = ['d@d4.example', 'e@d5.example', 'f@d6.example'];
    const bcc = ['g@d7.example', 'h@d2.example'];
    const summary = summarizeExternalRecipients('alice@corp.example', to, cc, bcc);
    assert.equal(summary.externalDomains.length, 7);
    assert.equal(summary.displayedDomainEntries.length, MAX_DISPLAYED_EXTERNAL_DOMAINS);
    assert.equal(summary.hiddenDomainCount, 2);
    assert.equal(summary.bccExternal, true);
    const warning = detectExternalRecipientsWarning('alice@corp.example', to, cc, bcc);
    assert.ok(warning);
    assert.match(warning.detail, /等 7 个外部域名/);
  });

  it('可信伙伴域名白名单可豁免外部域名提醒', () => {
    assert.equal(
      detectExternalRecipientsWarning(
        'alice@corp.example',
        ['bob@partner.example'],
        [],
        [],
        ['partner.example']
      ),
      null
    );
    const warning = detectExternalRecipientsWarning(
      'alice@corp.example',
      ['bob@partner.example', 'carol@vendor.example'],
      [],
      [],
      ['partner.example']
    );
    assert.ok(warning);
    assert.match(warning.detail, /vendor\.example/);
    assert.doesNotMatch(warning.detail, /partner\.example/);
  });
});

describe('evaluateSendGuards', () => {
  const baseInput = {
    body: '你好，周三下午见。',
    hasAnyAttachment: false,
    hasInlineImages: false,
    senderEmail: 'alice@corp.example',
    to: ['bob@corp.example'],
    cc: [],
    bcc: [],
  };

  it('同时命中两类风险时按固定顺序合并返回', () => {
    const result = evaluateSendGuards({
      ...baseInput,
      body: '请查收附件',
      to: ['bob@partner.example'],
    });
    assert.deepEqual(
      result.warnings.map((warning) => warning.kind),
      ['missing-attachment', 'external-recipients']
    );
    assert.equal(result.externalHint, null);
  });

  it('已有附件时只保留外部域名提醒', () => {
    const result = evaluateSendGuards({
      ...baseInput,
      body: '请查收附件',
      hasAnyAttachment: true,
      to: ['bob@partner.example'],
    });
    assert.deepEqual(
      result.warnings.map((warning) => warning.kind),
      ['external-recipients']
    );
  });

  it('两类开关可独立关闭', () => {
    const missingOff = evaluateSendGuards({
      ...baseInput,
      body: '请查收附件',
      to: ['bob@partner.example'],
      settings: { warnMissingAttachment: false },
    });
    assert.deepEqual(
      missingOff.warnings.map((warning) => warning.kind),
      ['external-recipients']
    );

    const externalOff = evaluateSendGuards({
      ...baseInput,
      body: '请查收附件',
      to: ['bob@partner.example'],
      settings: { warnExternalRecipients: false },
    });
    assert.deepEqual(
      externalOff.warnings.map((warning) => warning.kind),
      ['missing-attachment']
    );
  });

  it('未传设置时默认两类提醒均开启', () => {
    const result = evaluateSendGuards({
      ...baseInput,
      body: '请查收附件',
      to: ['bob@partner.example'],
    });
    assert.equal(result.warnings.length, 2);
  });

  it('公共邮箱发件账号免弹窗，仅在结果中返回轻标提示', () => {
    const result = evaluateSendGuards({
      ...baseInput,
      body: '你好',
      senderEmail: 'user@gmail.com',
      to: ['bob@corp.example', 'carol@vendor.example'],
    });
    assert.deepEqual(result.warnings, []);
    assert.ok(result.externalHint);
    assert.match(result.externalHint, /corp\.example、vendor\.example/);
    assert.match(result.externalHint, /公共邮箱发件账号默认不弹窗提醒/);

    const disabled = evaluateSendGuards({
      ...baseInput,
      body: '你好',
      senderEmail: 'user@gmail.com',
      to: ['bob@corp.example'],
      settings: { warnExternalRecipients: false },
    });
    assert.deepEqual(disabled.warnings, []);
    assert.equal(disabled.externalHint, null);
  });

  it('无风险时不产生任何提醒或轻标提示', () => {
    const result = evaluateSendGuards(baseInput);
    assert.deepEqual(result, { warnings: [], externalHint: null });
  });

  it('仅有内联图片时仍提示附件遗漏，并注明未添加常规附件', () => {
    const result = evaluateSendGuards({
      ...baseInput,
      body: '见附件',
      hasInlineImages: true,
    });
    assert.equal(result.warnings.length, 1);
    assert.equal(result.warnings[0]?.kind, 'missing-attachment');
    assert.match(result.warnings[0]?.detail || '', /未添加常规附件/);
    assert.match(result.warnings[0]?.detail || '', /内联图片/);
  });
});
