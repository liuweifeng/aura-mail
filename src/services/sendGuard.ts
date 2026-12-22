/**
 * 发信前防呆纯函数：附件遗漏提醒与外部域名收件人提醒。
 * 只做本地启发式检测与提示，不改变真实发送协议，不自动发送，也不绕过用户二次确认。
 */

/** 常见公共邮箱域名：这些域名发件账号的收件人天然多为外部域，默认不弹窗拦截外部域名。 */
export const PUBLIC_MAIL_DOMAINS: ReadonlySet<string> = new Set([
  'gmail.com',
  'outlook.com',
  'hotmail.com',
  'live.com',
  'icloud.com',
  'qq.com',
  '163.com',
  '126.com',
  'foxmail.com',
]);

/** 确认浮层最多展开的外部域名数量，超出部分以「等 N 个外部域名」概括。 */
export const MAX_DISPLAYED_EXTERNAL_DOMAINS = 5;

export interface SendGuardSettings {
  warnMissingAttachment: boolean;
  warnExternalRecipients: boolean;
}

export const DEFAULT_SEND_GUARD_SETTINGS: SendGuardSettings = {
  warnMissingAttachment: true,
  warnExternalRecipients: true,
};

export type SendGuardWarningKind = 'missing-attachment' | 'external-recipients';

export interface SendGuardWarning {
  kind: SendGuardWarningKind;
  title: string;
  detail: string;
}

export type RecipientListKind = 'to' | 'cc' | 'bcc';

const RECIPIENT_LIST_LABELS: Record<RecipientListKind, string> = {
  to: '收件人',
  cc: '抄送',
  bcc: '密送',
};

export interface ExternalRecipientSummary {
  senderDomain: string;
  isPublicSender: boolean;
  /** 全部去重后的外部域名，按收件人、抄送、密送的首次出现顺序排列。 */
  externalDomains: string[];
  /** 最多前 5 个外部域名及其出现的收件人列表来源。 */
  displayedDomainEntries: { domain: string; sources: RecipientListKind[] }[];
  hiddenDomainCount: number;
  bccExternal: boolean;
  detail: string;
}

export interface EvaluateSendGuardsInput {
  body: string;
  hasAnyAttachment: boolean;
  hasInlineImages?: boolean;
  senderEmail: string;
  to: readonly string[];
  cc: readonly string[];
  bcc: readonly string[];
  settings?: Partial<SendGuardSettings>;
  /** 预留的可信伙伴域名白名单，MVP 不暴露复杂表单。 */
  trustedDomains?: readonly string[];
}

export interface SendGuardEvaluation {
  warnings: SendGuardWarning[];
  /** 公共邮箱发件账号命中外部域收件人时，仅在撰写框使用的轻量提示（不弹窗）。 */
  externalHint: string | null;
}

/** 从纯邮箱或「姓名 <邮箱>」中提取小写域名；格式无效时返回空字符串。 */
export function extractEmailDomain(raw: string): string {
  let value = (raw || '').trim();
  if (!value) return '';
  const angle = value.match(/<([^>]+)>/);
  if (angle) value = angle[1].trim();
  const at = value.lastIndexOf('@');
  if (at < 0 || at === value.length - 1) return '';
  const domain = value
    .slice(at + 1)
    .trim()
    .toLowerCase()
    .replace(/\.+$/, '');
  if (!domain || /[\s<>@/:,;]/.test(domain)) return '';
  return domain;
}

export function isPublicMailDomain(domain: string): boolean {
  return PUBLIC_MAIL_DOMAINS.has((domain || '').trim().toLowerCase());
}

const SIGNATURE_SEPARATOR = /^--$/;
const QUOTE_LINE = /^\s*>/;
const QUOTE_BLOCK_HEADERS: readonly RegExp[] = [
  /^-{2,}\s*Original Message\s*-{2,}$/i,
  /^在.+写道\s*[：:]$/,
  /^(?:发件人|发件者)\s*[:：]/,
];

/**
 * 只保留用户本次撰写的内容：截断 `--` 签名分隔符、去掉 `>` 引用行，
 * 并在 `--- Original Message ---`、`在 ... 写道：`、`发件人:` 等旧邮件引用块处截断。
 */
export function stripQuotedAndSignature(body: string): string {
  const lines = (body || '').replace(/\r\n?/g, '\n').split('\n');
  const kept: string[] = [];
  for (const line of lines) {
    const trimmed = line.trim();
    if (SIGNATURE_SEPARATOR.test(trimmed)) break;
    if (QUOTE_LINE.test(line)) continue;
    if (QUOTE_BLOCK_HEADERS.some((re) => re.test(trimmed))) break;
    kept.push(line);
  }
  return kept.join('\n').trim();
}

const CLAUSE_DELIMITER = /[。！？!?；;，,\r\n]+|\.\s+/;
const NEGATED_CLAUSE =
  /无附件|没有附件|无需附件|暂不附附件|不含附件|\bno\s+attachments?\b|\bwithout\s+attachments?\b/i;
const CN_ATTACHMENT_KEYWORDS = ['附件', '见附', '详见附', '随信附', '已附', '附上', '附表', '附带文档', '附文件'];
const EN_ATTACHMENT_KEYWORDS =
  /\b(?:attached|attachment|attachments|enclosed|enclosing|see attached|find attached)\b/i;

function findAttachmentKeyword(clause: string): string {
  for (const keyword of CN_ATTACHMENT_KEYWORDS) {
    if (clause.includes(keyword)) return keyword;
  }
  const english = clause.match(EN_ATTACHMENT_KEYWORDS);
  return english ? english[0] : '';
}

/**
 * 检测正文提到附件但当前没有任何常规附件。
 * 已有附件、引用行、签名内容与否定分句均不会触发。
 */
export function detectMissingAttachmentWarning(
  body: string,
  hasAnyAttachment: boolean,
  hasInlineImages = false
): SendGuardWarning | null {
  if (hasAnyAttachment) return null;
  const cleaned = stripQuotedAndSignature(body);
  if (!cleaned) return null;
  const matchedKeyword = cleaned
    .split(CLAUSE_DELIMITER)
    .map((clause) => clause.trim())
    .filter((clause) => clause && !NEGATED_CLAUSE.test(clause))
    .map((clause) => findAttachmentKeyword(clause))
    .find((keyword) => keyword !== '');
  if (!matchedKeyword) return null;
  return {
    kind: 'missing-attachment',
    title: '正文提及附件，但尚未添加附件',
    detail: hasInlineImages
      ? `正文提到「${matchedKeyword}」，但当前未添加常规附件（仅插入了内联图片）。确认要现在发送吗？`
      : `正文提到「${matchedKeyword}」，但当前没有添加任何附件文件。确认要现在发送吗？`,
  };
}

/** 汇总与发件域名不同的收件域名，按域名去重并记录来源列表；密送外部域名会单独标记。 */
export function summarizeExternalRecipients(
  senderEmail: string,
  toList: readonly string[] = [],
  ccList: readonly string[] = [],
  bccList: readonly string[] = [],
  trustedDomains: readonly string[] = []
): ExternalRecipientSummary {
  const senderDomain = extractEmailDomain(senderEmail);
  const isPublicSender = senderDomain !== '' && isPublicMailDomain(senderDomain);
  const empty: ExternalRecipientSummary = {
    senderDomain,
    isPublicSender,
    externalDomains: [],
    displayedDomainEntries: [],
    hiddenDomainCount: 0,
    bccExternal: false,
    detail: '',
  };
  if (!senderDomain) return empty;

  const trusted = new Set(
    trustedDomains
      .map((domain) => (domain || '').trim().toLowerCase())
      .filter(Boolean)
  );
  const sourcesByDomain = new Map<string, Set<RecipientListKind>>();
  const collect = (list: readonly string[], kind: RecipientListKind) => {
    for (const raw of list) {
      const domain = extractEmailDomain(raw);
      if (!domain || domain === senderDomain || trusted.has(domain)) continue;
      let sources = sourcesByDomain.get(domain);
      if (!sources) {
        sources = new Set<RecipientListKind>();
        sourcesByDomain.set(domain, sources);
      }
      sources.add(kind);
    }
  };
  collect(toList, 'to');
  collect(ccList, 'cc');
  collect(bccList, 'bcc');
  if (sourcesByDomain.size === 0) return empty;

  const externalDomains = Array.from(sourcesByDomain.keys());
  const displayedDomainEntries = externalDomains
    .slice(0, MAX_DISPLAYED_EXTERNAL_DOMAINS)
    .map((domain) => ({
      domain,
      sources: Array.from(sourcesByDomain.get(domain) || []),
    }));
  const hiddenDomainCount = externalDomains.length - displayedDomainEntries.length;
  const bccExternal = externalDomains.some((domain) => sourcesByDomain.get(domain)?.has('bcc'));
  const listText = displayedDomainEntries
    .map(({ domain, sources }) => {
      const labels = sources.map((source) => RECIPIENT_LIST_LABELS[source]).join('、');
      return `${domain}（${labels}）`;
    })
    .join('、');
  const domainSummary =
    hiddenDomainCount > 0 ? `${listText} 等 ${externalDomains.length} 个外部域名` : listText;
  const detail = `以下收件邮箱域名与发件域名 ${senderDomain} 不同：${domainSummary}。${
    bccExternal ? '密送对象也属于外部域名；' : ''
  }请确认是否仍要发送给这些收件人。`;
  return {
    senderDomain,
    isPublicSender,
    externalDomains,
    displayedDomainEntries,
    hiddenDomainCount,
    bccExternal,
    detail,
  };
}

/**
 * 检测收件人是否包含发件域名之外的邮箱。
 * 发件域为空或属于公共邮箱域时返回 null（公共邮箱账号免弹窗）。
 */
export function detectExternalRecipientsWarning(
  senderEmail: string,
  toList: readonly string[] = [],
  ccList: readonly string[] = [],
  bccList: readonly string[] = [],
  trustedDomains: readonly string[] = []
): SendGuardWarning | null {
  const summary = summarizeExternalRecipients(
    senderEmail,
    toList,
    ccList,
    bccList,
    trustedDomains
  );
  if (summary.isPublicSender || summary.externalDomains.length === 0) return null;
  return {
    kind: 'external-recipients',
    title: `收件人包含 ${summary.externalDomains.length} 个外部域名`,
    detail: summary.detail,
  };
}

function formatExternalHint(summary: ExternalRecipientSummary): string {
  const domains = summary.displayedDomainEntries.map(({ domain }) => domain).join('、');
  const suffix =
    summary.hiddenDomainCount > 0 ? ` 等 ${summary.externalDomains.length} 个` : '';
  return `收件人含外部域名：${domains}${suffix}（公共邮箱发件账号默认不弹窗提醒）`;
}

/** 汇总两类发信前防呆检测，按设置开关分别启用，并合并为同一个确认浮层所需的最小结果。 */
export function evaluateSendGuards(input: EvaluateSendGuardsInput): SendGuardEvaluation {
  const warnMissingAttachment =
    input.settings?.warnMissingAttachment ?? DEFAULT_SEND_GUARD_SETTINGS.warnMissingAttachment;
  const warnExternalRecipients =
    input.settings?.warnExternalRecipients ?? DEFAULT_SEND_GUARD_SETTINGS.warnExternalRecipients;
  const warnings: SendGuardWarning[] = [];
  let externalHint: string | null = null;

  if (warnMissingAttachment) {
    const missing = detectMissingAttachmentWarning(
      input.body,
      input.hasAnyAttachment,
      input.hasInlineImages === true
    );
    if (missing) warnings.push(missing);
  }

  if (warnExternalRecipients) {
    const summary = summarizeExternalRecipients(
      input.senderEmail,
      input.to,
      input.cc,
      input.bcc,
      input.trustedDomains
    );
    if (summary.externalDomains.length > 0) {
      if (summary.isPublicSender) {
        externalHint = formatExternalHint(summary);
      } else {
        warnings.push({
          kind: 'external-recipients',
          title: `收件人包含 ${summary.externalDomains.length} 个外部域名`,
          detail: summary.detail,
        });
      }
    }
  }

  return { warnings, externalHint };
}
