package main

import (
	"context"
	"strings"
	"testing"
	"time"
)

func newSearchTestStore(t *testing.T) *MailStore {
	t.Helper()
	store, err := openMailStore(t.TempDir())
	if err != nil {
		t.Fatalf("打开测试数据库失败：%v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.UpsertAccount(Account{
		ID: "acc-search", Label: "测试邮箱", Email: "me@example.com", Provider: ProviderIMAP,
	}); err != nil {
		t.Fatalf("写入测试账号失败：%v", err)
	}
	folders := []Folder{
		{ID: "fld-inbox", AccountID: "acc-search", RemoteID: "INBOX", DisplayName: "收件箱", FolderType: "inbox"},
		{ID: "fld-sent", AccountID: "acc-search", RemoteID: "Sent", DisplayName: "已发送", FolderType: "sent"},
		{ID: "fld-drafts", AccountID: "acc-search", RemoteID: "Drafts", DisplayName: "草稿箱", FolderType: "drafts"},
		{ID: "fld-archive", AccountID: "acc-search", RemoteID: "Archive", DisplayName: "归档", FolderType: "archive"},
		{ID: "fld-junk", AccountID: "acc-search", RemoteID: "Junk", DisplayName: "垃圾邮件", FolderType: "junk"},
		{ID: "fld-deleted", AccountID: "acc-search", RemoteID: "Deleted", DisplayName: "已删除", FolderType: "deleted"},
	}
	if err := store.UpsertFolders(folders); err != nil {
		t.Fatalf("写入测试文件夹失败：%v", err)
	}
	return store
}

func seedSearchFixture(t *testing.T, store *MailStore) (now time.Time) {
	t.Helper()
	now = time.Now()
	day := 24 * time.Hour
	msgs := []MessageSummary{
		{
			ID: "msg-unread-att", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "1",
			ConversationGUID: "conv-unread", Subject: "季度复盘 报销标准",
			SenderName: "张明", SenderEmail: "alice@company.example",
			To:          []EmailAddress{{Name: "Bob", Email: "bob@partner.example"}},
			Cc:          []EmailAddress{{Name: "Carol", Email: "carol@partner.example"}},
			ReceivedAt:  now.Add(-2 * day).UnixMilli(),
			BodyPreview: "请查收附件",
			IsRead:      false, HasAttachments: true, LocalStarred: true,
		},
		{
			ID: "msg-read-body", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "2",
			ConversationGUID: "conv-read", Subject: "普通通知",
			SenderName: "Bob", SenderEmail: "bob@partner.example",
			To:          []EmailAddress{{Name: "我", Email: "me@example.com"}},
			ReceivedAt:  now.Add(-10 * day).UnixMilli(),
			BodyPreview: "无附件", IsRead: true,
		},
		{
			ID: "msg-old", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "3",
			ConversationGUID: "conv-old", Subject: "历史项目回顾",
			SenderName: "旧同事", SenderEmail: "old@example.org",
			To:         []EmailAddress{{Name: "我", Email: "me@example.com"}},
			ReceivedAt: now.Add(-45 * day).UnixMilli(),
			IsRead:     true,
		},
		{
			ID: "msg-sent", AccountID: "acc-search", FolderID: "fld-sent", RemoteID: "4",
			ConversationGUID: "conv-unread", Subject: "回复季度复盘",
			SenderName: "我", SenderEmail: "me@example.com",
			To:         []EmailAddress{{Name: "张明", Email: "alice@company.example"}},
			ReceivedAt: now.Add(-1 * day).UnixMilli(),
			IsRead:     true,
		},
		{
			ID: "msg-archived", AccountID: "acc-search", FolderID: "fld-archive", RemoteID: "5",
			ConversationGUID: "conv-arch", Subject: "已归档预算",
			SenderName: "财务", SenderEmail: "finance@example.com",
			ReceivedAt:        now.Add(-5 * day).UnixMilli(),
			LocalArchived:     true,
			LocalSnoozedUntil: now.Add(24 * time.Hour).Format(time.RFC3339),
			IsRead:            true,
		},
		{
			ID: "msg-junk", AccountID: "acc-search", FolderID: "fld-junk", RemoteID: "6",
			ConversationGUID: "conv-junk", Subject: "报销广告",
			SenderName: "推广", SenderEmail: "promo@example.net",
			ReceivedAt: now.Add(-1 * day).UnixMilli(),
			IsRead:     false,
		},
		{
			ID: "msg-deleted", AccountID: "acc-search", FolderID: "fld-deleted", RemoteID: "7",
			ConversationGUID: "conv-deleted", Subject: "报销已删除",
			SenderName: "同事", SenderEmail: "peer@example.net",
			ReceivedAt: now.Add(-1 * day).UnixMilli(),
			IsRead:     true,
		},
		{
			ID: "msg-noisy", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "8",
			ConversationGUID: "conv-noisy", Subject: "报销标准 测试版",
			SenderName: "测试", SenderEmail: "qa@example.net",
			ReceivedAt: now.Add(-3 * day).UnixMilli(),
			IsRead:     true,
		},
		{
			ID: "msg-draft", AccountID: "acc-search", FolderID: "fld-drafts", RemoteID: "9",
			ConversationGUID: "conv-draft", Subject: "草稿内容",
			SenderName: "我", SenderEmail: "me@example.com",
			ReceivedAt: now.Add(-3 * time.Hour).UnixMilli(),
			IsRead:     true,
		},
		{
			ID: "msg-foo", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "10",
			ConversationGUID: "conv-foo", Subject: "foo:bar 字面关键词",
			SenderName: "同事", SenderEmail: "peer@example.net",
			ReceivedAt: now.Add(-4 * day).UnixMilli(),
			IsRead:     true,
		},
	}
	if err := store.UpsertMessageSummaries(msgs); err != nil {
		t.Fatalf("写入测试邮件失败：%v", err)
	}
	if err := store.SaveCachedBody("msg-unread-att", "text", "", "季度报销 invoice 说明", 20); err != nil {
		t.Fatalf("写入正文失败：%v", err)
	}
	if err := store.SaveCachedBody("msg-old", "text", "", "老项目的历史正文", 20); err != nil {
		t.Fatalf("写入正文失败：%v", err)
	}
	return now
}

func TestParseStructuredSearchQueryAllSyntax(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 30, 0, 0, time.Local)
	raw := `from:alice@company.example to:bob@partner.example subject:季度复盘 has:attachment is:unread is:starred is:archived is:snoozed in:inbox after:2026-12-01 before:30d "报销标准" -测试`
	q := parseStructuredSearchQueryAt(raw, now)
	if len(q.From) != 1 || q.From[0] != "alice@company.example" {
		t.Fatalf("from 解析错误：%+v", q.From)
	}
	if len(q.To) != 1 || q.To[0] != "bob@partner.example" {
		t.Fatalf("to 解析错误：%+v", q.To)
	}
	if len(q.Subject) != 1 || q.Subject[0] != "季度复盘" {
		t.Fatalf("subject 解析错误：%+v", q.Subject)
	}
	if !q.HasAttachment {
		t.Fatal("has:attachment 未生效")
	}
	if q.IsUnread == nil || !*q.IsUnread {
		t.Fatalf("is:unread 未生效：%+v", q.IsUnread)
	}
	if !q.IsStarred || !q.IsArchived || !q.IsSnoozed {
		t.Fatalf("is:starred/archived/snoozed 未生效：%+v", q)
	}
	if len(q.Folders) != 1 || q.Folders[0] != "inbox" {
		t.Fatalf("in:inbox 解析错误：%+v", q.Folders)
	}
	wantAfter := time.Date(2026, 12, 1, 0, 0, 0, 0, time.Local).UnixMilli()
	if q.After != wantAfter {
		t.Fatalf("after:2026-12-01 应换算本地零点 %d，实际 %d", wantAfter, q.After)
	}
	wantBefore := now.Add(-30 * 24 * time.Hour).UnixMilli()
	if q.Before != wantBefore {
		t.Fatalf("before:30d 应为 %d，实际 %d", wantBefore, q.Before)
	}
	if len(q.Phrases) != 1 || q.Phrases[0] != "报销标准" {
		t.Fatalf("引号短语解析错误：%+v", q.Phrases)
	}
	if len(q.Excluded) != 1 || q.Excluded[0] != "测试" {
		t.Fatalf("-排除词解析错误：%+v", q.Excluded)
	}
	if len(q.Warnings) != 0 {
		t.Fatalf("合法语法不应产生警示：%+v", q.Warnings)
	}

	readQuery := parseStructuredSearchQueryAt("is:read in:sent after:7d from:张 subject:\"季度 复盘\"", now)
	if readQuery.IsUnread == nil || *readQuery.IsUnread {
		t.Fatalf("is:read 应解析为已读过滤：%+v", readQuery.IsUnread)
	}
	if len(readQuery.Folders) != 1 || readQuery.Folders[0] != "sent" {
		t.Fatalf("in:sent 解析错误：%+v", readQuery.Folders)
	}
	wantSevenDays := now.Add(-7 * 24 * time.Hour).UnixMilli()
	if readQuery.After != wantSevenDays {
		t.Fatalf("after:7d 应为 %d，实际 %d", wantSevenDays, readQuery.After)
	}
	if len(readQuery.From) != 1 || readQuery.From[0] != "张" {
		t.Fatalf("中文 from: 解析错误：%+v", readQuery.From)
	}
	if len(readQuery.Subject) != 1 || readQuery.Subject[0] != "季度 复盘" {
		t.Fatalf("带空格引号 subject 解析错误：%+v", readQuery.Subject)
	}
	if readQuery.FreeText() != "" {
		t.Fatalf("仅过滤条件不应产生远端自由关键词，实际 %q", readQuery.FreeText())
	}
	freeText := parseStructuredSearchQueryAt(`报销 invoice "季度 复盘"`, now).FreeText()
	if freeText != `报销 invoice "季度 复盘"` {
		t.Fatalf("FreeText 应保留关键词与短语，实际 %q", freeText)
	}

	vip := parseStructuredSearchQueryAt("is:vip", now)
	if !vip.IsVIP || len(vip.Warnings) != 0 {
		t.Fatalf("is:vip 应被解析为 VIP 过滤且不再给出占位警示：%+v", vip)
	}

	fallback := parseStructuredSearchQueryAt(`foo:bar after:notadate is:bogus has:bogus in:bogus subject:`, now)
	if len(fallback.Warnings) < 5 {
		t.Fatalf("非法语法应产生温和警示：%+v", fallback.Warnings)
	}
	keywords := strings.Join(fallback.Keywords, " ")
	for _, want := range []string{"foo:bar", "after:notadate", "is:bogus", "has:bogus", "in:bogus"} {
		if !strings.Contains(keywords, want) {
			t.Fatalf("非法语法 %q 应退化为普通关键词，实际 %q", want, keywords)
		}
	}
	if len(fallback.Subject) != 0 {
		t.Fatalf("空 subject: 应忽略而非作为条件：%+v", fallback.Subject)
	}
}

func TestStructuredSearchPredicateUsesParameterPlaceholders(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 30, 0, 0, time.Local)
	parsed := parseStructuredSearchQueryAt(`subject:"' OR 1=1 --"`, now)
	predicate, args := buildStructuredSearchPredicate(parsed, structuredPredicateOptions{
		IncludeKeywords:    true,
		IncludeExcluded:    true,
		ExcludeDeletedJunk: true,
	})
	if strings.Contains(predicate, "OR 1=1") {
		t.Fatalf("用户输入不得拼入 SQL：%s", predicate)
	}
	found := false
	for _, arg := range args {
		if s, ok := arg.(string); ok && s == "%' OR 1=1 --%" {
			found = true
		}
	}
	if !found {
		t.Fatalf("用户输入应通过占位符参数传递：%+v", args)
	}

	wildcard := parseStructuredSearchQueryAt("subject:50%_off", now)
	_, wildcardArgs := buildStructuredSearchPredicate(wildcard, structuredPredicateOptions{IncludeKeywords: true, IncludeExcluded: true})
	if len(wildcardArgs) == 0 || wildcardArgs[0] != `%50\%\_off%` {
		t.Fatalf("LIKE 通配符应被转义：%+v", wildcardArgs)
	}
}

func TestSearchLocalStructuredFiltersAndFallback(t *testing.T) {
	store := newSearchTestStore(t)
	seedSearchFixture(t, store)
	if err := store.UpsertMessageAIMeta(MessageAIMeta{
		MessageID: "msg-unread-att", Category: "action", IntentLabel: "VIP 必看",
		Priority: "high", DecidedAt: time.Now().UnixMilli(), DecisionSource: DecisionSourceRuleVIP,
	}); err != nil {
		t.Fatalf("写入 VIP 元数据失败：%v", err)
	}

	assertHits := func(query string, want, forbid []string) LocalSearchResult {
		t.Helper()
		res, err := store.SearchLocalStructured("acc-search", query, 30)
		if err != nil {
			t.Fatalf("搜索 %q 失败：%v", query, err)
		}
		got := make(map[string]bool, len(res.Matches))
		for _, m := range res.Matches {
			got[m.ID] = true
		}
		for _, id := range want {
			if !got[id] {
				t.Errorf("搜索 %q 应命中 %s，实际 %v", query, id, got)
			}
		}
		for _, id := range forbid {
			if got[id] {
				t.Errorf("搜索 %q 不应命中 %s，实际 %v", query, id, got)
			}
		}
		return res
	}

	assertHits("from:alice@company.example is:unread has:attachment", []string{"msg-unread-att"}, []string{"msg-read-body", "msg-old", "msg-sent"})
	assertHits("from:张", []string{"msg-unread-att"}, []string{"msg-read-body"})
	assertHits("to:bob@partner.example", []string{"msg-unread-att"}, []string{"msg-sent", "msg-read-body"})
	assertHits("to:carol@partner.example", []string{"msg-unread-att"}, []string{"msg-sent"})
	assertHits("subject:季度复盘", []string{"msg-unread-att", "msg-sent"}, []string{"msg-noisy"})
	assertHits(`"报销标准" -测试`, []string{"msg-unread-att"}, []string{"msg-noisy", "msg-junk", "msg-deleted"})
	assertHits("is:read", []string{"msg-read-body", "msg-old", "msg-sent", "msg-archived"}, []string{"msg-unread-att"})
	assertHits("is:starred", []string{"msg-unread-att"}, []string{"msg-read-body"})
	assertHits("is:archived", []string{"msg-archived"}, []string{"msg-unread-att"})
	assertHits("is:snoozed", []string{"msg-archived"}, []string{"msg-unread-att"})
	assertHits("in:sent", []string{"msg-sent"}, []string{"msg-unread-att", "msg-read-body"})
	assertHits("in:drafts", []string{"msg-draft"}, []string{"msg-unread-att"})
	assertHits("in:archive", []string{"msg-archived"}, []string{"msg-unread-att"})

	// 默认排除 deleted/junk；显式 in: 才可检索。
	assertHits("报销", []string{"msg-unread-att", "msg-noisy"}, []string{"msg-junk", "msg-deleted"})
	assertHits("in:junk 报销", []string{"msg-junk"}, []string{"msg-unread-att", "msg-deleted"})
	assertHits("in:deleted 报销", []string{"msg-deleted"}, []string{"msg-unread-att", "msg-junk"})

	// 相对时间与绝对日期。
	assertHits("after:7d", []string{"msg-unread-att", "msg-sent", "msg-archived", "msg-draft", "msg-noisy"}, []string{"msg-old", "msg-read-body"})
	assertHits("before:30d", []string{"msg-old"}, []string{"msg-unread-att", "msg-read-body"})
	cutoff := time.Now().Add(-15 * 24 * time.Hour).Format("2006-01-02")
	assertHits("after:"+cutoff, []string{"msg-unread-att", "msg-read-body", "msg-sent"}, []string{"msg-old"})
	assertHits("before:"+cutoff, []string{"msg-old"}, []string{"msg-read-body"})

	// 未知语法温和退化为普通关键词，并返回警示。
	fallback := assertHits("foo:bar", []string{"msg-foo"}, []string{"msg-unread-att"})
	if len(fallback.Warnings) == 0 || len(fallback.Query.Warnings) == 0 {
		t.Fatalf("未知语法应返回警示：%+v", fallback)
	}

	// is:vip 关联本机 VIP 规则的 decision_source='rule_vip'。
	vip := assertHits("is:vip", []string{"msg-unread-att"}, []string{"msg-read-body", "msg-old"})
	if len(vip.Warnings) != 0 {
		t.Fatalf("is:vip 不应再返回占位警示：%+v", vip.Warnings)
	}

	// 空过滤条件不应退化成整库匹配。
	empty := assertHits("subject:", nil, []string{"msg-unread-att", "msg-read-body"})
	if len(empty.Matches) != 0 || len(empty.Warnings) == 0 {
		t.Fatalf("空 subject: 应无命中并给出警示：%+v", empty)
	}

	// SQL 注入载荷不得破坏查询语义。
	injection := assertHits(`subject:"' OR 1=1 --"`, nil, []string{"msg-unread-att", "msg-read-body", "msg-old"})
	if len(injection.Matches) != 0 {
		t.Fatalf("SQL 注入载荷不应命中任何邮件：%+v", injection.Matches)
	}

	// LIKE 通配符按字面匹配。
	if err := store.UpsertMessageSummaries([]MessageSummary{{
		ID: "msg-wildcard-lit", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "wild-lit",
		Subject: "50%_off 折扣", SenderEmail: "promo@example.net", ReceivedAt: time.Now().UnixMilli(), IsRead: true,
	}}); err != nil {
		t.Fatalf("写入通配符测试邮件失败：%v", err)
	}
	assertHits("subject:50%_off", []string{"msg-wildcard-lit"}, []string{"msg-unread-att"})
}

func TestSearchMessagesCarriesParsedQueryAndWarnings(t *testing.T) {
	store := newSearchTestStore(t)
	seedSearchFixture(t, store)
	svc := &MailService{store: store}
	if err := store.UpsertMessageAIMeta(MessageAIMeta{
		MessageID: "msg-unread-att", Category: "action", IntentLabel: "VIP 必看",
		Priority: "high", DecidedAt: time.Now().UnixMilli(), DecisionSource: DecisionSourceRuleVIP,
	}); err != nil {
		t.Fatalf("写入 VIP 元数据失败：%v", err)
	}

	res, err := svc.SearchMessages(context.Background(), SearchRequest{
		AccountID:     "acc-search",
		Query:         "is:unread has:attachment after:7d",
		IncludeRemote: true,
		Limit:         20,
	})
	if err != nil {
		t.Fatalf("SearchMessages 失败：%v", err)
	}
	if res.Parsed == nil || res.Parsed.IsUnread == nil || !*res.Parsed.IsUnread || !res.Parsed.HasAttachment {
		t.Fatalf("SearchMessages 应回传解析后的结构化查询：%+v", res.Parsed)
	}
	if res.RemoteSearched {
		t.Fatal("纯结构化过滤条件没有自由关键词时不应发起远端检索")
	}
	if len(res.LocalMatches) != 1 || res.LocalMatches[0].ID != "msg-unread-att" {
		t.Fatalf("结构化本地检索命中错误：%+v", res.LocalMatches)
	}

	vipRes, err := svc.SearchMessages(context.Background(), SearchRequest{
		AccountID: "acc-search",
		Query:     "is:vip",
		Limit:     10,
	})
	if err != nil || len(vipRes.Warnings) != 0 || len(vipRes.LocalMatches) != 1 || vipRes.LocalMatches[0].ID != "msg-unread-att" {
		t.Fatalf("SearchMessages 应命中 VIP 邮件且无警示：err=%v res=%+v", err, vipRes)
	}

	parsed := svc.ParseSearchQuery(`from:alice@company.example is:unread`)
	if len(parsed.From) != 1 || parsed.IsUnread == nil || !*parsed.IsUnread {
		t.Fatalf("ParseSearchQuery 解析错误：%+v", parsed)
	}
}
