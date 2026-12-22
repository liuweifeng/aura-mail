import assert from 'node:assert/strict';
import { describe, it } from 'node:test';
import {
  PALETTE_SEARCH_DEBOUNCE_MS,
  QUICK_SEARCH_CHIPS,
  appendSearchChip,
  buildCommandPaletteItems,
  buildSearchResultItems,
  cyclePaletteMode,
  describeStructuredQuery,
  explicitAIQuestion,
  filterCommandItems,
  firstEnabledIndex,
  formatPaletteTimestamp,
  fuzzyMatchScore,
  isImeComposingEvent,
  isPaletteShortcut,
  movePaletteIndex,
  paletteWarnings,
  resolvePaletteInput,
  resolvePaletteKeyAction,
  switchPaletteMode,
  type CommandPaletteContext,
  type CommandPaletteItem,
} from './commandPalette.ts';

const context: CommandPaletteContext = {
  accounts: [
    { id: 'acc-1', label: '工作邮箱', email: 'me@company.example' },
    { id: 'acc-2', label: '个人邮箱', email: 'me@personal.example' },
    { id: 'acc-3', label: '已暂停邮箱', email: 'old@example.com', paused: true },
  ],
  folders: [
    { id: 'f-inbox', accountId: 'acc-1', displayName: '收件箱', folderType: 'inbox' },
    { id: 'f-project', accountId: 'acc-1', displayName: '季度复盘', folderType: 'custom' },
  ],
  activeAccountId: 'all',
  activeView: 'inbox',
  activeFolderId: null,
};

describe('模式路由与显式 AI 触发', () => {
  it('空输入默认命令模式，非空默认结构化搜索模式', () => {
    assert.deepEqual(resolvePaletteInput('', null), {
      mode: 'command',
      query: '',
      commandRequestedByPrefix: false,
      aiRequestedByPrefix: false,
    });
    assert.deepEqual(resolvePaletteInput('  ', null), {
      mode: 'command',
      query: '',
      commandRequestedByPrefix: false,
      aiRequestedByPrefix: false,
    });
    assert.equal(resolvePaletteInput('from:alice is:unread', null).mode, 'search');
    assert.equal(resolvePaletteInput('from:alice is:unread', null).query, 'from:alice is:unread');
  });

  it('> 前缀进入命令模式，? / ？ 前缀指向 AI 问答', () => {
    assert.deepEqual(resolvePaletteInput('>设置', null), {
      mode: 'command',
      query: '设置',
      commandRequestedByPrefix: true,
      aiRequestedByPrefix: false,
    });
    const halfWidth = resolvePaletteInput('?上周谁还没回复报销', null);
    assert.equal(halfWidth.mode, 'ai');
    assert.equal(halfWidth.query, '上周谁还没回复报销');
    assert.equal(halfWidth.aiRequestedByPrefix, true);
    const fullWidth = resolvePaletteInput('？上周报销', null);
    assert.equal(fullWidth.mode, 'ai');
    assert.equal(fullWidth.query, '上周报销');
    assert.equal(fullWidth.aiRequestedByPrefix, true);
  });

  it('显式模式标签生效，但前缀优先', () => {
    assert.equal(resolvePaletteInput('报销', 'search').mode, 'search');
    assert.equal(resolvePaletteInput('', 'search').mode, 'search');
    assert.equal(resolvePaletteInput('设置', 'command').mode, 'command');
    assert.equal(resolvePaletteInput('设置', 'command').query, '设置');
    assert.equal(resolvePaletteInput('问题', 'ai').mode, 'ai');
    assert.equal(resolvePaletteInput('?问题', 'command').mode, 'ai');
    assert.equal(resolvePaletteInput('>设置', 'search').mode, 'command');
  });

  it('Tab 循环顺序为 命令 → 搜索 → AI 问答，并可反向', () => {
    assert.equal(cyclePaletteMode('command'), 'search');
    assert.equal(cyclePaletteMode('search'), 'ai');
    assert.equal(cyclePaletteMode('ai'), 'command');
    assert.equal(cyclePaletteMode('command', -1), 'ai');
    assert.equal(cyclePaletteMode('search', -1), 'command');
  });

  it('切换模式时剥离前缀并保留查询文本', () => {
    assert.deepEqual(switchPaletteMode('search', '?报销'), {
      explicitMode: 'search',
      input: '报销',
    });
    assert.deepEqual(switchPaletteMode('command', '>设置'), {
      explicitMode: 'command',
      input: '设置',
    });
    assert.deepEqual(switchPaletteMode('ai', '  报销标准  '), {
      explicitMode: 'ai',
      input: '  报销标准  ',
    });
  });

  it('只有 AI 模式且问题非空时才允许显式触发，不随打字隐式触发', () => {
    assert.equal(explicitAIQuestion(resolvePaletteInput('报销', null)), null);
    assert.equal(explicitAIQuestion(resolvePaletteInput('from:alice', 'search')), null);
    assert.equal(explicitAIQuestion(resolvePaletteInput('?', null)), null);
    assert.equal(explicitAIQuestion(resolvePaletteInput('?  ', null)), null);
    assert.equal(explicitAIQuestion(resolvePaletteInput('?报销', null)), '报销');
    assert.equal(explicitAIQuestion(resolvePaletteInput('报销', 'ai')), '报销');
  });
});

describe('⌘K 快捷键与 IME 组合态保护', () => {
  it('识别 ⌘K / Ctrl+K，忽略 Alt 组合与无修饰键', () => {
    assert.equal(isPaletteShortcut({ key: 'k', metaKey: true }), true);
    assert.equal(isPaletteShortcut({ key: 'K', ctrlKey: true }), true);
    assert.equal(isPaletteShortcut({ key: 'k', metaKey: true, shiftKey: true }), true);
    assert.equal(isPaletteShortcut({ key: 'k', metaKey: true, altKey: true }), false);
    assert.equal(isPaletteShortcut({ key: 'k' }), false);
    assert.equal(isPaletteShortcut({ key: 'j', metaKey: true }), false);
  });

  it('IME 组合态不触发快捷键也不派发面板键盘操作', () => {
    assert.equal(isImeComposingEvent({ key: 'Enter', isComposing: true }), true);
    assert.equal(isImeComposingEvent({ key: 'Enter', keyCode: 229 }), true);
    assert.equal(isImeComposingEvent({ key: 'Enter' }), false);
    assert.equal(isPaletteShortcut({ key: 'k', metaKey: true, isComposing: true }), false);
    assert.equal(isPaletteShortcut({ key: 'k', metaKey: true, keyCode: 229 }), false);
    for (const key of ['Enter', 'Escape', 'ArrowDown', 'ArrowUp', 'Tab']) {
      assert.deepEqual(
        resolvePaletteKeyAction({
          key,
          isComposing: true,
          inputEmpty: false,
          itemCount: 3,
          activeIndex: 0,
          mode: 'search',
        }),
        { type: 'ignore' }
      );
      assert.deepEqual(
        resolvePaletteKeyAction({
          key,
          keyCode: 229,
          inputEmpty: false,
          itemCount: 3,
          activeIndex: 0,
          mode: 'search',
        }),
        { type: 'ignore' }
      );
    }
  });

  it('带 Command / Control / Option 修饰键的按键交还宿主（用于 ⌘K 开关）', () => {
    for (const modifier of [{ metaKey: true }, { ctrlKey: true }, { altKey: true }]) {
      assert.deepEqual(
        resolvePaletteKeyAction({
          key: 'k',
          ...modifier,
          inputEmpty: false,
          itemCount: 2,
          activeIndex: 0,
          mode: 'command',
        }),
        { type: 'ignore' }
      );
    }
  });
});

describe('键盘上下移动与回车派发', () => {
  it('Tab / Shift+Tab 切换模式，Esc 先清空输入再关闭', () => {
    const base = {
      inputEmpty: false,
      itemCount: 2,
      activeIndex: 0,
      mode: 'command' as const,
    };
    assert.deepEqual(resolvePaletteKeyAction({ ...base, key: 'Tab' }), {
      type: 'cycle-mode',
      direction: 1,
    });
    assert.deepEqual(resolvePaletteKeyAction({ ...base, key: 'Tab', shiftKey: true }), {
      type: 'cycle-mode',
      direction: -1,
    });
    assert.deepEqual(resolvePaletteKeyAction({ ...base, key: 'Escape' }), {
      type: 'clear-input',
    });
    assert.deepEqual(
      resolvePaletteKeyAction({ ...base, key: 'Escape', inputEmpty: true }),
      { type: 'close' }
    );
  });

  it('↑/↓ 在可选项之间循环移动并跳过禁用项', () => {
    const items = [{}, { disabled: true }, {}, {}];
    assert.equal(firstEnabledIndex(items), 0);
    assert.equal(firstEnabledIndex([{ disabled: true }, {}]), 1);
    assert.equal(firstEnabledIndex([{ disabled: true }]), -1);
    assert.equal(movePaletteIndex(items, 0, 1), 2);
    assert.equal(movePaletteIndex(items, 2, 1), 3);
    assert.equal(movePaletteIndex(items, 3, 1), 0);
    assert.equal(movePaletteIndex(items, 0, -1), 3);
    assert.equal(movePaletteIndex(items, 2, -1), 0);
    assert.equal(movePaletteIndex(items, -1, 1), 0);
    assert.equal(movePaletteIndex(items, -1, -1), 3);
    assert.equal(movePaletteIndex([{ disabled: true }], 0, 1), -1);
    // 光标已落在禁用项时，向下先落到下一个可用项
    assert.equal(movePaletteIndex(items, 1, 1), 2);
  });

  it('回车派发当前选中项：先撰写，再向下切到立即同步', () => {
    const items = filterCommandItems(buildCommandPaletteItems(context), '');
    let active = firstEnabledIndex(items);
    assert.equal(items[active].action.type, 'compose');

    const down = resolvePaletteKeyAction({
      key: 'ArrowDown',
      inputEmpty: true,
      itemCount: items.length,
      activeIndex: active,
      mode: 'command',
    });
    assert.deepEqual(down, { type: 'move', delta: 1 });
    if (down.type === 'move') active = movePaletteIndex(items, active, down.delta);
    assert.equal(items[active].id, 'action:sync');

    const enter = resolvePaletteKeyAction({
      key: 'Enter',
      inputEmpty: true,
      itemCount: items.length,
      activeIndex: active,
      mode: 'command',
    });
    assert.deepEqual(enter, { type: 'activate' });
    assert.equal(items[active].action.type, 'sync');

    assert.deepEqual(
      resolvePaletteKeyAction({
        key: 'Enter',
        inputEmpty: true,
        itemCount: 0,
        activeIndex: -1,
        mode: 'command',
      }),
      { type: 'ignore' }
    );
    // AI 模式即使没有列表项，也允许回车交给显式提问闸门
    assert.deepEqual(
      resolvePaletteKeyAction({
        key: 'Enter',
        inputEmpty: false,
        itemCount: 0,
        activeIndex: -1,
        mode: 'ai',
      }),
      { type: 'activate' }
    );
  });

  it('全键盘流程：过滤账号 → 回车选中账号；过滤设置 → 回车打开设置分区', () => {
    const commandItems = buildCommandPaletteItems(context);
    const accountLine = filterCommandItems(commandItems, '个人邮箱');
    assert.ok(accountLine.length > 0);
    assert.deepEqual(accountLine[0].action, { type: 'select-account', accountId: 'acc-2' });

    const settingsLine = filterCommandItems(commandItems, '外观');
    assert.ok(settingsLine.length > 0);
    assert.deepEqual(settingsLine[0].action, { type: 'open-settings', section: 'appearance' });

    const search = resolvePaletteInput('is:unread', null);
    assert.equal(search.mode, 'search');
    const searchItems = buildSearchResultItems({
      query: search.query,
      messages: [
        {
          id: 'msg-1',
          accountId: 'acc-1',
          senderName: 'Alice',
          senderEmail: 'alice@company.example',
          subject: '季度复盘',
          bodyPreview: '请确认时间',
          receivedAt: 1_700_000_000_000,
          isRead: false,
          localStarred: true,
        },
      ],
      accounts: [{ id: 'acc-1', label: '工作邮箱' }],
      remoteAvailable: true,
    });
    const active = firstEnabledIndex(searchItems);
    const enter = resolvePaletteKeyAction({
      key: 'Enter',
      inputEmpty: false,
      itemCount: searchItems.length,
      activeIndex: active,
      mode: 'search',
    });
    assert.deepEqual(enter, { type: 'activate' });
    assert.deepEqual(searchItems[active].action, { type: 'open-message', messageId: 'msg-1' });
  });
});

describe('命令构建与模糊过滤', () => {
  it('覆盖操作、账号、视图、文件夹与设置分区，且无破坏性命令', () => {
    const items = buildCommandPaletteItems(context);
    const ids = items.map((item) => item.id);
    for (const expected of [
      'action:compose',
      'action:sync',
      'action:ai-triage',
      'account:all',
      'account:acc-1',
      'account:acc-2',
      'account:acc-3',
      'view:today',
      'view:inbox',
      'view:unread',
      'view:starred',
      'view:drafts',
      'view:snoozed',
      'view:archived',
      'folder:f-project',
      'settings:accounts',
      'settings:ai-roadmap',
      'settings:mcp',
      'settings:appearance',
      'settings:cache',
      'settings:safety',
      'settings:updates',
      'settings:vip-rules',
    ]) {
      assert.ok(ids.includes(expected), `缺少命令 ${expected}`);
    }
    const paused = items.find((item) => item.id === 'account:acc-3');
    assert.equal(paused?.disabled, true);
    assert.equal(items.find((item) => item.id === 'account:all')?.checked, true);
    assert.equal(items.find((item) => item.id === 'view:inbox')?.checked, true);
    assert.equal(items.find((item) => item.id === 'settings:vip-rules')?.action.type, 'open-settings');
    assert.deepEqual(
      items.find((item) => item.id === 'settings:vip-rules')?.action,
      { type: 'open-settings', section: 'ai-roadmap' }
    );
    const destructive = new Set(['delete', 'delete-message', 'send', 'send-mail', 'move']);
    for (const item of items) {
      assert.equal(destructive.has(item.action.type), false, `命令面板不得包含破坏性命令 ${item.id}`);
    }
  });

  it('会话聚合命令仅在对接 Step 2 回调时出现', () => {
    const withoutStep2 = buildCommandPaletteItems(context).map((item) => item.id);
    assert.equal(withoutStep2.includes('action:toggle-conversation-grouping'), false);
    const withStep2 = buildCommandPaletteItems({
      ...context,
      conversationGrouping: { enabled: true },
    });
    const toggle = withStep2.find((item) => item.id === 'action:toggle-conversation-grouping');
    assert.equal(toggle?.checked, true);
    assert.deepEqual(toggle?.action, { type: 'toggle-conversation-grouping' });
  });

  it('中文子串与英文关键词均可模糊匹配，且保持分组顺序', () => {
    assert.ok(fuzzyMatchScore('撰写', '撰写新邮件 撰写 新邮件') > 0);
    assert.ok(fuzzyMatchScore('comp', '撰写新邮件 compose new write mail') > 0);
    assert.equal(fuzzyMatchScore('zzzz', '撰写新邮件 compose'), 0);
    assert.equal(fuzzyMatchScore('', '任意'), 1);

    const items = buildCommandPaletteItems(context);
    assert.deepEqual(
      filterCommandItems(items, '撰写').map((item) => item.id),
      ['action:compose']
    );
    assert.ok(filterCommandItems(items, 'sync').some((item) => item.id === 'action:sync'));
    assert.ok(filterCommandItems(items, 'vip').some((item) => item.id === 'settings:vip-rules'));
    const settingsOnly = filterCommandItems(items, '打开设置');
    assert.ok(settingsOnly.length >= 8);
    assert.ok(settingsOnly.every((item) => item.group === '设置'));
    assert.ok(filterCommandItems(items, '设置').some((item) => item.id === 'settings:appearance'));
    assert.deepEqual(filterCommandItems(items, 'zzzz'), []);

    const grouped = filterCommandItems(items, '收件箱');
    assert.deepEqual(
      grouped.map((item) => item.group),
      ['视图', '文件夹']
    );
    assert.equal(filterCommandItems(items, '').length, items.length);
  });
});

describe('结构化搜索 UI 辅助', () => {
  it('把 Go 解析结果整理为轻提示芯片与警示', () => {
    const summary = describeStructuredQuery({
      raw: 'from:alice has:attachment is:unread is:starred in:inbox after:7d "报销标准" -测试',
      from: ['alice'],
      to: ['bob@partner.example'],
      subject: ['季度复盘'],
      hasAttachment: true,
      isUnread: true,
      isStarred: true,
      isArchived: false,
      isSnoozed: true,
      isVip: true,
      folders: ['inbox'],
      after: new Date(2026, 11, 1).getTime(),
      before: new Date(2026, 11, 31).getTime(),
      phrases: ['报销标准'],
      excluded: ['测试'],
      warnings: ['未识别的搜索语法 foo:，已作为普通关键词处理', '未识别的搜索语法 foo:，已作为普通关键词处理'],
    });
    const labels = summary.chips.map((chip) => chip.label);
    assert.ok(labels.includes('发件人：alice'));
    assert.ok(labels.includes('收件人：bob@partner.example'));
    assert.ok(labels.includes('主题：季度复盘'));
    assert.ok(labels.includes('含附件'));
    assert.ok(labels.includes('未读'));
    assert.ok(labels.includes('星标'));
    assert.ok(labels.includes('稍后处理'));
    assert.ok(labels.includes('VIP'));
    assert.ok(labels.includes('目录：收件箱'));
    assert.ok(labels.includes('晚于 2026-12-01'));
    assert.ok(labels.includes('早于 2026-12-31'));
    assert.ok(labels.includes('短语：“报销标准”'));
    assert.ok(labels.includes('排除：测试'));
    assert.equal(summary.chips.find((chip) => chip.kind === 'phrase')?.label, '短语：“报销标准”');
    assert.equal(summary.chips.find((chip) => chip.kind === 'exclude')?.label, '排除：测试');
    assert.equal(summary.chips.some((chip) => chip.label === '本地归档'), false);
    assert.deepEqual(summary.warnings, ['未识别的搜索语法 foo:，已作为普通关键词处理']);
    assert.deepEqual(describeStructuredQuery(null), { chips: [], warnings: [] });
    assert.equal(formatPaletteTimestamp(new Date(2026, 0, 2).getTime()), '2026-01-02');
  });

  it('合并解析与搜索回传的警示并去重', () => {
    assert.deepEqual(
      paletteWarnings(
        { raw: 'x', warnings: [' 警告一 ', '警告一'] },
        ['警告一', '警告二', '']
      ),
      ['警告一', '警告二']
    );
    assert.deepEqual(paletteWarnings(null, undefined), []);
  });

  it('快捷语法芯片插入会补空格并保留未完成前缀', () => {
    assert.ok(QUICK_SEARCH_CHIPS.some((chip) => chip.insert === 'from:'));
    assert.ok(QUICK_SEARCH_CHIPS.some((chip) => chip.insert === 'to:'));
    assert.ok(QUICK_SEARCH_CHIPS.some((chip) => chip.insert === 'has:attachment'));
    assert.ok(QUICK_SEARCH_CHIPS.some((chip) => chip.insert === 'is:unread'));
    assert.ok(QUICK_SEARCH_CHIPS.some((chip) => chip.insert === 'in:inbox'));
    assert.ok(QUICK_SEARCH_CHIPS.some((chip) => chip.insert === 'after:7d'));
    assert.equal(appendSearchChip('', 'from:'), 'from:');
    assert.equal(appendSearchChip('报销', 'has:attachment'), '报销 has:attachment ');
    assert.equal(appendSearchChip('from:alice  ', 'is:unread'), 'from:alice is:unread ');
    assert.equal(appendSearchChip('', '-'), '-');
    assert.equal(PALETTE_SEARCH_DEBOUNCE_MS <= 120, true);
  });

  it('构建搜索结果条目：命中邮件 → 主列表完整搜索 / 服务器历史 → 显式 AI 入口', () => {
    const items = buildSearchResultItems({
      query: '  is:unread  ',
      messages: [
        {
          id: 'msg-1',
          accountId: 'acc-1',
          senderName: 'Alice',
          senderEmail: 'alice@company.example',
          subject: '季度复盘',
          bodyPreview: '请确认  时间\n与地点',
          receivedAt: 1_700_000_000_000,
          isRead: false,
          localStarred: true,
          hasAttachments: true,
        },
        {
          id: 'msg-2',
          accountId: 'acc-2',
          senderName: '',
          senderEmail: '',
          subject: '',
        },
      ],
      accounts: [
        { id: 'acc-1', label: '工作邮箱' },
        { id: 'acc-2', label: '个人邮箱' },
      ],
      remoteAvailable: true,
    });
    assert.equal(items[0].kind, 'message');
    assert.deepEqual(items[0].action, { type: 'open-message', messageId: 'msg-1' });
    assert.equal(items[0].label, '季度复盘');
    assert.equal(items[0].message?.sender, 'Alice');
    assert.equal(items[0].message?.accountLabel, '工作邮箱');
    assert.equal(items[0].message?.preview, '请确认 时间 与地点');
    assert.equal(items[0].message?.isRead, false);
    assert.equal(items[0].message?.isStarred, true);
    assert.equal(items[0].message?.hasAttachments, true);
    assert.equal(items[1].label, '（无主题邮件）');
    assert.equal(items[1].message?.sender, '未知发件人');

    const fullSearch = items.find((item) => item.id === 'jump:open-full-search');
    assert.deepEqual(fullSearch?.action, { type: 'open-full-search', query: 'is:unread' });
    const server = items.find((item) => item.id === 'jump:search-server-history');
    assert.deepEqual(server?.action, { type: 'search-server-history', query: 'is:unread' });
    assert.equal(server?.disabled, false);
    const ai = items.find((item) => item.id === 'ai:ask-mailbox');
    assert.equal(ai?.kind, 'ai');
    assert.deepEqual(ai?.action, { type: 'ask-ai', query: 'is:unread' });
    assert.ok(ai?.label.includes('is:unread'));

    const noRemote = buildSearchResultItems({
      query: 'x',
      messages: [],
      remoteAvailable: false,
      includeRagEntry: false,
    });
    assert.equal(
      noRemote.find((item) => item.id === 'jump:search-server-history')?.disabled,
      true
    );
    assert.equal(noRemote.some((item) => item.kind === 'ai'), false);
    assert.deepEqual(buildSearchResultItems({ query: '   ', messages: [] }), []);
  });
});

describe('命令面板条目结构约束', () => {
  it('每个命令条目都有稳定 id 与可执行 action', () => {
    const items: CommandPaletteItem[] = buildCommandPaletteItems(context);
    assert.equal(new Set(items.map((item) => item.id)).size, items.length);
    for (const item of items) {
      assert.ok(item.id.length > 0);
      assert.ok(item.label.length > 0);
      assert.ok(item.action && typeof item.action.type === 'string');
    }
  });
});
