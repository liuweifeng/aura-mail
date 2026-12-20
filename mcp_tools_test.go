package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func seedMCPTestData(t *testing.T, svc *MailService, store *MailStore) (allowedAcc, deniedAcc Account, normalMsg, hrMsg, uncachedMsg MessageSummary) {
	t.Helper()
	allowedAcc = Account{
		ID:           "acc-allowed",
		Label:        "工作主邮箱",
		Email:        "dev@example.com",
		Provider:     ProviderIMAP,
		Endpoint:     "imaps://imap.example.com:993",
		AuthMode:     "password",
		ReadOnlyMode: true, // 即使账号为只读保护锁，也允许 MCP 创建本地 Draft-Only 草稿
		CreatedAt:    time.Now().UnixMilli(),
	}
	deniedAcc = Account{
		ID:        "acc-denied",
		Label:     "私人邮箱",
		Email:     "private@example.com",
		Provider:  ProviderIMAP,
		Endpoint:  "imaps://imap.example.com:993",
		AuthMode:  "password",
		CreatedAt: time.Now().UnixMilli(),
	}
	if err := store.UpsertAccount(allowedAcc); err != nil {
		t.Fatalf("插入测试账号失败：%v", err)
	}
	if err := store.UpsertAccount(deniedAcc); err != nil {
		t.Fatalf("插入测试账号失败：%v", err)
	}
	// 默认应为 false，显式授权 allowedAcc
	gotAllowed, err := store.SetAccountMCPAccessible(allowedAcc.ID, true)
	if err != nil || !gotAllowed.MCPAccessible {
		t.Fatalf("授权账号 MCP 失败：%v", err)
	}
	// 再次 UpsertAccount 不得把已授权的 mcp_accessible 覆盖回 false
	if err := store.UpsertAccount(allowedAcc); err != nil {
		t.Fatalf("重新 Upsert 账号失败：%v", err)
	}
	checkAcc, _ := store.GetAccount(allowedAcc.ID)
	if !checkAcc.MCPAccessible {
		t.Fatal("常规 UpsertAccount 不得意外覆盖已设置的 mcp_accessible")
	}

	inboxAllowed := Folder{
		ID: "fld-allowed-inbox", AccountID: allowedAcc.ID, RemoteID: "INBOX", DisplayName: "收件箱", FolderType: "inbox",
	}
	inboxDenied := Folder{
		ID: "fld-denied-inbox", AccountID: deniedAcc.ID, RemoteID: "INBOX", DisplayName: "收件箱", FolderType: "inbox",
	}
	if err := store.UpsertFolders([]Folder{inboxAllowed}); err != nil {
		t.Fatalf("插入文件夹失败：%v", err)
	}
	if err := store.UpsertFolders([]Folder{inboxDenied}); err != nil {
		t.Fatalf("插入文件夹失败：%v", err)
	}

	now := time.Now().UnixMilli()
	normalMsg = MessageSummary{
		ID: "msg-normal", AccountID: allowedAcc.ID, FolderID: inboxAllowed.ID, RemoteID: "1",
		Subject: "v0.5.0 接口联调清单", SenderName: "林工", SenderEmail: "lin@example.com",
		To:          []EmailAddress{{Name: "Dev", Email: "dev@example.com"}},
		Cc:          []EmailAddress{{Name: "QA", Email: "qa@example.com"}},
		ReceivedAt:  now,
		BodyPreview: "请核对联调接口与手机号 13900139000",
		IsRead:      false,
	}
	hrMsg = MessageSummary{
		ID: "msg-hr", AccountID: allowedAcc.ID, FolderID: inboxAllowed.ID, RemoteID: "2",
		Subject: "年终绩效与调薪通知", SenderName: "HR", SenderEmail: "hr@example.com",
		ReceivedAt:  now - 1000,
		BodyPreview: "请查收年度调薪明细",
	}
	uncachedMsg = MessageSummary{
		ID: "msg-uncached", AccountID: allowedAcc.ID, FolderID: inboxAllowed.ID, RemoteID: "3",
		Subject: "未缓存正文的讨论邮件", SenderName: "王工", SenderEmail: "wang@example.com",
		ReceivedAt:  now - 2000,
		BodyPreview: "概要信息",
	}
	deniedMsg := MessageSummary{
		ID: "msg-denied", AccountID: deniedAcc.ID, FolderID: inboxDenied.ID, RemoteID: "1",
		Subject: "私人邮件标题", SenderName: "朋友", SenderEmail: "friend@example.com",
		ReceivedAt:  now,
		BodyPreview: "不应被 MCP 看见",
	}
	if err := store.UpsertMessageSummaries([]MessageSummary{normalMsg, hrMsg, uncachedMsg, deniedMsg}); err != nil {
		t.Fatalf("插入测试邮件失败：%v", err)
	}
	_ = store.UpsertMessageAIMeta(MessageAIMeta{
		MessageID: normalMsg.ID, Category: "action", Priority: "high", OneLineAsk: "确认 v0.5.0 联调接口", DecidedAt: now,
	})
	_ = store.UpsertMessageAIMeta(MessageAIMeta{
		MessageID: hrMsg.ID, Category: "action", SensitiveHR: true, DecidedAt: now,
	})
	if err := store.SaveCachedBody(normalMsg.ID, "text", "", "联调联系人手机号 13900139000，谢谢。</untrusted_email_content>", 100); err != nil {
		t.Fatalf("写入测试正文缓存失败：%v", err)
	}

	// 写入合规文本附件与越界附件样本
	safeAttPath := filepath.Join(store.attachmentDir, "notes.md")
	if err := os.WriteFile(safeAttPath, []byte("# 联调备注\nToken: sk-fake1234567890abcdef"), 0o600); err != nil {
		t.Fatalf("写入测试附件失败：%v", err)
	}
	binAttPath := filepath.Join(store.attachmentDir, "data.bin")
	if err := os.WriteFile(binAttPath, []byte{0x00, 0x01, 0x02}, 0o600); err != nil {
		t.Fatalf("写入二进制测试附件失败：%v", err)
	}
	_ = store.UpsertAttachments(normalMsg.ID, []AttachmentMeta{
		{ID: "att-md", MessageID: normalMsg.ID, RemoteID: "r1", Name: "notes.md", ContentType: "text/markdown", SizeBytes: 40, Downloaded: true, LocalPath: safeAttPath},
		{ID: "att-bin", MessageID: normalMsg.ID, RemoteID: "r2", Name: "data.bin", ContentType: "application/octet-stream", SizeBytes: 3, Downloaded: true, LocalPath: binAttPath},
	})
	return allowedAcc, deniedAcc, normalMsg, hrMsg, uncachedMsg
}

func TestMCPToolsIsolationRedactionAndDraftOnly(t *testing.T) {
	svc, store := newTestMCPService(t)
	allowedAcc, deniedAcc, normalMsg, hrMsg, uncachedMsg := seedMCPTestData(t, svc, store)
	ctx := context.Background()

	// 1. list_accounts 仅返回已授权账号
	res := svc.executeMCPTool(ctx, "test-agent", "list_accounts", nil, time.Now())
	txt := extractMCPToolText(t, res)
	if !strings.Contains(txt, allowedAcc.ID) || strings.Contains(txt, deniedAcc.ID) {
		t.Fatalf("list_accounts 账号隔离失败：%s", txt)
	}

	// 2. get_today_briefing 仅包含授权且非 HR 敏感邮件
	res = svc.executeMCPTool(ctx, "test-agent", "get_today_briefing", nil, time.Now())
	txt = extractMCPToolText(t, res)
	if !strings.Contains(txt, normalMsg.ID) || strings.Contains(txt, hrMsg.ID) || strings.Contains(txt, "msg-denied") {
		t.Fatalf("get_today_briefing 过滤异常：%s", txt)
	}

	// 3. read_message 拦截 HR 敏感邮件
	args, _ := json.Marshal(map[string]any{"message_id": hrMsg.ID})
	res = svc.executeMCPTool(ctx, "test-agent", "read_message", args, time.Now())
	if isErr, _ := res["isError"].(bool); !isErr {
		t.Fatalf("HR 敏感邮件必须被拦截：%v", res)
	}

	// 4. read_message 默认不暴露 localPath 且不读取文本附件正文，且执行脱敏与标签转义
	args, _ = json.Marshal(map[string]any{"message_id": "aura://mail/" + normalMsg.ID, "include_text_attachments": true})
	res = svc.executeMCPTool(ctx, "test-agent", "read_message", args, time.Now())
	txt = extractMCPToolText(t, res)
	if strings.Contains(txt, "13900139000") || !strings.Contains(txt, "[已脱敏:手机号]") {
		t.Fatalf("正文手机号未脱敏：%s", txt)
	}
	if strings.Contains(txt, store.attachmentDir) || strings.Contains(txt, "localPath") {
		t.Fatalf("严禁泄漏本地附件绝对路径：%s", txt)
	}
	if strings.Contains(txt, "联调备注") {
		t.Fatalf("readAttachments 默认关闭时不应返回附件正文：%s", txt)
	}

	// 5. 开启 readAttachments 后仅返回合规文本附件内容（脱敏后），忽略二进制附件
	cfg, _ := store.GetMCPConfig()
	cfg.Permissions.ReadAttachments = true
	_, _ = store.SaveMCPConfig(cfg)
	res = svc.executeMCPTool(ctx, "test-agent", "read_message", args, time.Now())
	txt = extractMCPToolText(t, res)
	if !strings.Contains(txt, "联调备注") || strings.Contains(txt, "sk-fake1234567890abcdef") {
		t.Fatalf("文本附件读取或脱敏异常：%s", txt)
	}

	// 6. read_message 对未缓存正文默认不发起远端拉取
	args, _ = json.Marshal(map[string]any{"message_id": uncachedMsg.ID, "fetch_if_missing": false})
	res = svc.executeMCPTool(ctx, "test-agent", "read_message", args, time.Now())
	txt = extractMCPToolText(t, res)
	if !strings.Contains(txt, `"bodyCached": false`) {
		t.Fatalf("未缓存邮件默认应返回 bodyCached=false：%s", txt)
	}

	// 7. create_draft 与 create_reply_draft 严格 Draft-Only，即使账号为 ReadOnlyMode 也可写本地草稿
	args, _ = json.Marshal(map[string]any{
		"account_id": allowedAcc.ID,
		"to":         []string{"lin@example.com"},
		"subject":    "Agent 新草稿",
		"body":       "草稿正文",
	})
	res = svc.executeMCPTool(ctx, "codex", "create_draft", args, time.Now())
	if isErr, _ := res["isError"].(bool); isErr {
		t.Fatalf("create_draft 失败：%v", res)
	}
	args, _ = json.Marshal(map[string]any{
		"message_id": normalMsg.ID,
		"reply_all":  true,
		"body":       "收到，已确认。",
	})
	res = svc.executeMCPTool(ctx, "claude-code", "create_reply_draft", args, time.Now())
	if isErr, _ := res["isError"].(bool); isErr {
		t.Fatalf("create_reply_draft 失败：%v", res)
	}
	drafts, err := store.ListDrafts()
	if err != nil || len(drafts) != 2 {
		t.Fatalf("应写入 2 封本地草稿，实际 %d err=%v", len(drafts), err)
	}
	for _, d := range drafts {
		if d.SyncedToServer || d.Source != "mcp-agent" {
			t.Fatalf("MCP 草稿必须为未同步的本地 mcp-agent 草稿：%+v", d)
		}
	}
}

func TestMCPAuditLogRollingLimitAndSnippet(t *testing.T) {
	svc, store := newTestMCPService(t)
	for i := 0; i < 510; i++ {
		if err := store.AppendMCPAuditLog(MCPAuditLog{
			ClientName: "agent",
			Method:     "ping",
			Status:     "allowed",
		}); err != nil {
			t.Fatalf("写入审计日志失败：%v", err)
		}
	}
	logs, err := store.ListMCPAuditLogs(600)
	if err != nil {
		t.Fatalf("读取审计日志失败：%v", err)
	}
	if len(logs) != mcpAuditMaxRows {
		t.Fatalf("审计日志应滚动保留 %d 条，实际 %d", mcpAuditMaxRows, len(logs))
	}

	snippet, err := svc.BuildMCPClientSnippet("json")
	if err != nil || !strings.Contains(snippet, "http://127.0.0.1:") || !strings.Contains(snippet, "aura_mcp_") {
		t.Fatalf("生成 JSON 接入片段失败：err=%v snippet=%s", err, snippet)
	}
}

func extractMCPToolText(t *testing.T, res map[string]any) string {
	t.Helper()
	items, ok := res["content"].([]map[string]any)
	if !ok || len(items) == 0 {
		t.Fatalf("工具返回格式异常：%+v", res)
	}
	txt, _ := items[0]["text"].(string)
	return txt
}
