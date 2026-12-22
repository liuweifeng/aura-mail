# Aura Mail

> 面向 AI 原生工作流设计的 macOS 桌面工作邮件客户端：Apple 原生通透美学 + 纯 Go 多协议 Exchange 同步引擎 + 双层 AI 推理工作台。

[![Docs](https://img.shields.io/badge/Docs-新手完全指南-2563eb?logo=gitbook&logoColor=white)](https://liuweifeng.github.io/aura-mail/)
[![macOS](https://img.shields.io/badge/macOS-Apple%20Silicon%20%7C%20Intel-000000?logo=apple)](https://github.com/liuweifeng/aura-mail/releases)
[![CI](https://github.com/liuweifeng/aura-mail/actions/workflows/ci.yml/badge.svg)](https://github.com/liuweifeng/aura-mail/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/liuweifeng/aura-mail?label=release&logo=github&logoColor=white)](https://github.com/liuweifeng/aura-mail/releases)
[![Downloads](https://img.shields.io/github/downloads/liuweifeng/aura-mail/total?logo=github&logoColor=white)](https://github.com/liuweifeng/aura-mail/releases)
[![Go](https://img.shields.io/badge/Go-1.27+-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![React](https://img.shields.io/badge/React-19-61DAFB?logo=react&logoColor=black)](https://react.dev/)
[![License: MITNC-1.0](https://img.shields.io/badge/License-MITNC--1.0-red.svg)](./LICENSE)

> **📖 完整图文新手指南与配置教程（零基础上手）**：[https://liuweifeng.github.io/aura-mail/](https://liuweifeng.github.io/aura-mail/)

**Aura Mail** 致力于把工作邮箱从「按时间倒序堆砌的电子信封列表」，升级为「低干扰、键盘优先、隐私可控的 AI 幕僚长工作台」。它基于 **MyGo（纯 Go 后端 + macOS 原生 WKWebView）** 与 **React 19 / TypeScript / Tailwind CSS v4** 构建，原生支持企业 Exchange（Graph / EWS / ActiveSync 双通道）、通用 IMAP / SMTP 邮箱、macOS 顶部菜单栏 AI 简报、全宽「今日聚焦」双列指挥台、简体中文阅读翻译，以及完全可选的本机/内网 AI 邮件助手与 Local MCP Server。

![Aura Mail 今日聚焦与 AI 阅读器主界面](./docs/screenshots/01-today-briefing.png)

> *注：所有界面截图均基于虚构示例数据渲染。*

---

## 界面预览

| 收件箱时间线 & 会议邀请卡片 | Markdown 分栏撰信 & AI 扩写润色 |
| :---: | :---: |
| ![收件箱时间线与会议邀请](./docs/screenshots/02-inbox-meeting.png) | ![Markdown 撰信与 AI 润色](./docs/screenshots/03-compose-ai.png) |
| **AI 邮件助手 & 纯内网硬隔离** | **外观与字体实时排版定制** |
| ![AI 邮件助手设置](./docs/screenshots/04-settings-ai.png) | ![外观与字体定制](./docs/screenshots/05-settings-appearance.png) |

---

## 核心特性

### 1. 多协议邮件引擎（纯 Go 零 CGO）
- **Microsoft Graph（M365 / Outlook）**：支持 OAuth 2.0（自动刷新 Token）与 Access Token 快速接入。
- **自建 Exchange EWS**：支持 NTLM / Basic / Bearer 鉴权，内网直连同步。
- **免 VPN Exchange ActiveSync（EAS）**：纯 Go 实现 WBXML 编解码、设备策略协商与 **EAS Ping 秒级实时推送**。
- **通用 IMAP / SMTP 邮箱**：密码、授权码或网页授权（Gmail / Outlook 的 XOAUTH2）接入，仅建立 TLS / STARTTLS 加密连接；服务器支持时使用 IDLE 实时推送，不支持时退回定时轮询；支持同步、搜索、收发、草稿、附件、已读/星标/分类回写、文件夹改名与会议邀请回执。
- **单账号双通道无缝容灾**：内网优先走高速 EWS，离开内网或未连 VPN 自动无感切至 EAS，共享同一套本地 SQLite 索引、附件缓存与系统钥匙串凭据；所有写操作严格防止超时重复发信。
- **完整办公协同能力**：服务器草稿箱双向同步与续写（保留密送与附件）、会议邀请卡片一键回应（接受/暂定/谢绝）、外出自动回复（OOF）、富文本 HTML 签名与内联插图、原生 A4 PDF 打印导出。
- **离线/弱网幂等状态写回队列（Outbox）**：断网或弱网时对已读/未读、星标与分类标签的修改先写入本地 SQLite，按 `(message_id, field)` 幂等合并；首次失败立即可补写，之后按 `30s → 1m → 2m → 5m → 10m → 15m` 指数退避（上限 12 次），在同步、实时推送与后台 30s 巡检时自动补写。队列严格仅限这三类幂等状态，发送、回复、转发、删除、移动与目录变更绝不入队；切换只读保护锁时立即清空待写回队列。
- **跨协议读态对账与未读角标汇总**：统一账户、文件夹与顶端收件箱聚合未读角标，原子管理已读状态与待写回意图，并在同步、移动与删除流程中校准未读数，减少多端同步后的未读漂移。

### 2. 全宽今日聚焦、阅读翻译 & AI 邮件助手（完全可选）
- **全宽「今日聚焦」双列 AI 指挥台**：未选中具体邮件时铺满中右全宽，以居中态势 Hero + 7/5 双列网格呈现与顶部菜单栏同源的 AI 全局概览、下一步行动建议、待你行动、超期跟进雷达与噪音折叠简报；自动区分「待你行动 / 系统待办 / 跟进雷达（等 TA 回复超期浮现）/ CC 与系统噪音折叠简报」，点击任意卡片平滑进入分栏阅读，按 `Esc` 或点击「全景工作台」一键返回，也可一键切回经典「收件箱」；单账号视图隔离展示，避免跨账号串号。
- **渐进式信息展示**：AI 摘要卡默认只显示一句话诉求、截止/意图标签与精简建议，点「详情」再展开要点、一键拟稿与模型信息；低频操作收进阅读区「⋯ 更多」，跟进雷达默认只显示超阈值前 3 条，降低界面信息压力。
- **阅读翻译（译为简体中文）**：阅读区收件时间下方提供「翻译」入口，使用已配置的阅读与写信助手自动识别源语言并译为简体中文；HTML 邮件只翻译可见文字，保留原有排版、样式、图片与链接；已是简体中文时不调用模型。译文只在本地阅读态生效，不改列表标题与服务器邮件，也不写入回复或转发。
- **两个可独立配置的 AI 助手（不配置也能 100% 正常收发邮件）**：
  - **阅读摘要与写信助手（推荐先配）**：提炼长邮件要点、识别纯图通知、提供快捷回复建议及写信扩写润色；支持一键填入 **Ollama、LM Studio、DeepSeek 或企业内网 OpenAI 兼容网关**。撰写窗口「✦ AI 辅助」（`⌘J`）的「扩写草稿」会同时生成并填入「标题 + 正文」，「润色正文」保留已有标题、仅在标题为空时给出建议，绝不覆盖已填标题及回复/转发 `Re:` / `Fwd:` 标题；标题自动清洗（单行、去前缀与引号、按长度截断）。
  - **邮件智能分类服务（可选进阶）**：毫秒级整理收件箱，自动识别待行动、系统待办、仅抄送与通知邮件；内置 **「TypeSafe 官方」** 与 **「本机 / 内网服务」** 预设，并支持通过 `TYPESAFE_API_KEY` 与 `AURA_DECISION_*` 环境变量保守预填（仅预填，绝不静默开启 AI 或关闭「仅限本机与公司内网」；环境变量 Key 不落盘、不写钥匙串、不回显前端）。服务不可达时自动熔断并按 `30s → 15m` 指数退避，可在设置页或今日聚焦手动重试穿透熔断，鉴权/配置错误不熔断。
- **安全与隐私红线**：
  - **绝不自动发信或删除**：AI 最高权限仅限生成草稿，所有发送/删除必须由用户在界面显式确认。
  - **仅限本机与公司内网（硬隔离）**：默认开启，底层网络层执行单次 DNS 校验 + 直拨私网/回环 IP、禁止外部重定向并禁用系统代理。
  - **macOS Keychain 加密存储**：所有邮箱密码、Token 与 AI API Key 仅存系统钥匙串（服务名 `net.liuweifeng.auramail`），绝不明文落盘。

### 3. Apple 原生通透美学、顶部菜单栏与全键盘审阅流
- 浅色通透 Liquid Glass 视觉语言、零布局抖动（Zero Layout Shift）卡片交互。
- **macOS 顶部菜单栏 AI 简报（Ambient Inbox）**：顶部状态栏常驻单色模板图标与可配置数字徽标（「待你行动」数 / 收件箱未读数 / 仅图标，AI 未启用时自动回退为收件箱未读数）；左键秒开原生毛玻璃面板，展示收件未读、待你行动、超期跟进、已折叠四格状态与指纹缓存的 AI 全局概览及 Top 行动建议；支持就地完成/稍后、一键批量本地归档低噪通知、唤起主窗口精准定位或打开草稿（严守 Draft-Only）；右键弹出原生快捷菜单。关闭主窗口默认隐藏常驻菜单栏继续后台同步（`⌘Q` 或菜单栏「退出」彻底退出），可在「设置 → 同步与空间」配置徽标模式、后台常驻、AI 概览自动刷新与开机自动启动。
- **全键盘操作**：长按 `⌘` 在界面对应位置浮现快捷键提示；支持 `⌘K` 全局搜索（兼容中文输入法）、`⌘,` 设置中心、`⌘1–⌘7` 快速切换左侧主视图、`J/K` 或 `↑/↓` 切换、`E` 归档、`L` 稍后、`S` 星标、`F` 转发、`R` 回复、`C` 撰信、`⌘J` 撰写窗口 AI 辅助、`⌘F` 正文查找、`⌘P` 打印、`⌘↵` 发送、`Esc` 返回（全宽今日聚焦下从分栏阅读返回全景，并保持浮层/查找/搜索优先级）。
- **macOS 原生桌面集成**：Dock 图标未读红点实时同步、原生新邮件系统通知（点击直达对应邮件）、应用内自动更新（从 GitHub Releases 检查、下载安装并重启，更新包经 Ed25519 签名校验，失败保留旧版可继续使用）。
- **外观与字体实时定制**：内置系统原生、清雅衬线、圆润柔和与本机自定义字体，支持整体缩放、正文独立排版及防超小字号拉齐。

### 4. Local MCP Server（本机受控邮件上下文网关，可选）
- **默认关闭、只监听本机**：纯 Go 标准库实现 Streamable HTTP（`POST http://127.0.0.1:<port>/mcp`，默认端口 `41327`，严禁绑定 `0.0.0.0`）；强校验 `Host` 与纯数字端口、拒绝任意 `Origin` 头、常量时间校验钥匙串 Bearer 密钥、1MB 请求体上限，支持一键轮换密钥（旧会话立即失效）。
- **受控工具与只读资源**：服务总开关与账号级授权均默认关闭，仅注册 `list_accounts`、`get_today_briefing`、`search_messages`、`read_message`、`create_draft`、`create_reply_draft` 6 个工具与 `aura://today/briefing`、`aura://mail/{messageId}` 2 个只读资源；搜索与简报严格走本地 SQLite 检索，零远端网络请求。
- **永久 Draft-Only 与隐私护栏**：物理不注册发信、删信、移信或改目录工具，Agent 生成的草稿仅写入本地 `local_drafts`（标注「Agent 拟稿」）并实时刷新草稿箱；HR/薪资敏感邮件采用 AI 标记与本地关键词双层拦截；返回内容统一经确定性本地 PII 预脱敏与防闭合标签逃逸的 `<untrusted_email_content>` 边界包裹；附件默认只暴露元信息，开启权限后仅限受控目录内已下载的纯文本小附件（≤64KB）；所有工具与资源调用（含放行、拦截与异常）写入本地审计日志并自动滚动保留最近 500 条。
- **桌面接入闭环**：在「设置 → MCP 与 Agent」管理启停、端口、账号授权、细粒度权限、审计日志与一键复制配置（通用 JSON / Claude Code CLI / Codex TOML，界面不常驻明文密钥）；阅读区「⋯ 更多」可复制单封邮件的 MCP 引用。

---

## 下载与安装

前往 [GitHub Releases](https://github.com/liuweifeng/aura-mail/releases) 下载对应芯片架构的安装包：

- **Apple Silicon（M1–M6 等全系芯片）**：`aura-mail-<version>-arm64.dmg`（或 `.zip`）
- **Intel Mac**：`aura-mail-<version>-amd64.dmg`（或 `.zip`）

将 `Aura Mail.app` 拖入 `/Applications` 即可使用。

> **关于 macOS 首次启动提示与签名说明**：
> 当前公开版本使用固定自签名代码签名证书（无 Apple Developer 公证），**同证书签名保证跨版本升级时 macOS Keychain 授权保持一致**；但首次从浏览器下载打开时，macOS Gatekeeper 可能提示「无法验证开发者」。可通过以下任一方式放行一次即可：
> 1. 在访达中右键点击 `Aura Mail.app` → 点击「打开」→ 确认打开；
> 2. 或在终端执行：`xattr -dr com.apple.quarantine "/Applications/Aura Mail.app"`

---

## 快速配置

> 完整图文手把手指南请直接访问 **[Aura Mail 新手官网](https://liuweifeng.github.io/aura-mail/)**。

1. 启动后按 `⌘,` 打开设置中心，在 **「邮箱账号」** 选择邮箱类型（公司 Exchange、Outlook / Microsoft 365 或通用 IMAP / SMTP 邮箱），填写必填信息即可连接（可选参数已默认折叠）。
2. 如需开启双通道容灾，可在已添加的 EWS 账号卡片中点击 **「开启免 VPN 备用通道」** 绑定 ActiveSync 地址。
3. **AI 助手默认关闭**，不配置也能正常收发全部邮件；如需开启，前往 **「设置 → AI 助手」** 选择本机 Ollama / LM Studio / DeepSeek 等一键预设并点击「测试连接」即可。邮件智能分类服务可选用 **「TypeSafe 官方」** 或 **「本机 / 内网服务」** 预设，也可用 `TYPESAFE_API_KEY` / `AURA_DECISION_*` 环境变量预填。
4. 如需让本机编码 Agent 安全读取邮件上下文，前往 **「设置 → MCP 与 Agent」** 按需开启 Local MCP Server 并授权账号（默认关闭，仅监听 `127.0.0.1`，永久 Draft-Only）。

---

## 本地开发与构建

### 环境要求
- macOS 14+
- Go 1.27+（见 [`go.mod`](./go.mod)）
- Node.js 24+ 与 **`pnpm`**（请勿使用 `npm` 或 `yarn`）

### 常用命令

```bash
# 安装前端依赖
pnpm install

# 启动桌面端热更新开发模式（MyGo 桌面壳 + Vite）
pnpm dev

# 仅在浏览器预览前端界面
pnpm run dev:web

# 运行全量 Go 单元测试（含竞态检测）
go test -race -count=1 ./...

# 运行前端核心单元测试（src/services/*.test.ts）
pnpm run test:selection

# 构建前端与 TypeScript 校验
pnpm build

# 重新生成 Go -> TypeScript IPC 绑定（修改 Go 导出方法或结构体后执行）
pnpm run mygo:generate

# 构建 macOS .app 应用包（输出至 build/darwin-arm64/Aura Mail.app）
pnpm run mygo:build

# 检查本机 MyGo 依赖环境
pnpm run mygo:doctor
```

---

## 项目结构

```text
aura-mail/
├── main.go                    # MyGo 应用入口、原生菜单栏与窗口集成
├── mygo.config.ts             # 应用元数据、Bundle ID (net.liuweifeng.auramail) 与 macOS Info.plist
├── mygo.ts                    # MyGo 自动生成的类型化 IPC 前端绑定
├── mail_service.go            # 邮件服务核心：多账号接入、后台同步、桌面集成与通知
├── mail_service_detail.go     # L2 正文按需拉取/LRU 缓存与 L3 附件下载/预览
├── mail_service_local.go      # 双轨搜索、本地轻量状态整理、本地草稿与缓存清理
├── mail_service_sync.go       # L0/L1 目录与元数据同步、双通道容灾与 EAS 写回自愈
├── mail_service_write.go      # 发送、回复、转发、软删除、已读回写与文件夹/批量操作
├── mail_store.go              # 本地 SQLite 索引、Schema 迁移与账号/消息基础持久化
├── mail_store_cache.go        # 本地状态、L2 正文 LRU、L3 附件元信息、本地搜索与草稿
├── mail_store_folders.go      # L0 文件夹持久化与双通道目录映射
├── mail_store_helpers.go      # 扫描、收件人补全、联系人名片缓存与 AI 元数据
├── mail_store_imap.go         # IMAP 增量对账与本地映射
├── mail_store_messages.go     # L1 滑动窗口元数据、EAS 映射代次与待核表
├── mail_store_unread.go       # 事务内未读数口径与原子状态迁移
├── mail_dual_transport.go     # EWS / EAS 双通道智能路由与写操作防重发保护
├── mail_push.go               # EAS Ping 实时推送调度器
├── mail_outbox.go             # 离线/弱网幂等状态写回队列（已读/星标/分类）
├── mail_unread_observation.go # 跨协议未读观测口径与远端统计对账
├── mail_oof.go                # Exchange 外出自动回复（EWS / EAS）
├── mail_types.go              # 前后端共享核心数据契约
├── exchange.go                # Exchange 共享连接测试与 HTTP 客户端辅助
├── exchange_graph.go          # Microsoft Graph 客户端（OAuth / 同步 / 发信 / 头像）
├── exchange_ews.go            # Exchange EWS 客户端（NTLM / Basic / Bearer）
├── exchange_eas.go            # Exchange ActiveSync 客户端（纯 Go WBXML + Ping）
├── wbxml.go                   # 纯 Go WBXML 编解码器
├── imap_client.go             # IMAP 客户端（会话复用 / 同步 / 正文与附件 / 标志 / 移动 / 搜索 / IDLE）
├── imap_oauth.go              # Gmail / Outlook 的 IMAP XOAUTH2 网页授权
├── imap_message.go            # IMAP 远端标识、MIME 结构解析与字符集解码
├── smtp_client.go             # SMTP 发信客户端（隐式 TLS / 强制 STARTTLS）
├── mail_imap.go               # IMAP 账号接入、增量对账、发信与草稿回写
├── credentials.go             # macOS Keychain 分片加密凭据存储
├── ai_engine.go               # 双层 AI 客户端、纯内网网络层隔离护栏与配置管理
├── ai_decision.go             # System 1 毫秒级分类分流与真值表决策逻辑
├── ai_llm.go                  # System 2 多模态摘要、意图草稿与润色引擎
├── ai_briefing.go             # 今日聚焦简报组装、系统待办持续保留与跟进雷达
├── ai_breaker.go              # 决策模型熔断与指数退避
├── ai_translate.go            # 简体中文阅读翻译（仅本地阅读态）
├── ai_menubar_overview.go     # 菜单栏与全宽工作台同源 AI 概览
├── menubar.go                 # 顶部菜单栏图标、徽标与 NSPopover 生命周期
├── mcp_config.go              # Local MCP Server 配置、权限与默认关闭策略
├── mcp_redact.go              # 本地 PII 预脱敏与不可信内容边界包裹
├── mcp_server.go              # Streamable HTTP 服务、回环/Origin/Bearer 校验
├── mcp_tools.go               # 6 个受控工具、只读资源与审计日志
├── update_service.go          # 应用内自动更新与 Ed25519 签名校验封装
├── context_menu.go            # 原生右键菜单集成
├── notification_click.go      # 通知点击直达对应邮件
├── workspace_store.go         # 本地工作区偏好持久化
├── src/
│   ├── App.tsx                # 主应用状态编排、全局搜索与全键盘快捷键
│   ├── components/            # 侧栏、邮件列表、今日聚焦、阅读器、撰写弹窗、设置中心等组件
│   ├── menubar/               # macOS 顶部菜单栏面板（MenuBarApp）
│   ├── hooks/                 # 快捷键提示、分栏宽度、滚动选中与自动更新 Hook
│   ├── services/              # MyGo IPC 适配层与选区/联系人/渐进披露/工作台/收件人/AI 标题等纯函数模块及单元测试
│   └── utils/                 # Markdown 邮件渲染、富文本签名处理与阅读器打印/查找工具
├── site/                      # 新手完全指南静态官网（GitHub Pages）
├── docs/
│   ├── ARCHITECTURE.md        # 系统架构与安全设计文档
│   ├── RELEASE_AND_SIGNING.md # 发布流程与代码签名说明
│   └── plans/                 # 关键演进阶段与质量复盘记录
└── .github/workflows/         # CI 校验与 Tag 自动发布流水线
```

---

## 相关文档

- [新手完全指南官网（GitHub Pages）](https://liuweifeng.github.io/aura-mail/)
- [系统架构设计](./docs/ARCHITECTURE.md)
- [发布流程与代码签名](./docs/RELEASE_AND_SIGNING.md)
- [更新日志](./CHANGELOG.md)
- [参与贡献](./CONTRIBUTING.md)
- [安全政策](./SECURITY.md)
- [Agent 协作规范](./AGENTS.md)

## License

本项目基于 [MITNC-1.0（MIT + NO CLAUDE License）](./LICENSE) 源码可用许可（source-available，非 OSI 开源许可）发布。

该许可沿用 MIT 式条款，允许使用、复制、修改、合并、发布、分发、再许可与销售本项目；但明确排除 **Anthropic, PBC** 及其关联方（含代表其行事的个人与自动化系统）的一切权利，并保留文本与数据挖掘权利。具体条款以 [LICENSE](./LICENSE) 为准，许可文本来自上游仓库 [the-shop/mitnc](https://github.com/the-shop/mitnc)。
