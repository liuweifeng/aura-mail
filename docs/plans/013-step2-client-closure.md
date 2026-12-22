# 013 — Step 2 主力客户端闭环方案（#89）

- 关联 Issue：`#89`（feat: Step 2 主力客户端闭环——真·稍后处理、Undo Send、列表快捷筛选）
- 基线提交：`06472e7`（tag `v0.5.4`）
- 目标范围：**仅规划，不修改业务代码**；后续按 **4 个独立小 PR**（对应子 Issue）渐进落地。
- 规范对齐：已核对 `AGENTS.md`（仓库无 `GEMINI.md`）、`docs/ARCHITECTURE.md`、`docs/plans/010-wide-today-workbench.md`、`docs/plans/011-local-mcp-server.md`、`docs/plans/012-step1-cleanup-and-docs.md` 及当前全部相关源码。

---

## 一、背景与总体原则

Step 2 聚焦于将 Aura Mail 从「可稳定收发与 AI 辅助阅读」推进为「日常主力办公邮件客户端闭环」，补齐三项高频缺口：

1. **A. 真·稍后处理（Snooze）**：补全时间选择器、RFC3339 存储与存量兼容、后台到期巡检唤醒、macOS 原生通知与对方提前回复自动解除。
2. **B. Undo Send + 发信前防呆**：提供 5–10 秒本机延迟缓冲撤销窗口，同时在进入缓冲前拦截「附件遗漏」与「外部域名收件人」两类高发误发风险。
3. **C. 列表快捷筛选 + 可选会话聚合**：提供「未读 / 有附件 / 星标」一键正交组合筛选芯片，以及可选按会话（Thread）折叠 `Re:` 往来邮件。

**不可突破的工程与安全红线**：
- 保持 2026 Apple 原生通透美学与 **Zero Layout Shift**（固定容器高度，悬停与状态切换不抖动）。
- 严格遵守 **键盘优先（Keyboard-First）**，不破坏既有 `⌘K`、`⌘,`、`⌘1~⌘7`、`J/K/↑/↓`、`E`、`L`、`S`、`F`、`R`、`C`、`⌘↵`、`Esc` 与中文输入法（IME）组合态保护。
- 严格遵守 **Draft-Only 与防重复投递**：稍后处理全程仅修改本地 SQLite（绝不删改服务器邮件）；Undo Send 撤销期间零出网，到期复用现有发送防重与「结果未知不自动重试」契约。
- 不引入任何非 `pnpm` 依赖管理或 CGO 依赖；所有示例地址均为匿名虚构地址。

---

## 二、模块 A：真·稍后处理（Snooze）

### 2.1 现状核对（真实代码基线）

| 位置 | 现状事实 | 缺口 / 隐患 |
| :--- | :--- | :--- |
| `mail_store.go:143` | `messages.local_snoozed_until TEXT NOT NULL DEFAULT ''`，无索引 | 无法高效查询到期邮件；缺少「设置稍后的时刻」字段 |
| `mail_store_cache.go:48-53` | `SetLocalSnoozed(messageID, until)` 直接 `UPDATE` 原始字符串 | 无 RFC3339 格式校验与解析 |
| `mail_service_local.go:759-770` | 写入后仅触发 `notifyMenuBarSync()` 与 `MailUpdated.Broadcast("local-triage")` | 未刷新今日聚焦与到期调度；未记录操作时间 |
| `src/App.tsx:1780-1788` | 硬编码传入中文静态文案 `'明天上午 09:00'` | 无法做时间比对、唤醒与倒计时展示 |
| `src/menubar/MenuBarApp.tsx:154-166` | 写入 `new Date(Date.now() + 3 * 3600 * 1000).toISOString()` | **与主窗口写入格式分裂**（ISO vs 中文文案） |
| `mail_store_messages.go:1738-1744` | `snoozed` 视图仅判 `!= ''`，`inbox` 视图仅判 `= ''` | 已过期但未被巡检清除的邮件仍卡在「稍后处理」 |
| `ai_briefing.go:74-76` / `mail_store.go:995` / `mcp_tools.go:531` | 均仅判 `local_snoozed_until != ''` | 同上；唤醒清除该列后上述 3 处自然一致生效 |
| `notification_click.go:10-25` | 仅识别 `mail-new-` 前缀 | 需扩展支持稍后到期通知点击直达原邮件 |
| `mail_store.go:793-807` | `GetInboxUnreadCount()` 直接汇总 `folders.unread_count` | 稍后邮件**不会**扣减文件夹未读数（与 `SetLocalArchivedAtomic` 不同） |
| `mail_service.go:450-480` | 已有 30s `ticker` 后台循环（即使 `AutoSyncMinutes == 0` 仍轻量执行 `flushDuePendingStatusWritesSafe`） | 可直接复用该循环做到期巡检，无需新建 goroutine |

### 2.2 关键冲突与设计取舍

1. **存量脏数据兼容（重要）**：
   - 历史 SQLite 中同时存在主窗口写入的 `'明天上午 09:00'` 与菜单栏写入的 UTC RFC3339 字符串。
   - **取舍**：统一规范为 **UTC RFC3339（`time.RFC3339`，例如 `2026-12-23T01:00:00Z`）** 存入 `local_snoozed_until`，并在 `migrate()` 中执行一次性幂等迁移（`app_meta` 键 `migration_v4_snooze_rfc3339 = '1'`）：
     - 可按 `time.RFC3339` / `time.RFC3339Nano` 解析的记录统一规范为 `UTC().Format(time.RFC3339)`；
     - 无法解析的非空旧文案（如 `'明天上午 09:00'`）统一迁移为「下一个本地时区上午 09:00」对应的 UTC RFC3339，避免升级后瞬间误唤醒全部旧邮件，也避免它们永久卡死。
2. **「对方提前回复自动解除」的时间锚点**：
   - 若仅存 `local_snoozed_until`，无法区分「稍后之前收到的旧往来」和「稍后之后对方的提前回复」。
   - **取舍**：在 `messages` 表通过 `ensureTableColumn` 增量补列 `local_snoozed_set_at INTEGER NOT NULL DEFAULT 0`（Unix 毫秒时间戳），**不重建表、不破坏已有查询**。
3. **未读数与 Dock 角标口径**：
   - **取舍**：保持现有契约——稍后处理**不**改变 `folders.unread_count` 与 `GetInboxUnreadCount()`（稍后仅代表工作台延后提醒，不等同于已读或归档，避免未读数与服务端漂移）。唤醒时广播 `MailUpdated("snooze-wake")`、调用 `notifyMenuBarSync()`、`RefreshDockBadge()` 并触发 `triggerAutoMenuBarOverviewAsync()`，使「收件箱」「今日聚焦」「菜单栏面板」即时回显。
4. **到期判断与 `SetLocalSnoozed` 接口兼容**：
   - 保持 `SetLocalSnoozed(messageID string, until string)` 空串 `""` 表示「立即取消稍后」；非空值强校验为合法 RFC3339 且必须晚于当前时间（允许 5 秒时钟容忍防止边界误拒），并同时写入 `local_snoozed_set_at = nowMs`。
   - 后端暴露纯本地方法 `CancelLocalSnooze(messageID)` 或直接复用 `SetLocalSnoozed(messageID, "")`，避免增加冗余 IPC。

### 2.3 数据模型与迁移

```sql
-- 1. 增量补列（复用 ensureTableColumn，幂等兼容旧库）
ALTER TABLE messages ADD COLUMN local_snoozed_set_at INTEGER NOT NULL DEFAULT 0;

-- 2. 部分索引：仅索引非空且未归档的稍后邮件，30s 巡检为微秒级
CREATE INDEX IF NOT EXISTS idx_messages_snoozed_due
  ON messages(local_snoozed_until)
  WHERE local_snoozed_until != '' AND local_archived = 0;
```

- **存储说明**：不新增独立表；复用现有 `messages.local_snoozed_until`（UTC RFC3339）与新增列 `local_snoozed_set_at`，并在 `app_meta` 写入一次性标记 `migration_v4_snooze_rfc3339`。
- **可选偏好**：暂不需要新增全局配置；`EnableNotifications` 开关（`SyncSettings`）继续统一控制到期通知。
- **结构体同步**：`MessageSummary`（`mail_types.go`）维持 `LocalSnoozedUntil string`，可选补 `LocalSnoozedSetAt int64`（`omitempty`），运行 `pnpm run mygo:generate` 同步更新 `mygo.ts`。

### 2.4 后端改动方案

1. **存储层（`mail_store.go` / `mail_store_cache.go` / 新增 `mail_snooze.go`）**：
   - `normalizeSnoozeUntil(raw string, now time.Time) (string, error)`：空串直接返回 `""`；非空解析 `time.RFC3339` / `time.RFC3339Nano`（并拒绝对比 `now.Add(-5*time.Second)` 更早的时间）。
   - `SetLocalSnoozedAt(messageID, until string, setAtMs int64) error`：事务内同时更新 `local_snoozed_until` 与 `local_snoozed_set_at`（取消时两列同步归零）；若邮件已归档（`local_archived = 1`），拒绝新增稍后或自动解除归档前明确报错（避免“设了稍后但列表看不见”）。
   - `WakeDueSnoozedMessages(now time.Time) ([]MessageSummary, error)`：单事务查询 `local_snoozed_until != '' AND local_archived = 0 AND local_snoozed_until <= ?`（UTC RFC3339 **定长格式可直接字典序比较**！注意迁移与校验必须保证严格 `2006-01-02T15:04:05Z` 20 字符格式，杜绝时区偏移字符串破坏字典序！），批量清零两列并返回被唤醒的邮件列表。
   - `WakeSnoozedOnIncomingReplies(incoming []MessageSummary) ([]MessageSummary, error)`：对每封新入库邮件（排除 `folder_type = 'sent'` / `'drafts'` / `'deleted'` / `'junk'` 及发件人为账号本人的邮件）：
     - 按 `account_id` + 归一化 `conversation_guid`（缺失时用 `conversation_id`）查找同会话内 `local_snoozed_until != '' AND local_archived = 0` 且满足 `incoming.ReceivedAt > local_snoozed_set_at`（或 `local_snoozed_set_at == 0` 且 `incoming.ReceivedAt > orig.ReceivedAt` 的兼容兜底）的邮件；
     - 在同一事务内清空其 `local_snoozed_until` 与 `local_snoozed_set_at` 并返回被解除的邮件列表。
   - **一致性兜底**：`ListMessages`（`inbox` 视图）与 `GetTodayBriefing` 继续仅以 `local_snoozed_until = ''` 为准，但在应用启动 `EnableDesktopIntegration()` 时立即执行一次 `wakeDueSnoozedMessagesSafe()`，确保离线期间过期的邮件打开即刻回到收件箱与今日聚焦。
2. **后台巡检与同步挂载（`mail_service.go` / `mail_service_sync.go` / `mail_push.go` / `mail_imap.go`）**：
   - 在 `StartBackgroundSync()` 的 30s `ticker` 两个分支（无论 `AutoSyncMinutes` 是否为 0）中，均调用 `s.wakeDueSnoozedMessagesSafe()`（使用可注入 `snoozeNowFn` 便于确定性单测）。
   - 在四条入库路径（`SyncAccount`、`runBackgroundPollOnceWithContext`、EAS Push、IMAP IDLE）的新邮件入库成功后统一调用 `s.wakeSnoozedByIncoming(newlyArrived)`。
   - 注意锁序：先释放同步目录/账号锁，再执行唤醒与 `MailUpdated.Broadcast("snooze-wake")` / `RefreshDockBadge()` / `notifyMenuBarSync()` / `triggerAutoMenuBarOverviewAsync()`。
3. **macOS 原生通知与点击直达（`mail_service.go` / `notification_click.go`）**：
   - 新增 `notifySnoozedAwakened(woken []MessageSummary, reason string)`：受 `EnableNotifications` 与 `desktopReady` 控制。
     - 单封唤醒：通知 ID `mail-snooze-<messageID>`，标题 `稍后提醒到期`，副标题 `Aura Mail`（或提前回复时为 `对方已提前回复，已移回收件箱`），正文 `<发件人>：<主题>`，`Group: "aura-mail-snooze"`。
     - 多封同时到期（如笔记本合盖唤醒）：汇总为 1 条通知避免刷屏，ID 指向第一封 `mail-snooze-<firstID>`，标题 `有 N 封稍后邮件已到期`，正文 `<发件人>：<主题> 等`。
   - `notification_click.go`：扩展 `parseNotificationClickMessageID` 同时支持 `mail-new-` 与 `mail-snooze-` 前缀，复用现有 `notificationClickBridge` 与前端 `openMessageFromNotification`，无需新增事件通道。
4. **Local MCP 零回归**：
   - `mcp_tools.go:531` 继续排除未到期的 `local_snoozed_until != ''` 邮件；到期唤醒清零后自然重新出现在 MCP `get_today_briefing` 口径中。

### 2.5 前端改动方案

1. **纯函数工具（新增 `src/services/snoozePresets.ts` + `snoozePresets.test.ts`）**：
   - `buildSnoozePresets(now: Date)` 返回确定性 RFC3339 预设列表：
     - **今晚 18:00**（本地时间 < 18:00）；若 18:00–20:00 之间改为 **今晚 20:00**；若已过 20:00 则隐藏或显示 **今晚 22:00** / 改为禁用说明；
     - **明早 09:00**（本地时间次日 09:00）；
     - **下周一 09:00**（始终指向严格晚于今天的下一个周一 09:00）；
     - **3 小时后**（对齐 `MenuBarApp.tsx` 既有行为，便于快速推迟）。
   - `formatSnoozeLabel(untilRFC3339: string, now: Date)`：将 RFC3339 格式化为友好中文（如 `今天 18:00` / `明早 09:00` / `12月28日 09:00`）；若遇到未迁移的旧中文字符串则原样回退显示。
   - `validateCustomSnooze(dateStr, timeStr, now)`：校验非空且必须晚于当前时间至少 1 分钟。
2. **轻量弹出选择器（新增 `src/components/SnoozePopover.tsx`）**：
   - 基于既有 `Portal` + `FloatingLayer` + `Z_LAYER`，不引入新弹窗库。
   - 预设项支持 `↑/↓` 移动、`Enter` 确认、`Esc` 关闭并恢复焦点。
   - 「自定义时间…」展开原生 `<input type="date">` 与 `<input type="time">`，底部按钮「设定提醒」。
   - 若邮件当前已处于稍后状态，顶部提供「立即移回收件箱（取消稍后）」。
3. **入口复用（`App.tsx` / `MailListPane.tsx` / `MailDetailPane.tsx` / `TodayBriefingPane.tsx` / `MenuBarApp.tsx`）**：
   - 统一回调签名：`onOpenSnoozePicker(messageId: string, anchorRect?: DOMRect)` 与 `onSnoozeCommit(messageId: string, untilRFC3339: string)`。
   - 按 `L` 键在选中邮件时打开 `SnoozePopover`（居中或锚定在底部操作栏/详情工具条）；**保留菜单栏面板「3 小时后」一键快捷按钮**（同时可右键/悬停展示「明早 09:00」），格式统一走 UTC RFC3339。
   - `MailListPane` 在「稍后处理」视图中，卡片元信息区显示友好唤醒时间胶囊（如 `⏰ 明早 09:00`），容器保持固定高度避免行高跳动。
   - `App.tsx` 监听 `mail:updated` 时，当 `reason === 'snooze-wake'` 静默刷新列表与今日聚焦，避免抢占当前阅读区焦点。

### 2.6 交互、文案、键盘与可访问性

- Toast 文案：`已稍后至「明早 09:00」（到期自动回到收件箱）`、`已取消稍后，已移回收件箱`、`对方已提前回复「<主题>」，已移回收件箱`。
- 键盘：`L` 打开选择器 → `1/2/3/4` 或 `↑/↓` 选择预设 → `Enter` 提交；`Esc` 关闭（优先级高于退出今日聚焦阅读态）。
- 可访问性：`role="dialog"` / `role="menu"`、`aria-label="选择稍后处理时间"`、`aria-invalid` 提示非法自定义时间。

### 2.7 边界与失败降级

- **系统休眠/合盖跨越到期时间**：唤醒后 30s 内首次巡检自动批量回收并合并为 1 条通知，绝不逐封轰炸。
- **自定义时间跨夏令时/时区变更**：存储层一律使用 UTC RFC3339（定长 `Z` 后缀），显示层按当前系统本地时区格式化。
- **非本人邮件判断**：提前回复唤醒需忽略 `sender_email` 等于该账号邮箱的邮件（用户自己从手机发出的回复不应误触发「对方回复」，或可明确说明本阶段仅针对他人回复解除）。
- **通知权限被 macOS 关闭**：静默降级为应用内列表回收 + 今日聚焦 + Toast，不抛错、不影响状态流转。
- **重复/已归档邮件**：已本地归档的邮件不会参与到期唤醒，避免重新把已结项邮件顶回收件箱。
- **只读保护锁**：稍后处理是纯本机状态，账号开启只读模式或暂停同步仍可正常设置与取消稍后。

### 2.8 测试计划与人工验证点

- **后端单测（新增 `mail_snooze_test.go`）**：
  - RFC3339 校验（空串取消、拒绝过去时间、接受带偏移量并规范化为 UTC 定长 `Z` 格式）；
  - 存量旧数据迁移（`'明天上午 09:00'` → 下一本地 09:00 UTC、`ISO` → 定长 `Z`、幂等重复执行不漂移）；
  - 注入 `snoozeNowFn` 测试到期批量唤醒（未到期保留、已归档忽略、多封合并通知参数、未读计数不变）；
  - 提前回复自动解除（同 `conversation_guid` 且晚于 `local_snoozed_set_at` 解除；旧邮件与本人发送不误解除；跨账号同名会话不串扰）；
  - `notification_click_test.go` 增补 `mail-snooze-<id>` 解析用例。
- **前端单测（新增 `src/services/snoozePresets.test.ts`）**：
  - 周五/周日/周一/晚间 21:00/跨月跨年预设计算与 `formatSnoozeLabel` 格式化、旧文案兜底；
  - `validateCustomSnooze` 拦截过去时间与非法输入。
- **人工验证点**：
  1. 选自定义时间（2 分钟后），验证邮件从收件箱消失、出现在「稍后处理」且显示友好唤醒时间；
  2. 到期后无需手动刷新自动回到收件箱与「今日聚焦」，收到 macOS 原生通知且点击可直达该邮件；
  3. 另一端回复一封已稍后邮件并触发同步，验证自动解除稍后；
  4. 菜单栏面板点击推迟与主窗口设稍后格式一致，关闭自动同步（`AutoSyncMinutes=0`）时到期仍可唤醒。

---

## 三、模块 B：Undo Send + 发信前防呆

### 3.1 现状核对（真实代码基线）

| 位置 | 现状事实 | 关键约束 |
| :--- | :--- | :--- |
| `src/components/ComposeDraftModal.tsx:698-819` | 点击发送或 `⌘↵` 后立刻调用 `onSendMail` / `onReplyMail` / `onForwardMail`，无延迟缓冲与误发检测 | 附件路径、内联图 CID、富文本签名转换都在 `handleSend` 内完成 |
| `mail_service_write.go:275-509` | `SendMail` / `ReplyMail` / `ForwardMail` 均同步校验账号暂停与只读锁、`loadOutgoingAttachmentsWithInline`、`resolveDraftAttachmentPayloads`，发送成功后调 `cleanupDraftAfterSend` | 已有草稿附件丢失即中止发送的保护 |
| `mail_dual_transport.go:378-430` | `runEWSDualWrite` 绝不在超时/网络错误后自动切通道重发 | 防重复投递核心基座，必须原样复用 |
| `smtp_client.go:261` | SMTP 正文提交后断连一律按「结果未知」上报，绝不自动重发 | 同上 |
| `src/services/mailClient.ts:884` | 已有 `parseEmailList(raw)` 解析 `to`/`cc`/`bcc` | 可直接复用于外部域名检测 |
| `main.go:153-160` | 已有 `OnBeforeQuit` / `OnQuitCanceled` / `OnQuit` 钩子 | 退出应用时需妥善处理缓冲队列中的待发邮件 |

### 3.2 关键冲突与设计取舍

1. **延迟缓冲放在后端内存队列（而非纯前端 `setTimeout`）**：
   - **理由**：Aura Mail 开启了 `closeToMenuBar` 后主窗口关闭会隐藏常驻后台；后端受控队列不受 WebView 节流/重挂载影响，且能用 Go 互斥锁严格保证 **`queued -> dispatching` 与 `queued -> canceled` 原子互斥**，从根源消除「点撤销的同一毫秒仍发出去了」的竞态。
2. **应用退出 / 崩溃安全（铁线）**：
   - 队列只存本机内存，**不落盘自动续发队列**（避免崩溃重启后几天前忘了的邮件突然自动出站！）。
   - 入队前**先保存/更新对应 `local_drafts` 草稿**（含 `to`/`cc`/`bcc`/`subject`/`body`）。
   - `OnBeforeQuit` 检测到仍有 `queued` 任务时：**立即取消全部未到期任务，保留本地草稿箱记录**，并弹出原生确认框提醒「有 N 封邮件尚在撤销窗口内，已安全保留至草稿箱，不会在退出后发出」（用户也可选择取消退出继续等待发送）。宁可多核对一次，绝不静默偷发。
3. **发信前防呆前置在进入 Undo 窗口之前**：
   - 用户点击发送或 `⌘↵` → 先执行基础校验（收件人/主题/正文/只读锁）→ 再执行两类防呆检测 → 若命中则展示确认浮层（默认焦点放在「返回检查」按钮，防止连按 `Enter` 穿透）→ 用户显式点「仍要发送」后才入队启动倒计时。
4. **外部域名提醒的公共邮箱疲劳控制（取舍）**：
   - 对于企业自定义域名账号（如 `alice@corp.example`），发给任何域名 ≠ `corp.example` 的收件人都视作「外部域名」。
   - 对于公共个人邮箱账号（如 `gmail.com`、`outlook.com`、`hotmail.com`、`live.com`、`icloud.com`、`qq.com`、`163.com`、`126.com`、`foxmail.com`），收件人天然多为不同域；**取舍**：公共邮箱发件账号默认不弹窗拦截外部域名（仅在撰写框轻标提示），避免提醒疲劳；并在「设置 → 隐私与安全」提供开关 `warnExternalRecipients`（默认 `true`）与 `warnMissingAttachment`（默认 `true`）。
5. **Draft-Only 与 MCP 边界**：
   - 延迟发送队列仅由用户在桌面撰写窗口显式触发，不注册为 MCP 工具，AI 模块无任何调用路径。

### 3.3 数据模型与配置

- **配置持久化**：复用 `app_meta` 键 `send_settings`（JSON）：
  ```json
  {
    "undoSendSeconds": 8,
    "warnMissingAttachment": true,
    "warnExternalRecipients": true
  }
  ```
  合法值约束：`undoSendSeconds` 允许 `0`（关闭延迟）、`5`、`8`（默认）、`10`；异常值自动回落 `8`。
- **后端内存队列状态机（新增 `mail_send_queue.go`）**：
  - `PendingSendItem`：`id`（队列令牌 UUID）、`idempotencyKey`（防重键）、`kind`（`send | reply | reply-all | forward`）、`accountId`、`draftId`、`subject`、`toSummary`、`sendAtMs`、`state`（`queued | canceled | dispatching | sent | failed`）、`payload`（原始 `SendMailInput` / `ReplyMailInput` / `ForwardMailInput`）。
  - 短期幂等表：`recentSendKeys map[string]int64`（TTL 10 分钟，记录 `idempotencyKey` 首次入队/派发时刻，超过 10 分钟自动惰性清理），同一 `idempotencyKey` 重复调用直接拒绝返回「该发送请求已提交，请勿重复发送」。
  - **IPC 与事件**：
    - `GetSendSettings()` / `UpdateSendSettings(SendSettings)`
    - `QueueSendMail(EnqueueSendInput) (PendingSendView, error)`（统一承载 `send`/`reply`/`forward` 入队，返回脱敏视图，不含附件二进制）
    - `CancelQueuedSend(queueID string) (CancelSendResult, error)`（原子取消并返回 `cancelled: bool` + 可恢复草稿 ID / 快照；若已进入 `dispatching` 返回 `cancelled: false` 并提示「邮件已进入发送通道，无法撤销」）
    - `SendQueuedNow(queueID string) error`（可选：「立即发送」跳过剩余等待，同样经原子 CAS 进入 `dispatching`）
    - 事件 `mail:send-queue-updated`（推送当前队列状态：`queued`、`sending`、`sent`、`failed`、`canceled` 与中文错误文案）。

### 3.4 发信前防呆规则（纯函数模块 `src/services/sendGuard.ts`）

1. **附件遗漏检测 `detectMissingAttachmentWarning(body, hasAnyAttachment)`**：
   - 当 `hasAnyAttachment === true`（包含新附本地文件 `attachments.length > 0`、续写草稿保留附件 `draftAttachments.length > 0`）直接放行；**注意**：纯内联粘贴截图不视为常规附件文件，可按用户语义保留提示但注明「未添加常规附件（含内联图片）」。
   - **剥离引用与签名**：仅检测用户本次撰写部分（截断 `-- ` 签名分隔符、`^>` 引用行、`--- Original Message ---` / `在 ... 写道：` / `发件人:` 引用块之后的内容），降低回复旧邮件时的误报。
   - **否定词过滤**：跳过「无附件 / 没有附件 / 无需附件 / 暂不附附件 / 不含附件 / no attachment / without attachment」所在分句。
   - **命中词表**：中文（`附件`、`见附`、`详见附`、`随信附`、`已附`、`附上`、`附表`、`附带文档`、`附文件`）、英文词边界（`\b(attached|attachment|attachments|enclosed|enclosing|see attached|find attached)\b`，不区分大小写）。
2. **外部域名收件人检测 `detectExternalRecipientsWarning(senderEmail, toList, ccList, bccList)`**：
   - 提取发件邮箱域名（小写）；若为空或属于常见公共邮箱域集合，返回无弹窗。
   - 汇总 `to`/`cc`/`bcc`（区分来源标签以便提示密送对象也属外部）中域名 ≠ 发件域名的地址，按域名聚合去重（最多展开 5 个域名，超出显示「等 N 个外部域名」）。
   - 支持未来扩展可信伙伴域名白名单（MVP 暂不暴露复杂白名单表单，保持 KISS）。
3. **合并确认文案**：
   - 若同时命中两类风险，在同一个毛玻璃确认条/对话框中分两条列出，提供「返回检查」（默认焦点）与「确认仍要发送」。

### 3.5 前端改动方案

1. **撰写窗口（`ComposeDraftModal.tsx`）**：
   - 发送前调用 `evaluateSendGuards(...)`；若命中显示轻量确认浮层，焦点默认落「返回检查」。
   - 校验通过后：若 `undoSendSeconds > 0`，先保证最新草稿已落库 `local_drafts`（拿到真实 `draftId`），再生成本次 `idempotencyKey`（`crypto.randomUUID()`）调用 `mailClient.queueSendMail(...)`，成功后关闭撰写窗口。
   - **撤销恢复**：当用户点击全局 Undo Toast 的「撤销」按钮时，调用 `cancelQueuedSend(queueID)`；若 `cancelled === true`，立即以原草稿快照重新打开 `ComposeDraftModal`（保留 `to`/`cc`/`bcc`/`subject`/`body`/本地附件路径与内联图引用！**注意**：队列取消时后端应把前端传入的 `attachments`/`inlineAttachments` 元信息一并返回，确保附件不会在撤销后丢失！）。
   - 发送按钮在 `queueing` 状态禁用防连点。
2. **全局 Undo Toast 栈（新增 `src/components/SendQueueToast.tsx`）**：
   - 固定悬浮于主窗口底部居中上方（留足底部安全区，不遮挡阅读区底部操作胶囊）。
   - 显示文案：`正在发送「<主题>」… 7s` + 线性进度条 + **`撤销`** 按钮 + 可选 `立即发送` 按钮。
   - 支持同时排队多封邮件（垂直紧凑堆叠，最多显示 3 条）。
   - 失败/结果未知态：保留可关闭警示条，明确显示原因（如「可能已发出，请先到已发送确认，草稿已保留」）与「打开草稿」按钮。
3. **设置页（`SettingsModal.tsx` →「隐私与安全」或「同步与空间」，建议放「隐私与安全」与防误操作策略归类）**：
   - 新增「发信保护」卡片：撤销发送缓冲时长（`关闭 / 5 秒 / 8 秒 / 10 秒`）、开关「提示可能遗漏附件」、开关「提示收件人含外部域名」。

### 3.6 边界与防重复投递验证要点

- **撤销与到期竞态**：`CancelQueuedSend` 与 timer 回调抢同一把 `s.sendQueueMu`，只有状态为 `queued` 才能转移至 `canceled` 或 `dispatching`；转移完成后释放锁再执行真实网络发信，绝不持锁发网络请求。
- **双击 / IPC 重试**：同一 `idempotencyKey` 仅允许入队并派发 1 次。
- **网络超时 / SMTP 断连（结果未知）**：原样复用 `SendMail` / `ReplyMail` / `ForwardMail` 的报错语义，**队列绝不自动重试**，避免重复发信。
- **缓冲期内账号被切为只读/暂停**：timer 到期真正调用 `SendMail` 时会再次校验 `acc.Paused` 与 `acc.ReadOnlyMode`；失败后保留草稿并推送错误提示。
- **缓冲期内本地附件被移动/删除**：到期读取失败即中止发送、保留草稿并通知用户，绝不静默丢附件发出。

### 3.7 测试计划与人工验证点

- **后端单测（新增 `mail_send_queue_test.go`）**：
  - 使用可注入时钟/fake sender 测试：撤销在到期前命中 → 真实发信次数 = `0` 且附件元信息完整返还；
  - 到期触发 → 真实发信次数 = `1`；
  - 并发竞争测试（`-race`）：10 个 goroutine 同时调 `CancelQueuedSend` 与触发到期 → 发信次数严格 ∈ `{0, 1}` 且与返回 `cancelled` 严格互补；
  - 相同 `idempotencyKey` 重复入队 → 拦截防重；
  - `CancelAllOnQuit()` → 所有 `queued` 转为 `canceled`、草稿未删除；
  - `undoSendSeconds` 配置校验与异常回落。
- **前端单测（新增 `src/services/sendGuard.test.ts`）**：
  - 中文/英文附件提及命中、引用行与签名剥离不误报、否定词不误报、已有附件或草稿附件不报警；
  - 外部域名识别（大小写不敏感、多收件人聚合、`bcc` 外部提示、公共邮箱账号免弹窗）。
- **人工验证点**：
  1. 正文写「请查收附件」不附文件按 `⌘↵`，弹出防呆提示且默认焦点在「返回检查」；
  2. 填写外部域名收件人确认后进入 8s 倒计时 Toast，第 3s 点「撤销」，原撰写窗口完整恢复（含正文与附件），检查「已发送邮件」与服务器无出站；
  3. 再次发送等待倒计时结束，邮件真实送达且仅 1 封；
  4. 倒计时期间直接关主窗口（常驻菜单栏）仍能完成发送；倒计时期间按 `⌘Q` 退出，弹窗提示已保留草稿且未自动发出。

---

## 四、模块 C：列表快捷筛选 + 可选会话聚合

### 4.1 现状核对（真实代码基线）

| 位置 | 现状事实 | 缺口 |
| :--- | :--- | :--- |
| `src/components/MailListPane.tsx:708-747` | 顶部栏仅有标题、数量徽标、`syncHint` 与「智能分类」按钮 | 无「未读 / 有附件 / 星标」快捷筛选芯片，无会话聚合开关 |
| `mail_types.go:288-294` | `MessageListQuery` 仅有 `AccountID`、`FolderID`、`View`、`Limit`、`Offset` | 不支持正交组合 `unread` / `hasAttachments` / `starred` |
| `mail_store_messages.go:1703-1777` | `ListMessages` 单视图 `switch q.View` 过滤，每页 `limit=200` | 若仅前端内存过滤，翻页前会漏掉历史页符合条件的邮件 |
| `mail_store.go:809-959` | `ListConversationMessages` 已按 `conversation_guid`（fallback `conversation_id`）聚合去重 | 详情页已接入 `ThreadMessages`，列表层尚未复用 |
| `workspace_store.go:1-104` | 已提供无凭据 `workspace.json` 原子持久化 | 可直接持久化 `threadGrouping` 偏好开关 |

### 4.2 关键冲突与设计取舍

1. **筛选在 SQL 层执行（搜索结果态走前端纯函数）**：
   - 在 `MessageListQuery` 新增 3 个可选字段（默认 `false`，零破坏）：
     - `UnreadOnly bool` → `AND m.is_read = 0`
     - `HasAttachmentsOnly bool` → `AND m.has_attachments = 1`
     - `StarredOnly bool` → `AND m.local_starred = 1`
   - 搜索态下，已返回的 `localMatches` / `remoteMatches` 直接用纯函数过滤，避免输入筛选芯片触发不必要的远端搜索请求。
   - **冗余视图语义**：在 `unread` 视图下，`未读` 芯片固定高亮且禁取消（或隐藏避免重复）；在 `starred` 视图下同理；在 `drafts` 与 `today` 全宽指挥台隐藏筛选条。
2. **可选会话聚合：默认关闭（平铺列表不变），仅按可靠会话标识折叠**：
   - **重要取舍**：Issue #89 提到「折叠 `Re:` 往来邮件（复用已有 `ConversationID`/`ThreadMessages` 基础）」。若盲目按「去除 `Re:` 后的纯主题」合并，极易把不同人的同名「周报」「请假」「测试」错误混在一起！
   - **策略**：
     1. 首选同账号下 `conversationGuid`（归一化 16 字节，兼容 EWS/EAS 双通道）；
     2. 次选同账号下 `conversationId`（Graph / `imap:<root>`）；
     3. 对两者均为空的孤立邮件（如早期无线程头的邮件），**默认不合并**（保持独立行），绝不跨账号合并，也绝不改动数据库原始 `conversation_guid`。
   - **仅聚合当前已加载的列表集合**：不修改分页总数与 `hasMore` 语义，保证与后端排序、读态同步、撤销逻辑完全一致。
3. **Zero Layout Shift 与克制视觉**：
   - 筛选芯片栏固定高度 `h-9`（`border-b border-black/[0.04]`），与 `MailListPane` 搜索激活条和谐衔接，无图标堆砌。
   - 右侧提供单个极简图标按钮（`MessagesSquare`）：切换「平铺列表 / 按会话聚合」，带 `title` 与 `aria-pressed`。
4. **折叠组的操作语义（防误伤）**：
   - 折叠状态下：
     - 单行点击：选中并打开该会话**最新一封**邮件（详情页复用现有 `ThreadMessages` 脉络条）；
     - 点击代表行右侧会话数徽标（如 `3`）：就地展开/收起组内其余邮件（缩进轻细左竖线展示）；
     - 悬停/键盘单封快捷操作（`E` 归档 / `L` 稍后 / `S` 星标）：仅作用于**当前打开/聚焦的那一封**，防止用户本只想归档最新确认信却把整串历史归档；
     - 右键菜单：当针对折叠组时，额外提供「将该会话全部标为已读 / 本地归档整组（共 N 封）」。
   - **拖拽与多选**：在未展开的组代表行上勾选框默认勾选整组邮件 ID，批量栏如实显示总封数。

### 4.3 前后端改动方案

- **后端（极小改动）**：
  - `mail_types.go`：`MessageListQuery` 新增 `UnreadOnly`、`HasAttachmentsOnly`、`StarredOnly`（均 `omitempty`）。
  - `mail_store_messages.go`：`ListMessages` 拼接对应 `AND` 条件。
  - `mail_store.go`：无需重建表，可选增加轻量索引 `idx_messages_account_folder_att` / 视实测性能决定（当前本地单账号通常几千封，先行不加无谓写入开销索引，待慢查询测试证实后再补）。
  - 跑 `pnpm run mygo:generate` 更新 `mygo.ts`。
- **前端**：
  - 新增纯函数模块 `src/services/threadGrouping.ts`（含 `threadGrouping.test.ts`）：
    - `applyQuickFilters(messages, filters)`（供搜索结果态本地过滤）
    - `groupMessagesByThread(messages)`（返回 `ThreadGroup[]`：按组内最新 `receivedAt` 降序，`hasUnread` / `hasAttachments` / `hasStarred` 汇总状态、`memberCount`、`latest`、`members` 按时间倒序）
    - `flattenVisibleMessageIds(groups, expandedThreadKeys)`（确保 `J/K/↑/↓` 键盘导航严格对齐屏幕可见行，绝不落入隐藏行！）
  - `src/services/workspaceStore.ts`：新增 `threadGrouping: boolean`（默认 `false`）；筛选芯片默认不跨重启持久化（避免用户下次打开以为“邮件丢了”）。
  - `src/components/MailListPane.tsx`：新增固定高度筛选芯片条（`未读`、`有附件`、`星标` + 一键 `清除` + 会话聚合切换图标）；渲染折叠组代表行（固定行高 `h-5` 标题行，悬停操作用绝对定位 `opacity` 叠加，严格保持 Zero Layout Shift）。
  - `src/App.tsx`：维护 `listFilters: { unread: boolean; hasAttachments: boolean; starred: boolean }` 与 `threadGrouping: boolean`，在 `refreshMessages` 查询参数中透传 `unreadOnly` / `hasAttachmentsOnly` / `starredOnly`；键盘 `J/K` 与 `Shift` 区间选择复用 `flattenVisibleMessageIds`。

### 4.4 交互、键盘与可访问性

- 筛选芯片：`role="group"`、`aria-label="快捷筛选"`；每个芯片为 `<button aria-pressed={active}>`。
- 会话折叠徽标：`aria-expanded={isExpanded}`、`aria-label="展开会话往来，共 N 封"`，点击阻止冒泡不触发整行切换。
- 空态：当启用筛选芯片且结果为空时，给出针对性空态文案「当前筛选条件下没有匹配邮件」+ **`清除筛选`** 按钮（而不是误导为「邮箱为空」）。
- 切换账号或文件夹：默认保留当前筛选芯片（或提供清晰可见的高亮态 + `清除` 按钮）；若用户在搜索态开启筛选，退出搜索后仍清晰可见。

### 4.5 测试计划与人工验证点

- **后端单测（`mail_store_messages` 相关测试）**：
  - 组合测试：`UnreadOnly`、`HasAttachmentsOnly`、`StarredOnly` 单选及两两/三者 AND 组合；验证与 `archived` / `snoozed` / `folder` / `accountId='all'` 叠加无误且排除 `remote-search`。
- **前端单测（新增 `src/services/threadGrouping.test.ts`）**：
  - 按 `conversationGuid` 跨协议归并、回退 `conversationId`、无会话 ID 不误合（同名主题「周报」保持独立）；
  - 跨账号隔离（同 `conversationId` 不同 `accountId` 不合并）；
  - 汇总标志位（组内任一未读/附件/星标正确冒泡到代表行）；
  - `flattenVisibleMessageIds` 在折叠/展开态与 `J/K` 游标移动结果一致。
- **人工验证点**：
  1. 在收件箱依次点「未读」「有附件」「星标」组合与取消，验证计数与翻页一致，无布局抖动；
  2. 空结果态点击「清除筛选」立即恢复；
  3. 开启会话聚合，验证 `Re:` 往来折叠为 1 行且徽标正确；展开后点击历史邮件与详情页 `ThreadMessages` 衔接一致；
  4. 重启应用确认会话聚合偏好已保留，而筛选芯片重置防止“邮件看似消失”；验证主题、文字缩放与既有 `⌘1~⌘7` / `J/K/E/L/S` 无回归。

---

## 五、PR 拆分建议、依赖与验证矩阵

建议按 **4 个小 PR**（各自对应子 Issue）依次推进，每个 PR 保持单一职责、改动可控、可独立回滚：

| PR 编号 | 对应子 Issue / 范围 | 主要改动文件（预估） | 依赖 | 是否含 DB 迁移 |
| :--- | :--- | :--- | :--- | :---: |
| **PR-S2-1** | **A. 真·稍后处理**（RFC3339 + 迁移 + 后台巡检 + 提前回复唤醒 + 通知直达 + 选择器） | `mail_store.go`、`mail_store_cache.go`、`mail_snooze.go`、`mail_service.go`、`mail_service_local.go`、`mail_service_sync.go`、`mail_push.go`、`mail_imap.go`、`notification_click.go`、`mail_snooze_test.go`、`notification_click_test.go`、`mygo.ts`、`src/services/snoozePresets.ts(.test.ts)`、`src/components/SnoozePopover.tsx`、`src/App.tsx`、`src/components/MailListPane.tsx`、`src/menubar/MenuBarApp.tsx` | 无 | ✅ 幂等补列 + 部分索引 + `app_meta` 一次性标记 |
| **PR-S2-2** | **B1. 发信前防呆**（附件遗漏 + 外部域名提醒 + 纯函数单测） | `src/services/sendGuard.ts(.test.ts)`、`src/components/ComposeDraftModal.tsx`、`src/components/SettingsModal.tsx`（若含独立开关则同步后端 `send_settings`；否则可先放 `workspace.json` 并由 PR-S2-3 统一收口） | 无（可与 S2-1 并行） | ❌ 否 |
| **PR-S2-3** | **B2. Undo Send 延迟发送缓冲队列**（后端受控队列 + 幂等防重 + 退出保护 + 全局 Toast） | `mail_send_queue.go`、`mail_send_queue_test.go`、`mail_types.go`、`mail_store.go`（`send_settings`）、`main.go`（`OnBeforeQuit`）、`mygo.ts`、`src/components/SendQueueToast.tsx`、`src/components/ComposeDraftModal.tsx`、`src/components/SettingsModal.tsx`、`src/App.tsx` | 建议接在 PR-S2-2 之后 | ❌ 否（仅复用 `app_meta` 键 `send_settings`） |
| **PR-S2-4** | **C. 列表快捷筛选 + 可选会话聚合** | `mail_types.go`、`mail_store_messages.go`、`mygo.ts`、`src/services/threadGrouping.ts(.test.ts)`、`src/services/workspaceStore.ts`、`src/components/MailListPane.tsx`、`src/App.tsx` | 无（可与前序并行，合并前处理 `MailListPane.tsx` / `App.tsx` 轻冲突） | ❌ 否 |

> 同步门禁提醒：各 PR 新增的 `src/services/*.test.ts` 文件必须同步追加到 `package.json` 的 `scripts.test:selection`，确保 CI 前端单元测试门禁真实覆盖。

### 每个 PR 的通用验证命令

```bash
go vet ./...
go test -race -count=1 ./...
pnpm run test:selection
pnpm build
git diff --check
```

若改动涉及 Go ↔ TypeScript IPC 签名或 `main.go` 桌面钩子，额外执行：

```bash
pnpm run mygo:generate
pnpm run mygo:build
```

---

## 六、风险与回滚策略

| 风险 | 影响 | 缓解措施 | 回滚方式 |
| :--- | :--- | :--- | :--- |
| 旧库 `'明天上午 09:00'` 迁移后与用户预期唤醒时刻偏差数小时 | 少数历史稍后邮件提前或延后一次唤醒 | 迁移幂等且仅将无法解析的旧文案统一映射至「下一个本地 09:00 UTC」，不丢邮件、不误归档 | `git revert <PR-S2-1>`；增量列 `local_snoozed_set_at` 保持兼容默认 `0`，无需回删列 |
| Undo Send 并发取消与到期竞态导致重复发送或假撤销 | 高（影响信任底线） | 互斥锁内原子状态机 `queued -> canceled \| dispatching` + `idempotencyKey` 去重 + `-race` 压测 + 绝不持锁发网络请求 | `git revert <PR-S2-3>`，立刻恢复原有同步发送路径 |
| 应用退出时待发队列被丢失 | 中（用户以为已发） | 入队前强制先存 `local_drafts`，`OnBeforeQuit` 拦截并明确告知已保留草稿，绝不静默后台偷发 | 同上 |
| 附件遗漏 / 外部域名防呆误报过高引起疲劳 | 中 | 剥离引用与签名、过滤否定分句；公共邮箱发件账号免外部域弹窗；两类开关均可独立关闭 | `git revert <PR-S2-2>` 或用户直接关闭开关 |
| 会话聚合导致键盘导航跳错或误归档整组 | 中 | 严格 `flattenVisibleMessageIds` 同步可见行；默认平铺关闭；单行快捷键仅作用于当前单封 | 关闭聚合开关或 `git revert <PR-S2-4>` |
