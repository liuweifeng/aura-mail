# 012 — Step 1 工程整备与门面同步方案（#85 / #86）

- 关联 Issue：`#85`（CI 前端测试门禁 + 前端死代码清理）、`#86`（README 与 `site/index.html` 同步至 `v0.5.3`）
- 基线提交：`e236cb9`（tag `v0.5.3`）
- 目标范围：**仅规划，不修改业务代码**；后续按 2 个独立 PR 落地实施（PR 1 对应 `#85`，PR 2 对应 `#86`）。
- 规范对齐：已核对 `AGENTS.md`（仓库无 `GEMINI.md`）、`.github/workflows/ci.yml`、`.github/workflows/pages.yml`、`package.json`、`go.mod`、`tsconfig.json`、`CHANGELOG.md`、`docs/ARCHITECTURE.md`、`README.md`、`site/index.html` 及对应源码实现。

---

## 一、背景与总体原则

在进入下一阶段功能开发前，完成一次低风险工程整备与公开门面同步：

1. **补齐测试门禁（`#85`）**：消除 `.github/workflows/ci.yml` 未执行前端单测、`package.json` `test:selection` 漏掉 `src/services/recipientAddress.test.ts` 的盲区，并清理 7 个零引用早期原型文件（共 `3,611` 行）。
2. **同步公开门面（`#86`）**：使 `README.md` 与官网新手指南 `site/index.html` 准确反映 `v0.5.3` 已发布能力与最新代码结构（含 `#69` 核心 Go 文件拆分），消除过期表述与功能遗漏。
3. **严格边界约束**：
   - 不顺手重构其它组件或脚本，不改变任何业务行为；
   - 保持 `README.md` 顶部全部现有徽章与 `MITNC-1.0` 许可证声明不变；
   - 不写入未发布能力（如 Local MCP 的 `stdio` 桥接）、内部开发流程或个人敏感信息，所有示例保持虚构匿名数据；
   - 仅以当前代码与 `CHANGELOG.md`（`<= v0.5.3`）为事实依据，杜绝“即将支持”式虚假表述。

---

## 二、PR 1 方案：Issue #85 — CI 前端测试门禁与 7 个死文件清理

### 2.1 `test:selection` 遗漏测试文件核实

经 `find src -name '*.test.*' | sort` 核实，当前仓库 `src/` 下共有 **7 个**前端单元测试文件（全部位于 `src/services/`，仅使用 Node 内置 `node:test` 与 `node:assert/strict`，无第三方测试依赖）：

| 序号 | 文件路径 | 当前是否在 `test:selection` | 实测用例数 |
| :--- | :--- | :---: | :---: |
| 1 | `src/services/listSelection.test.ts` | ✅ 是 | 已包含在 77 项内 |
| 2 | `src/services/contactSearch.test.ts` | ✅ 是 | 已包含在 77 项内 |
| 3 | `src/services/progressiveDisclosure.test.ts` | ✅ 是 | 已包含在 77 项内 |
| 4 | `src/services/menubarHelpers.test.ts` | ✅ 是 | 已包含在 77 项内 |
| 5 | `src/services/todayWorkbench.test.ts` | ✅ 是 | 已包含在 77 项内 |
| 6 | `src/services/composeAISubject.test.ts` | ✅ 是 | 已包含在 77 项内 |
| 7 | `src/services/recipientAddress.test.ts` | ❌ **遗漏** | 5 项 |

**关键发现**：
- `tsconfig.json` 配置了 `"exclude": ["src/**/*.test.ts"]`，因此 `pnpm build`（`tsc -b && vite build`）既不运行也不类型检查 `.test.ts` 文件；如果 CI 不跑前端单测，前端核心决策/归属/收件人校验逻辑完全没有自动化门禁。
- 本机实测（Node `v26.15.1`、`pnpm 12.30.1`）：现有 `test:selection` 6 个文件 `77/77` 通过，`node --experimental-strip-types --test src/services/recipientAddress.test.ts` `5/5` 通过；补全后合计 **7 个文件、82 项测试**。

**改动方案（`package.json`）**：
- 在 `scripts.test:selection` 末尾补齐 `src/services/recipientAddress.test.ts`：
  ```json
  "test:selection": "node --experimental-strip-types --test src/services/listSelection.test.ts src/services/contactSearch.test.ts src/services/progressiveDisclosure.test.ts src/services/menubarHelpers.test.ts src/services/todayWorkbench.test.ts src/services/composeAISubject.test.ts src/services/recipientAddress.test.ts"
  ```
- **决策说明**：保持 `test:selection` 脚本名与显式文件列表最小改动，不引入 Vitest/Jest 或改变其他脚本；未来测试数量显著增多时再另开 Issue 讨论通配发现与 `.test.ts` 类型检查。

### 2.2 CI 工作流补齐前端测试步骤（`.github/workflows/ci.yml`）

现状核查：
- Runner：`ubuntu-latest`，`timeout-minutes: 15`
- 工具链：Go 按 `go.mod`（`go 1.27.3`）、`pnpm/action-setup@v6` 固定 `version: 10`、`actions/setup-node@v7` 固定 `node-version: 24`（`cache: pnpm`）
- 现有执行顺序：`pnpm install --frozen-lockfile` → `go vet ./...` → `go test -race -count=1 ./...` → `pnpm build`
- 兼容性说明：Node 24 原生支持 `node --experimental-strip-types --test`（CI 日志可能打印 ExperimentalWarning，属预期行为，不影响退出码）。

**改动方案（`.github/workflows/ci.yml`）**：
在 `pnpm build` 之前（或紧随其后，建议放在 `go test` 之后、`pnpm build` 之前，使单测失败更早反馈且与 Go 校验→前端单测→前端构建的层次一致）新增 1 个步骤，直接复用 `pnpm run test:selection` 作为唯一真相源：

```yaml
      - name: 运行前端单元测试
        run: pnpm run test:selection
```

调整后的 `verify` job 步骤顺序：
1. 检出代码（`actions/checkout@v7`）
2. 安装 Go（`go-version-file: go.mod`）
3. 安装 pnpm（`version: 10`）
4. 安装 Node.js（`node-version: 24`）
5. 安装前端依赖（`pnpm install --frozen-lockfile`）
6. Go 静态检查（`go vet ./...`）
7. 运行 Go 单元测试（`go test -race -count=1 ./...`）
8. 运行前端单元测试（`pnpm run test:selection`）← **新增**
9. 前端类型校验与生产构建（`pnpm build`）

> 注：保持 `paths-ignore`、`concurrency`、Node 24、pnpm 10、Action 版本不变；**不**改动 `release.yml` 与 `pages.yml`（Issue #85 仅要求 CI 门禁，避免扩大变更范围；如需 `release.yml` 同步跑 `test:selection` 可作为后续独立优化）。

### 2.3 7 个死文件零引用核实与删除范围

**检查命令**：
```bash
# 1. 行数统计
wc -l src/components/ClassicListView.tsx src/components/EmailReader.tsx \
  src/components/Sidebar.tsx src/components/TodayBriefingView.tsx \
  src/components/AISettingsModal.tsx src/components/CommandBarModal.tsx \
  src/data/mockData.ts

# 2. 全仓检索（排除待删文件自身）
git grep -nE 'ClassicListView|EmailReader|TodayBriefingView|AISettingsModal|CommandBarModal|mockData|components/Sidebar' -- \
  ':!src/components/ClassicListView.tsx' ':!src/components/EmailReader.tsx' \
  ':!src/components/Sidebar.tsx' ':!src/components/TodayBriefingView.tsx' \
  ':!src/components/AISettingsModal.tsx' ':!src/components/CommandBarModal.tsx' \
  ':!src/data/mockData.ts'

# 3. 检索动态导入
git grep -nE 'import\(|require\(' src/
```

**核实结果**：

| 文件路径 | 行数 | 非自身引用（代码/配置/测试） | 历史文档提及 | 结论 |
| :--- | ---: | :--- | :--- | :--- |
| `src/components/ClassicListView.tsx` | 191 | 零引用 | 无 | 可安全删除 |
| `src/components/EmailReader.tsx` | 506 | 零引用 | 无 | 可安全删除 |
| `src/components/Sidebar.tsx` | 353 | 零引用（全仓 `Sidebar` 命中均为 `MailSidebar.tsx` / `SidebarView`） | 无 | 可安全删除 |
| `src/components/TodayBriefingView.tsx` | 454 | 零引用 | 无 | 可安全删除 |
| `src/components/AISettingsModal.tsx` | 1,122 | 零引用 | `docs/plans/004-context-menu-and-floating-layers.md:16`（历史记录，不改） | 可安全删除 |
| `src/components/CommandBarModal.tsx` | 238 | 零引用 | 同上（历史记录，不改） | 可安全删除 |
| `src/data/mockData.ts` | 747 | 零引用 | 无 | 可安全删除 |
| **合计** | **3,611** | **零动态导入、零源码/测试引用** | 仅 1 处历史 plan 归档 | **全部删除** |

**边界说明**：
- 使用 `git rm` 仅删除上述 7 个文件；若 `src/data/` 成为空目录，Git 会自动不再追踪（无需额外提交 `.gitkeep`）。
- 删除后**不**清理 `src/types.ts` 或其他可能仍被保留类型/样式间接引用的代码（除非 `pnpm build` 报错，否则保持零范围蔓延）。
- **明确不做的事**：不重命名/拆分现存组件、不重构 `App.tsx` / `SettingsModal.tsx`、不修改 `docs/plans/004-*.md` 历史记录、不改动 `tsconfig.json`。

---

## 三、PR 2 方案：Issue #86 — README 与官网 `site/index.html` 同步至 `v0.5.3`

### 3.1 必须同步的核心能力事实核对表（基于代码与 `CHANGELOG.md`）

以下能力均已在 `v0.5.3` 及之前版本正式发布并经过源码核实：

| 能力 | 引入版本 | 代码核实事实要点（供 README / site 引用） | 禁写/注意事项 |
| :--- | :--- | :--- | :--- |
| **阅读翻译（译成简体中文）** | `v0.3.4` / `v0.3.5` | 按钮位于阅读区收件时间下方、与地址区末行对齐；自动识别源语言译成简体中文；HTML 邮件只翻译可见文字并保留排版/样式/图片/链接（按整句合并行内文字，数字金额写法保真，忽略隐藏文字）；已是简体中文时不调用模型；译文仅在本地阅读，不改列表标题、服务器邮件及回复/转发内容；复用已配置 AI 引擎。 | 不夸大为“支持任意多语互译”——当前目标语言固定为简体中文。 |
| **macOS 顶部菜单栏 AI 简报（Ambient Inbox）** | `v0.4.0` / `v0.4.1` | 顶部状态栏常驻单色模板图标与可配置数字徽标（`action` / `unread` / `none`，AI 未启用时回退收件箱未读数）；左键打开原生 `NSPopover` 面板，0ms 展示收件未读、待你行动、超期跟进、已折叠四格状态与指纹缓存的 AI 全局概览及 Top 行动建议；右键弹出快捷菜单；支持就地完成/稍后、一键批量归档低噪通知、唤起主窗口定位或开草稿（Draft-Only）；关闭主窗口默认隐藏常驻菜单栏继续同步；相关开关位于 **「设置 → 同步与空间」**（含图标显示、关闭主窗口常驻、新邮件自动更新 AI 概览、开机自动启动）。 | 注意代码实际设置页标签名是 **「设置 → 同步与空间」**（`SettingsModal.tsx:374`），勿写成旧名「同步与缓存」。 |
| **全宽「今日聚焦」双列 AI 指挥台** | `v0.4.0` | 未选中具体邮件时铺满中右全宽，居中态势 Hero + 7/5 双列网格呈现与菜单栏同源的 AI 全局概览、下一步行动建议、待你行动、超期跟进雷达与噪音折叠简报；单账号视图隔离展示防止跨账号串号；点击卡片平滑进入分栏阅读，按 `Esc`（尊重弹窗/查找栏/搜索框优先级）或点击「全景工作台」一键返回。 | 如无新截图，文字与旧图共存需加简洁图注或保持客观描述，勿伪造截图内容。 |
| **TypeSafe 决策模型预设与环境变量预填** | `v0.4.3` | 「设置 → AI 助手 → 邮件智能分类服务」内置 **「TypeSafe 官方」** 与 **「本机 / 内网服务」** 预设；支持通过 `TYPESAFE_API_KEY` 与 `AURA_DECISION_*`（`PROVIDER` / `ENDPOINT` / `MODEL` / `KEY` / `API_KEY`）保守预填；环境变量仅预填，绝不静默开启 AI 助手或关闭「仅限本机与公司内网」；环境变量 Key 不落盘 SQLite、不写钥匙串、不回显前端；切换端点/预设且未提供新 Key 时不跨服务复用旧钥匙串密钥。 | 不要写未内置的第三方决策供应商环境变量。 |
| **离线/弱网幂等状态写回队列（Outbox）** | `v0.4.3` | SQLite 增量表 `pending_status_writes`，严格仅限**已读/未读、星标、分类标签**三类幂等状态；按 `(message_id, field)` 幂等合并覆盖与指数退避（首次失败立即可补写，后续 `30s → 1m → 2m → 5m → 10m → 15m`，上限 12 次），在同步、实时推送及后台 30s 巡检时自动补写；切换只读保护锁时立即清空待写回队列，防止越权回写。 | 明确**不包含**发信、回复、转发、删除、移动、改目录等高风险操作（避免误导为“离线也能发信”）。 |
| **Local MCP Server（本机受控邮件上下文网关）** | `v0.5.0` | 纯 Go 实现 Streamable HTTP（`http://127.0.0.1:<port>/mcp`，默认端口 `41327`，严禁绑定 `0.0.0.0`）；强校验 `Host`、拒绝任意 `Origin` 头、常量时间校验钥匙串 Bearer 密钥、1MB 请求体上限、一键密钥轮换；总开关与账号级授权均默认关闭；注册 `list_accounts`、`get_today_briefing`、`search_messages`、`read_message`、`create_draft`、`create_reply_draft` 6 个工具与 `aura://today/briefing`、`aura://mail/{messageId}` 2 个只读资源；**永久 Draft-Only**（仅写本地草稿，无发信/删信/移信工具）；默认只暴露附件元信息，开启 `readAttachments` 后仅限受控目录内已下载纯文本小附件（`.txt/.md/.json/.csv/.log`，≤64KB）；HR/薪资敏感邮件双层拦截、确定性本地 PII 预脱敏、`<untrusted_email_content>` 边界包裹、审计日志滚动保留最近 500 条；「设置 → MCP 与 Agent」支持一键复制 **通用 JSON / Claude Code CLI / Codex TOML**（界面不常驻明文密钥）；阅读区「⋯ 更多」可复制 MCP 引用。 | **严禁**把 `stdio` 桥接写成已支持或“即将支持”；严禁在示例中放入真实令牌或邮箱。 |
| **AI 拟稿同时生成邮件标题** | `v0.5.3` | 撰写弹窗「✦ AI 辅助」入口（`⌘J`）支持「扩写草稿」返回并填入「标题 + 正文」；「润色正文」保留已有标题，标题为空时给出建议；用户已填标题或回复/转发 `Re:` / `Fwd:` 标题绝不被覆盖；自动清洗标题（单行、去「主题：」前缀与引号、按长度截断），异常安全降级不破坏已有正文。 | 注意按钮现名是 **「✦ AI 辅助」**（不是旧文案「AI 撰稿」）。 |
| **应用内自动更新与决策模型熔断** | `v0.3.0` / `v0.3.1` / `v0.3.3` / `v0.4.1` | 「设置 → 软件更新」支持从 GitHub Releases 自动检查、下载安装并重启（Ed25519 签名校验，失败保留旧版；下载/重启按钮置顶首屏），原生菜单含「检查更新…」；分类决策服务不可达时自动熔断指数退避（30s→15m）并支持手动穿透重试（鉴权/配置错误不熔断）。 | 顺带补齐 README 与 site，避免用户以为只能手动下载覆盖。 |
| **侧栏未读角标与读态对账 / 通用 IMAP** | `v0.2.0` / `v0.5.2` | 统一账户、文件夹与收件箱聚合角标与跨协议读态对账；`site/index.html` 需补齐通用 IMAP / SMTP 邮箱接入 Tab（此前漏掉，仍停留在“4 种方式”）。 | 仅据实写当前已支持的认证/协议。 |

### 3.2 `README.md` 更新清单

1. **保持不变的部分**：
   - 顶部全部 8 枚徽章（Docs / macOS / CI / Release / Downloads / Go 1.27+ / React 19 / License: MITNC-1.0）原样保留；
   - 底部 `## License` 章节（MITNC-1.0 source-available 说明与链接）原样保留；
   - 现有截图引用 `./docs/screenshots/01..05.png` 与所有已有文档链接（经核实全部存在，无死链）保留。
2. **「核心特性」更新**：
   - 第 1 节（多协议邮件引擎）：补充 **离线/弱网幂等状态写回队列（Outbox）**（仅限已读/星标/分类，指数退避，只读锁清空）与 **跨协议读态对账与未读角标汇总**；
   - 第 2 节（今日聚焦 & AI 邮件助手）：
     - 将「今日聚焦工作台」扩展为 **全宽「今日聚焦」双列 AI 指挥台**（未选邮件铺满全宽、同源概览与行动建议、单账号隔离、`Esc` 返回）+ **渐进式信息展示**；
     - 补充 **阅读翻译（自动识别语言译成简体中文，保留 HTML 排版、仅本地阅读）**；
     - 补充 **AI 拟稿同时生成邮件标题**（扩写给标题+正文，润色仅空标题时建议，不覆盖已有标题或 `Re:`/`Fwd:`）；
     - 补充 **TypeSafe 决策预设与保守环境变量预填**（`TypeSafe 官方` / `本机 / 内网服务`，`TYPESAFE_API_KEY` 与 `AURA_DECISION_*` 不静默开启/不落盘）与 **决策服务不可达熔断退避**；
   - 第 3 节（Apple 原生通透美学与全键盘审阅流）：
     - 补充 **macOS 顶部菜单栏 AI 简报（Ambient Inbox）**（徽标模式、原生毛玻璃面板、就地完成/稍后/批量归档、关闭窗口常驻后台）；
     - 补充 **应用内自动更新**（Ed25519 签名校验、失败保留旧版）；
     - 快捷键补充 `⌘J`（切换 AI 辅助条）、`⌘F`（正文查找）与全宽工作台 `Esc` 返回说明。
   - **新增第 4 节：Local MCP Server（本机受控上下文网关，可选）**：简明交代 `127.0.0.1:41327/mcp` 默认关闭、6 个工具与 2 个只读资源、永久 Draft-Only、HR/薪资双层拦截、本地 PII 预脱敏与 `<untrusted_email_content>` 包裹、审计日志滚动 500 条及「设置 → MCP 与 Agent」三种一键复制格式（通用 JSON / Claude Code CLI / Codex TOML）。
3. **「快速配置」与「本地开发与构建」更新**：
   - 环境要求将 `Node.js 22+` 同步更新为 `Node.js 24+`（或 `Node.js 22.6+，CI 使用 Node.js 24`）以对齐 `ci.yml`；
   - 常用命令补充 `pnpm run test:selection`（运行前端单元测试，PR #1 完成后覆盖 7 个文件 / 82 项用例）。
4. **「项目结构」树同步（对齐 `#69` 拆分与新增模块）**：
   补齐当前仓库根目录下缺失的核心 Go 文件与前端目录说明：
   - `mail_service.go` + `#69` 拆分文件：`mail_service_detail.go`（L2 正文与 L3 附件）、`mail_service_local.go`（搜索/本地状态/草稿/缓存清理）、`mail_service_sync.go`（L0/L1 同步/双通道/EAS 自愈）、`mail_service_write.go`（发送/回复/转发/软删除/移动）；
   - `mail_store.go` + `#69` 拆分文件：`mail_store_cache.go`（本地状态/正文 LRU/附件/搜索/本地草稿）、`mail_store_folders.go`（L0 目录与双通道映射）、`mail_store_helpers.go`（扫描/收件人补全/头像/AI 元数据）、`mail_store_imap.go`（IMAP 对账）、`mail_store_messages.go`（L1 元数据/EAS 代次）、`mail_store_unread.go`（事务内未读数与原子迁移）；
   - 其余核心 Go 文件：`exchange.go`（共享协议辅助）、`mail_outbox.go`（离线幂等状态写回队列）、`mail_unread_observation.go`（跨协议未读观测口径）、`ai_breaker.go`（决策模型熔断退避）、`ai_translate.go`（简体中文阅读翻译）、`ai_menubar_overview.go`（菜单栏与全宽工作台同源 AI 概览）、`menubar.go`（顶部菜单栏图标与 NSPopover 生命周期）、`mcp_config.go` / `mcp_redact.go` / `mcp_server.go` / `mcp_tools.go`（Local MCP Server）、`update_service.go`（Ed25519 签名自动更新）、`context_menu.go`（原生右键菜单集成）、`notification_click.go`（通知点击直达邮件）、`workspace_store.go`（本地工作区偏好持久化）；
   - `src/`：`menubar/`（顶部菜单栏 `MenuBarApp.tsx`）、`hooks/`（快捷键提示、分栏宽度、滚动选中与自动更新 Hook）、`services/`（IPC 适配、选区/联系人/渐进式披露/菜单栏/全宽工作台/收件人/AI 标题等纯函数模块与单元测试）。
   - 同时确认 `README.md` 不再保留指向已删 7 个原型文件的任何描述（当前本就没有）。

### 3.3 `site/index.html` 更新清单

> 核查说明：`site/index.html` 中的 `./assets/screenshots/*.png` 与 `./assets/icon.png` 在源码目录 `site/` 下不存在，而是由 `.github/workflows/pages.yml` 在部署时从 `docs/screenshots/` 与 `resources/icon.png` 复制到 `_site/assets/`。**不是死链，严禁修改这些路径或重复复制图片到 `site/`。**
> 兼容性说明：新增章节保持 `data-searchable`、Tab 使用 `[data-tabs]` + `data-target`、代码块用 `.code-block > .copy-btn + pre`，即可完整复用现有 `site/app.js` 与 `site/style.css`，**无需改动 `style.css` 或 `app.js`**。

逐段修改点：

1. **顶部许可一致性修正（第 185 行）**：
   - 将 `Aura Mail 作为个人免费开源项目` 修正为 `Aura Mail 作为免费源码可用项目（MITNC-1.0）`，与 Hero 徽章、`footer` 及 `v0.5.1` 保持完全一致。
2. **「01 · 一分钟读懂」（`#intro`）**：
   - 在现有 3 张卡片文案中自然融入「全宽今日聚焦指挥台」与「顶部菜单栏随时扫一眼（Ambient Inbox）」概念，补充「阅读外语邮件一键译成简体中文」。
3. **「03 · 功能一览」（`#features`）**：
   - 卡片 1（今日聚焦）：更新为「全宽双列 AI 指挥台」（未选中邮件铺满全宽，点卡片进入分栏阅读，按 `Esc` 返回全景）；
   - 卡片 3（撰信）：将旧文案 `点「AI 撰稿」` 更新为 `点「✦ AI 辅助」（或按 ⌘J）`，并说明扩写时会同时生成邮件标题，润色仅在标题为空时建议，不会覆盖你已填的标题或 `Re:`/`Fwd:`；
   - 「还有哪些贴心的日常细节？」网格补充 3~4 张等距通俗卡片：
     - **🌐 一键译成简体中文**（保留 HTML 排版与图片，只用于本地阅读，不改动原信和回复）；
     - **🧭 顶部菜单栏 AI 简报**（常驻状态栏，左键开毛玻璃简报面板，支持就地完成/稍后/批量归档；在「设置 → 同步与空间」调整徽标与后台常驻）；
     - **📶 断网改状态自动补写**（断网/弱网时标已读、星标、分类先记本地，恢复后自动补写；发信与删除不自动补写防误操作）；
     - **🔄 应用内自动更新**（签名校验，检测到新版本后下载按钮置顶，失败保留旧版可继续用）。
4. **「04 · 效率秘籍」（`#shortcuts`）**：
   - 补充 `⌘J`（撰写弹窗展开/收起 AI 辅助条）、`Esc`（全宽今日聚焦下从分栏阅读返回全景工作台，同时保留关闭弹窗/退出搜索优先级）及 `⌘1/⌘2/⌘3` 说明（如核对 `MailSidebar.tsx` 一致后一并写入）。
5. **「05 · 接入邮箱」（`#setup-mail`）**：
   - 标题从 `4 种方式选一种` 改为 `5 种方式选一种`，新增第 5 个 Tab：**⑤ 通用邮箱（IMAP / SMTP）**，说明密码/授权码及 Gmail / Outlook 网页授权（XOAUTH2）、仅支持 TLS / STARTTLS 加密连接。
6. **「06 · 配置 AI 助手」（`#setup-ai`）**：
   - 在「两个 AI 能力分别做什么？」表格与说明中补齐 **TypeSafe 决策预设**：支持「TypeSafe 官方」与「本机 / 内网服务」一键填入，以及环境变量 `TYPESAFE_API_KEY` / `AURA_DECISION_*` 仅作保守预填（不自动开启 AI、不关闭内网隔离、不落盘明文）；补充「服务连不上时自动暂停重试，点手动重试随时恢复」。
7. **新增章节「07 · 连接本机 AI 工具（MCP，可选）」（`#setup-mcp`）**：
   - 在左侧 `.sidebar` 对应位置增加锚点 `<a class="nav-link" href="#setup-mcp">连接本机 Agent（MCP）</a>`；
   - 后续原 `07 隐私与安全` 顺延编号为 `08`，原 `08 常见问题` 顺延为 `09`（保持 `id="privacy"` / `id="faq"` 不变，防止外部锚点失效）；
   - 内容用零基础语言说明：默认关闭、入口在「设置 → MCP 与 Agent」、仅限本机 `127.0.0.1:41327`、授权哪些账号就能看哪些账号、支持一键复制通用 JSON / Claude Code CLI / Codex TOML 配置（界面不常驻明文密钥）、只能读与创建本地草稿（绝不能发信/删信/移信）、默认不读附件内容（开启后仅限已下载纯文本小附件）、自动脱敏手机号/身份证/银行卡/密钥并双层拦截 HR/薪资敏感邮件、阅读区「⋯ 更多」可复制单封 MCP 引用。
8. **「08 · 隐私与安全」（`#privacy`）与「09 · 常见问题 FAQ」（`#faq`）**：
   - FAQ 新增 2~3 条高频问题：菜单栏关窗口后程序去哪了（点菜单栏图标恢复，`⌘Q` 彻底退出，或在「设置 → 同步与空间」关闭常驻）、断网时点已读/星标会不会丢（会进离线待同步队列，联网自动补写）、MCP 开启后 Agent 能不能帮我发邮件/看薪资邮件（不能，永久仅限本地草稿且双层拦截 HR/薪资）。
   - FAQ 核对并确认链接全部有效（GitHub Issues、Security Advisory、Releases、LICENSE）。

---

## 四、实施拆分、验证命令与人工验证点

建议严格拆分为 **2 个独立 PR**（分支各自从 `main` 拉出，互不阻塞，可并行或先后合并）：

| PR | 关联 Issue | 涉及文件 | 是否触发 CI | 是否触发 Pages 部署 |
| :--- | :--- | :--- | :---: | :---: |
| **PR 1** | `#85` | `.github/workflows/ci.yml`、`package.json`、删除 7 个死文件 | ✅ 是 | ❌ 否 |
| **PR 2** | `#86` | `README.md`、`site/index.html` | ❌ 否（`paths-ignore`） | ✅ 是（合并 `main` 后自动部署） |

### PR 1（Issue #85）验证清单
- **自动化验证命令**：
  ```bash
  pnpm run test:selection        # 确认 7 个文件、82 项测试全部 pass（含 recipientAddress.test.ts）
  pnpm build                     # tsc -b && vite build 0 报错
  go vet ./...                   # 0 报错
  go test -race -count=1 ./...   # 0 报错
  git grep -nE 'ClassicListView|EmailReader|TodayBriefingView|AISettingsModal|CommandBarModal|mockData|components/Sidebar' -- ':!docs/plans' ':!CHANGELOG.md'  # 预期无输出
  ```
- **人工验证点**：
  1. 在 GitHub PR Checks 页面确认新增步骤「运行前端单元测试」真实执行并输出 7 个测试文件、82 项通过日志；
  2. 确认 `git diff --stat` 仅包含 `ci.yml`、`package.json` 与 7 个文件删除，无任何无关源码变动。

### PR 2（Issue #86）验证清单
- **自动化/本地检查命令**：
  ```bash
  git diff --check                                              # 无行尾空白/冲突标记
  rg -n '开源项目|同步与缓存|AI 撰稿|4 种方式|即将支持|stdio' README.md site/index.html  # 预期无误用/过期表述（如说明 stdio 不支持需人工复核语境）
  # 模拟 pages.yml 组装预览 _site（检查后删除临时目录）
  rm -rf /tmp/aura-site-preview && mkdir -p /tmp/aura-site-preview/assets/screenshots \
    && cp -R site/* /tmp/aura-site-preview/ \
    && cp -R docs/screenshots/* /tmp/aura-site-preview/assets/screenshots/ \
    && cp resources/icon.png /tmp/aura-site-preview/assets/icon.png
  ```
- **人工验证点**：
  1. 本地浏览器打开 `/tmp/aura-site-preview/index.html`，验证：左侧导航所有锚点跳转正常、Tab 切换正常（含新增的 IMAP Tab）、站内搜索能搜到「翻译 / 菜单栏 / TypeSafe / Outbox / MCP / 标题」、一键复制与图片放大灯箱正常、桌面与窄屏排版无溢出；
  2. 核对 `README.md` 顶部 8 个徽章与 `MITNC-1.0` License 段落未变，所有相对链接指向真实存在的文件；
  3. 复查全文无真实姓名、邮箱、内网域名、Token 或未发布计划泄漏；
  4. PR 2 合并 `main` 后确认 GitHub Actions `Deploy Docs to GitHub Pages` 成功，抽查线上站点渲染。

---

## 五、风险与回滚

| 风险 | 影响 | 缓解措施 | 回滚方式 |
| :--- | :--- | :--- | :--- |
| Node 24 下 `--experimental-strip-types` 行为与本机 Node 26 有差异 | PR 1 CI 前端测试步骤报错或导入失败 | 所有 `.test.ts` 已只用标准 TS 擦除语法与显式 `.ts` 扩展名；PR 1 提交后直接以 GitHub Actions Node 24 实跑结果为准，若出现 flag 差异仅针对 CI/script 做最小兼容调整 | `git revert <pr1-merge-commit>` 即可完整恢复 |
| 删除 7 个原型文件遗漏隐蔽引用 | `pnpm build` 失败 | 删除前已做 `git grep` + 动态 `import()` 排查，全部零引用；PR 1 强制跑 `pnpm build` | `git revert <pr1-merge-commit>` 恢复 7 个文件 |
| README / site 描述与当前代码细节或未发布功能不一致 | 误导用户或违反开源/脱敏规范 | 所有要点已在第 3.1 节逐项对照 `v0.5.3` 源码与 `CHANGELOG.md`；严禁写 `stdio` 等未发布内容 | `git revert <pr2-merge-commit>`（Pages 会自动重新部署回退） |
| 现有截图未包含菜单栏/全宽指挥台/MCP 新界面 | 图文略有时间差 | 在图注保持客观说明，不伪造功能截图；如需补拍新截图，建议另开独立文档任务处理 | — |
