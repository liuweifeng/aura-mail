package main

import (
	"strings"
	"testing"
	"time"
)

func TestRetrieveLocalMailCandidatesHybridRanking(t *testing.T) {
	store := newSearchTestStore(t)
	fixedNow := time.Date(2026, 12, 22, 12, 0, 0, 0, time.Local)
	day := 24 * time.Hour
	msgs := []MessageSummary{
		{
			ID: "msg-subject", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "ret-1",
			ConversationGUID: "conv-ret-a", Subject: "Invoice 报销标准 2026",
			SenderName: "财务部", SenderEmail: "finance@example.com",
			ReceivedAt: fixedNow.Add(-1 * day).UnixMilli(), BodyPreview: "请查收", LocalStarred: true,
		},
		{
			ID: "msg-body", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "ret-2",
			ConversationGUID: "conv-ret-b", Subject: "日常通知",
			SenderName: "同事", SenderEmail: "peer@example.com",
			ReceivedAt: fixedNow.Add(-20 * day).UnixMilli(), BodyPreview: "正文里提到报销和 invoice 的说明",
		},
		{
			ID: "msg-sender", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "ret-3",
			ConversationGUID: "conv-ret-c", Subject: "无关主题",
			SenderName: "invoice 专员", SenderEmail: "invoice@example.com",
			ReceivedAt: fixedNow.Add(-2 * day).UnixMilli(), BodyPreview: "无关内容",
		},
	}
	if err := store.UpsertMessageSummaries(msgs); err != nil {
		t.Fatalf("写入测试邮件失败：%v", err)
	}
	if err := store.SaveCachedBody("msg-subject", "text", "", "季度报销说明", 20); err != nil {
		t.Fatalf("写入正文失败：%v", err)
	}
	if err := store.SaveCachedBody("msg-body", "text", "", "正文里提到报销和 invoice 的说明", 20); err != nil {
		t.Fatalf("写入正文失败：%v", err)
	}

	// 中文 2 字短词走元数据 LIKE 路径，主题命中权重高于正文。
	zh, err := store.retrieveLocalMailCandidatesAt("acc-search", "报销", 10, fixedNow)
	if err != nil {
		t.Fatalf("中文短词召回失败：%v", err)
	}
	if len(zh.Candidates) < 2 || zh.Candidates[0].Message.ID != "msg-subject" {
		t.Fatalf("中英文混合前，主题命中的邮件应排第一：%+v", zh.Candidates)
	}
	if zh.Candidates[0].MatchSources[0] != "metadata" {
		t.Fatalf("纯中文短词应由元数据 LIKE 路径命中：%+v", zh.Candidates[0].MatchSources)
	}
	bodyScore := 0.0
	for _, c := range zh.Candidates {
		if c.Message.ID == "msg-body" {
			bodyScore = c.Score
		}
	}
	if zh.Candidates[0].Score <= bodyScore {
		t.Fatalf("主题命中应高于正文命中：subject=%f body=%f", zh.Candidates[0].Score, bodyScore)
	}

	// 英文词元走 FTS5 + LIKE 双路，命中结果应包含两条来源。
	en, err := store.retrieveLocalMailCandidatesAt("acc-search", "invoice", 10, fixedNow)
	if err != nil {
		t.Fatalf("英文词元召回失败：%v", err)
	}
	if len(en.Candidates) < 3 || en.Candidates[0].Message.ID != "msg-subject" {
		t.Fatalf("英文词元召回排序错误：%+v", en.Candidates)
	}
	sources := strings.Join(en.Candidates[0].MatchSources, ",")
	if !strings.Contains(sources, "fts5") || !strings.Contains(sources, "metadata") {
		t.Fatalf("英文词元应同时命中 FTS5 与元数据路径：%+v", en.Candidates[0].MatchSources)
	}
	for i := 1; i < len(en.Candidates); i++ {
		if en.Candidates[i-1].Score < en.Candidates[i].Score {
			t.Fatalf("候选分数应按降序排列：%+v", en.Candidates)
		}
	}

	// 中英文混合查询：英文词元经 FTS5，中文短词经 LIKE，二者都应召回。
	mixed, err := store.retrieveLocalMailCandidatesAt("acc-search", "报销 invoice", 10, fixedNow)
	if err != nil {
		t.Fatalf("混合查询召回失败：%v", err)
	}
	mixedIDs := map[string]bool{}
	for _, c := range mixed.Candidates {
		mixedIDs[c.Message.ID] = true
	}
	if !mixedIDs["msg-subject"] || !mixedIDs["msg-body"] {
		t.Fatalf("混合查询应同时召回主题与正文邮件：%+v", mixed.Candidates)
	}
	if mixed.Candidates[0].Message.ID != "msg-subject" {
		t.Fatalf("混合查询中主题命中应排第一：%+v", mixed.Candidates)
	}

	// 排除词在双路召回中都必须生效。
	excluded, err := store.retrieveLocalMailCandidatesAt("acc-search", "invoice -报销", 10, fixedNow)
	if err != nil {
		t.Fatalf("排除词召回失败：%v", err)
	}
	for _, c := range excluded.Candidates {
		if c.Message.ID == "msg-subject" || c.Message.ID == "msg-body" {
			t.Fatalf("排除词应过滤含“报销”的邮件：%+v", excluded.Candidates)
		}
	}
	if len(excluded.Candidates) == 0 {
		t.Fatalf("排除词不应把无关的 invoice 发件人邮件一并过滤：%+v", excluded.Candidates)
	}

	// 结构化过滤条件在召回中同样生效。
	structured, err := store.retrieveLocalMailCandidatesAt("acc-search", "subject:报销标准 from:finance@example.com is:starred after:7d", 10, fixedNow)
	if err != nil {
		t.Fatalf("结构化召回失败：%v", err)
	}
	if len(structured.Candidates) != 1 || structured.Candidates[0].Message.ID != "msg-subject" {
		t.Fatalf("结构化过滤召回错误：%+v", structured.Candidates)
	}
}

func TestRetrieveLocalMailCandidatesSensitiveHRFiltering(t *testing.T) {
	store := newSearchTestStore(t)
	fixedNow := time.Date(2026, 12, 22, 12, 0, 0, 0, time.Local)
	day := 24 * time.Hour
	msgs := []MessageSummary{
		{
			ID: "msg-normal", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "hr-1",
			Subject: "项目进度通知", SenderName: "项目管理部", SenderEmail: "pm@example.com",
			ReceivedAt: fixedNow.Add(-1 * day).UnixMilli(), BodyPreview: "正常内容",
		},
		{
			ID: "msg-hr-keyword", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "hr-2",
			Subject: "年终奖与调薪通知", SenderName: "人事部", SenderEmail: "hr@example.com",
			ReceivedAt: fixedNow.Add(-2 * day).UnixMilli(), BodyPreview: "请查收",
		},
		{
			ID: "msg-hr-body", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "hr-3",
			Subject: "普通通知公告", SenderName: "行政部", SenderEmail: "admin@example.com",
			ReceivedAt: fixedNow.Add(-3 * day).UnixMilli(), BodyPreview: "详见正文",
		},
		{
			ID: "msg-hr-ai", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "hr-4",
			Subject: "普通会议通知", SenderName: "行政部", SenderEmail: "admin@example.com",
			ReceivedAt: fixedNow.Add(-4 * day).UnixMilli(), BodyPreview: "正常会议安排",
		},
	}
	if err := store.UpsertMessageSummaries(msgs); err != nil {
		t.Fatalf("写入测试邮件失败：%v", err)
	}
	if err := store.SaveCachedBody("msg-hr-body", "text", "", "附件包含 payslip 与薪资明细", 20); err != nil {
		t.Fatalf("写入敏感正文失败：%v", err)
	}
	if err := store.UpsertMessageAIMeta(MessageAIMeta{
		MessageID: "msg-hr-ai", SensitiveHR: true, DecidedAt: fixedNow.UnixMilli(),
	}); err != nil {
		t.Fatalf("写入 AI 敏感标记失败：%v", err)
	}

	result, err := store.retrieveLocalMailCandidatesAt("acc-search", "通知", 10, fixedNow)
	if err != nil {
		t.Fatalf("召回失败：%v", err)
	}
	if len(result.Candidates) != 1 || result.Candidates[0].Message.ID != "msg-normal" {
		t.Fatalf("敏感人事邮件应被排除，仅保留普通邮件：%+v", result.Candidates)
	}
	if result.FilteredSensitiveCount != 3 {
		t.Fatalf("应统计被过滤的敏感邮件数 3，实际 %d", result.FilteredSensitiveCount)
	}
	if len(result.Warnings) != 0 {
		t.Fatalf("普通查询不应有警示：%+v", result.Warnings)
	}
}

func TestRetrieveLocalMailCandidatesConversationSeatCap(t *testing.T) {
	store := newSearchTestStore(t)
	fixedNow := time.Date(2026, 12, 22, 12, 0, 0, 0, time.Local)
	msgs := make([]MessageSummary, 0, 10)
	for i := 0; i < 5; i++ {
		msgs = append(msgs, MessageSummary{
			ID: "msg-long-" + string(rune('a'+i)), AccountID: "acc-search", FolderID: "fld-inbox",
			RemoteID:         "cap-long-" + string(rune('a'+i)),
			ConversationGUID: "conv-long", Subject: "项目周报",
			SenderName: "项目经理", SenderEmail: "pm@example.com",
			ReceivedAt: fixedNow.Add(-time.Duration(1+i) * time.Minute).UnixMilli(),
		})
	}
	msgs = append(msgs, MessageSummary{
		ID: "msg-short", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "cap-short",
		ConversationGUID: "conv-short", Subject: "项目周报",
		SenderName: "同事", SenderEmail: "peer@example.com",
		ReceivedAt: fixedNow.Add(-2 * time.Hour).UnixMilli(),
	})
	for i := 0; i < 4; i++ {
		msgs = append(msgs, MessageSummary{
			ID: "msg-cid-" + string(rune('a'+i)), AccountID: "acc-search", FolderID: "fld-inbox",
			RemoteID:       "cap-cid-" + string(rune('a'+i)),
			ConversationID: "cid-only", Subject: "项目周报",
			SenderName: "同事", SenderEmail: "peer@example.com",
			ReceivedAt: fixedNow.Add(-3*time.Hour - time.Duration(i)*time.Minute).UnixMilli(),
		})
	}
	if err := store.UpsertMessageSummaries(msgs); err != nil {
		t.Fatalf("写入会话测试邮件失败：%v", err)
	}

	result, err := store.retrieveLocalMailCandidatesAt("acc-search", "项目周报", 20, fixedNow)
	if err != nil {
		t.Fatalf("召回失败：%v", err)
	}
	seats := map[string]int{}
	for _, c := range result.Candidates {
		key := conversationSeatKey(c.Message)
		seats[key]++
	}
	if seats["guid:conv-long"] != 3 {
		t.Fatalf("同一 conversation_guid 最多占 3 席，实际 %d：%+v", seats["guid:conv-long"], result.Candidates)
	}
	if seats["cid:cid-only"] != 3 {
		t.Fatalf("conversation_guid 缺失时应按 conversation_id 限 3 席，实际 %d", seats["cid:cid-only"])
	}
	if seats["guid:conv-short"] != 1 {
		t.Fatalf("其他会话不应受影响，实际 %d", seats["guid:conv-short"])
	}
	if len(result.Candidates) != 7 {
		t.Fatalf("应返回 3+3+1 共 7 条候选，实际 %d", len(result.Candidates))
	}
}

func TestRetrieveLocalMailCandidatesExcludesBccJunkAndDeleted(t *testing.T) {
	store := newSearchTestStore(t)
	fixedNow := time.Date(2026, 12, 22, 12, 0, 0, 0, time.Local)
	msgs := []MessageSummary{
		{
			ID: "msg-bcc-only", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "bcc-ret-1",
			Subject: "普通邮件", SenderName: "同事", SenderEmail: "peer@example.com",
			BodyPreview: "普通内容", ReceivedAt: fixedNow.Add(-time.Hour).UnixMilli(),
		},
		{
			ID: "msg-inbox-hit", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "bcc-ret-2",
			Subject: "报销说明", SenderName: "财务", SenderEmail: "finance@example.com",
			BodyPreview: "正常报销流程", ReceivedAt: fixedNow.Add(-2 * time.Hour).UnixMilli(),
		},
		{
			ID: "msg-junk-hit", AccountID: "acc-search", FolderID: "fld-junk", RemoteID: "bcc-ret-3",
			Subject: "报销广告", SenderName: "推广", SenderEmail: "promo@example.net",
			ReceivedAt: fixedNow.Add(-3 * time.Hour).UnixMilli(),
		},
		{
			ID: "msg-deleted-hit", AccountID: "acc-search", FolderID: "fld-deleted", RemoteID: "bcc-ret-4",
			Subject: "报销已删除", SenderName: "同事", SenderEmail: "peer@example.net",
			ReceivedAt: fixedNow.Add(-4 * time.Hour).UnixMilli(),
		},
	}
	if err := store.UpsertMessageSummaries(msgs); err != nil {
		t.Fatalf("写入测试邮件失败：%v", err)
	}
	if err := store.SaveCachedBodyWithBcc("msg-bcc-only", "text", "", "普通正文",
		[]EmailAddress{{Name: "密送", Email: "hidden-bcc@example.com"}}, 20); err != nil {
		t.Fatalf("写入密送失败：%v", err)
	}

	bccResult, err := store.retrieveLocalMailCandidatesAt("acc-search", "hidden-bcc@example.com", 10, fixedNow)
	if err != nil {
		t.Fatalf("密送召回失败：%v", err)
	}
	if len(bccResult.Candidates) != 0 {
		t.Fatalf("关键词召回不得命中 bcc_json：%+v", bccResult.Candidates)
	}

	normal, err := store.retrieveLocalMailCandidatesAt("acc-search", "报销", 10, fixedNow)
	if err != nil {
		t.Fatalf("默认召回失败：%v", err)
	}
	if len(normal.Candidates) != 1 || normal.Candidates[0].Message.ID != "msg-inbox-hit" {
		t.Fatalf("默认召回应排除 deleted/junk：%+v", normal.Candidates)
	}
	junk, err := store.retrieveLocalMailCandidatesAt("acc-search", "in:junk 报销", 10, fixedNow)
	if err != nil {
		t.Fatalf("in:junk 召回失败：%v", err)
	}
	if len(junk.Candidates) != 1 || junk.Candidates[0].Message.ID != "msg-junk-hit" {
		t.Fatalf("显式 in:junk 应可召回垃圾邮件：%+v", junk.Candidates)
	}
	deleted, err := store.retrieveLocalMailCandidatesAt("acc-search", "in:deleted 报销", 10, fixedNow)
	if err != nil {
		t.Fatalf("in:deleted 召回失败：%v", err)
	}
	if len(deleted.Candidates) != 1 || deleted.Candidates[0].Message.ID != "msg-deleted-hit" {
		t.Fatalf("显式 in:deleted 应可召回已删除邮件：%+v", deleted.Candidates)
	}
}

func TestRetrieveLocalMailCandidatesEmptyStructuredAndSafeFTS(t *testing.T) {
	store := newSearchTestStore(t)
	fixedNow := time.Date(2026, 12, 22, 12, 0, 0, 0, time.Local)
	msgs := []MessageSummary{
		{
			ID: "msg-unread", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "safe-1",
			Subject: "invoice 报销 api-key 说明", SenderName: "同事", SenderEmail: "peer@example.com",
			BodyPreview: "含 api-key 的正文", ReceivedAt: fixedNow.Add(-time.Hour).UnixMilli(),
		},
		{
			ID: "msg-read", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "safe-2",
			Subject: "已读邮件", SenderName: "同事", SenderEmail: "peer@example.com",
			BodyPreview: "正常内容", ReceivedAt: fixedNow.Add(-48 * time.Hour).UnixMilli(), IsRead: true,
		},
	}
	if err := store.UpsertMessageSummaries(msgs); err != nil {
		t.Fatalf("写入测试邮件失败：%v", err)
	}
	if err := store.UpsertMessageAIMeta(MessageAIMeta{
		MessageID: "msg-unread", Category: "action", IntentLabel: "VIP 必看",
		Priority: "high", DecidedAt: fixedNow.UnixMilli(), DecisionSource: DecisionSourceRuleVIP,
	}); err != nil {
		t.Fatalf("写入 VIP 元数据失败：%v", err)
	}

	empty, err := store.retrieveLocalMailCandidatesAt("acc-search", "   ", 10, fixedNow)
	if err != nil || len(empty.Candidates) != 0 {
		t.Fatalf("空查询不应返回候选：err=%v result=%+v", err, empty)
	}

	unread, err := store.retrieveLocalMailCandidatesAt("acc-search", "is:unread", 10, fixedNow)
	if err != nil {
		t.Fatalf("纯结构化过滤召回失败：%v", err)
	}
	if len(unread.Candidates) != 1 || unread.Candidates[0].Message.ID != "msg-unread" {
		t.Fatalf("is:unread 应只召回未读邮件：%+v", unread.Candidates)
	}

	vip, err := store.retrieveLocalMailCandidatesAt("acc-search", "is:vip", 10, fixedNow)
	if err != nil || len(vip.Candidates) != 1 || vip.Candidates[0].Message.ID != "msg-unread" || len(vip.Warnings) != 0 {
		t.Fatalf("is:vip 应关联 rule_vip 命中 VIP 邮件且无警示：err=%v result=%+v", err, vip)
	}

	// FTS5 语法元字符必须被安全剥离，不得导致 SQL/MATCH 语法错误。
	for _, raw := range []string{`"*invoice*"`, `(api) ^foo *bar* "api-key"`, `"^" -foo`, `"`} {
		result, err := store.retrieveLocalMailCandidatesAt("acc-search", raw, 10, fixedNow)
		if err != nil {
			t.Fatalf("查询 %q 不应因 FTS5 元字符报错：%v", raw, err)
		}
		if raw == `"*invoice*"` || raw == `(api) ^foo *bar* "api-key"` {
			if len(result.Candidates) == 0 || result.Candidates[0].Message.ID != "msg-unread" {
				t.Fatalf("查询 %q 应命中含 invoice/api-key 的邮件：%+v", raw, result.Candidates)
			}
		}
	}
}
