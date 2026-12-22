package main

import (
	"sort"
	"testing"
	"time"
)

func listMessageIDs(t *testing.T, store *MailStore, q MessageListQuery) []string {
	t.Helper()
	rows, err := store.ListMessages(q)
	if err != nil {
		t.Fatalf("ListMessages(%+v) 失败：%v", q, err)
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	sort.Strings(ids)
	return ids
}

func assertMessageIDs(t *testing.T, label string, got, want []string) {
	t.Helper()
	wantSorted := append([]string(nil), want...)
	sort.Strings(wantSorted)
	if len(got) != len(wantSorted) {
		t.Fatalf("%s：期望 %v，实际 %v", label, wantSorted, got)
	}
	for i := range wantSorted {
		if got[i] != wantSorted[i] {
			t.Fatalf("%s：期望 %v，实际 %v", label, wantSorted, got)
		}
	}
}

func seedListFilterFixture(t *testing.T, store *MailStore) {
	t.Helper()
	now := time.Now()
	day := 24 * time.Hour
	if err := store.UpsertAccount(Account{
		ID: "acc-other", Label: "第二邮箱", Email: "other@example.com", Provider: ProviderIMAP,
	}); err != nil {
		t.Fatalf("写入第二账号失败：%v", err)
	}
	if err := store.UpsertAccount(Account{
		ID: "acc-paused", Label: "暂停邮箱", Email: "paused@example.com", Provider: ProviderIMAP, Paused: true,
	}); err != nil {
		t.Fatalf("写入暂停账号失败：%v", err)
	}
	if err := store.UpsertFolders([]Folder{
		{ID: "fld-inbox-other", AccountID: "acc-other", RemoteID: "INBOX", DisplayName: "收件箱", FolderType: "inbox"},
		{ID: "fld-inbox-paused", AccountID: "acc-paused", RemoteID: "INBOX", DisplayName: "收件箱", FolderType: "inbox"},
	}); err != nil {
		t.Fatalf("写入测试文件夹失败：%v", err)
	}

	msgs := []MessageSummary{
		{
			ID: "m-unread-att-star", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "lf-1",
			ConversationGUID: "conv-list-1", Subject: "未读附件星标", SenderEmail: "one@example.net",
			ReceivedAt: now.Add(-1 * day).UnixMilli(), IsRead: false, HasAttachments: true, LocalStarred: true,
		},
		{
			ID: "m-read-att", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "lf-2",
			ConversationGUID: "conv-list-2", Subject: "已读附件", SenderEmail: "two@example.net",
			ReceivedAt: now.Add(-2 * day).UnixMilli(), IsRead: true, HasAttachments: true,
		},
		{
			ID: "m-unread-plain", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "lf-3",
			ConversationGUID: "conv-list-3", Subject: "未读纯文本", SenderEmail: "three@example.net",
			ReceivedAt: now.Add(-3 * day).UnixMilli(), IsRead: false,
		},
		{
			ID: "m-read-star", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "lf-4",
			ConversationGUID: "conv-list-4", Subject: "已读星标", SenderEmail: "four@example.net",
			ReceivedAt: now.Add(-4 * day).UnixMilli(), IsRead: true, LocalStarred: true,
		},
		{
			ID: "m-archived-star", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "lf-5",
			ConversationGUID: "conv-list-5", Subject: "已归档星标", SenderEmail: "five@example.net",
			ReceivedAt: now.Add(-5 * day).UnixMilli(), IsRead: true, LocalStarred: true, LocalArchived: true,
		},
		{
			ID: "m-snoozed-unread-att", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "lf-6",
			ConversationGUID: "conv-list-6", Subject: "稍后未读附件", SenderEmail: "six@example.net",
			ReceivedAt: now.Add(-6 * day).UnixMilli(), IsRead: false, HasAttachments: true,
			LocalSnoozedUntil: now.Add(24 * time.Hour).Format(time.RFC3339),
		},
		{
			ID: "m-remote-search", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "lf-7",
			ConversationGUID: "conv-list-7", Subject: "远端历史缓存", SenderEmail: "seven@example.net",
			ReceivedAt: now.Add(-7 * day).UnixMilli(), IsRead: false, HasAttachments: true, LocalStarred: true, Source: "remote-search",
		},
		{
			ID: "m-sent-unread-att", AccountID: "acc-search", FolderID: "fld-sent", RemoteID: "lf-8",
			ConversationGUID: "conv-list-8", Subject: "已发送未读附件", SenderEmail: "eight@example.net",
			ReceivedAt: now.Add(-8 * day).UnixMilli(), IsRead: false, HasAttachments: true,
		},
		{
			ID: "m-other-unread-att-star", AccountID: "acc-other", FolderID: "fld-inbox-other", RemoteID: "lf-9",
			ConversationGUID: "conv-list-9", Subject: "另一账号未读附件星标", SenderEmail: "nine@example.net",
			ReceivedAt: now.Add(-1 * time.Hour).UnixMilli(), IsRead: false, HasAttachments: true, LocalStarred: true,
		},
		{
			ID: "m-paused-unread-att-star", AccountID: "acc-paused", FolderID: "fld-inbox-paused", RemoteID: "lf-10",
			ConversationGUID: "conv-list-10", Subject: "暂停账号未读附件星标", SenderEmail: "ten@example.net",
			ReceivedAt: now.Add(-1 * time.Hour).UnixMilli(), IsRead: false, HasAttachments: true, LocalStarred: true,
		},
	}
	if err := store.UpsertMessageSummaries(msgs); err != nil {
		t.Fatalf("写入列表筛选测试邮件失败：%v", err)
	}
}

func TestListMessagesQuickFiltersSingleAndCombined(t *testing.T) {
	store := newSearchTestStore(t)
	seedListFilterFixture(t, store)

	assertMessageIDs(t, "收件箱无筛选",
		listMessageIDs(t, store, MessageListQuery{AccountID: "acc-search", View: "inbox"}),
		[]string{"m-unread-att-star", "m-read-att", "m-unread-plain", "m-read-star"})

	assertMessageIDs(t, "仅未读",
		listMessageIDs(t, store, MessageListQuery{AccountID: "acc-search", View: "inbox", UnreadOnly: true}),
		[]string{"m-unread-att-star", "m-unread-plain"})

	assertMessageIDs(t, "仅有附件",
		listMessageIDs(t, store, MessageListQuery{AccountID: "acc-search", View: "inbox", HasAttachmentsOnly: true}),
		[]string{"m-unread-att-star", "m-read-att"})

	assertMessageIDs(t, "仅星标",
		listMessageIDs(t, store, MessageListQuery{AccountID: "acc-search", View: "inbox", StarredOnly: true}),
		[]string{"m-unread-att-star", "m-read-star"})

	assertMessageIDs(t, "未读 + 有附件",
		listMessageIDs(t, store, MessageListQuery{AccountID: "acc-search", View: "inbox", UnreadOnly: true, HasAttachmentsOnly: true}),
		[]string{"m-unread-att-star"})

	assertMessageIDs(t, "未读 + 星标",
		listMessageIDs(t, store, MessageListQuery{AccountID: "acc-search", View: "inbox", UnreadOnly: true, StarredOnly: true}),
		[]string{"m-unread-att-star"})

	assertMessageIDs(t, "有附件 + 星标",
		listMessageIDs(t, store, MessageListQuery{AccountID: "acc-search", View: "inbox", HasAttachmentsOnly: true, StarredOnly: true}),
		[]string{"m-unread-att-star"})

	assertMessageIDs(t, "未读 + 有附件 + 星标",
		listMessageIDs(t, store, MessageListQuery{AccountID: "acc-search", View: "inbox", UnreadOnly: true, HasAttachmentsOnly: true, StarredOnly: true}),
		[]string{"m-unread-att-star"})
}

func TestListMessagesQuickFiltersCombineWithViewsAndAccounts(t *testing.T) {
	store := newSearchTestStore(t)
	seedListFilterFixture(t, store)

	assertMessageIDs(t, "归档 + 星标",
		listMessageIDs(t, store, MessageListQuery{AccountID: "acc-search", View: "archived", StarredOnly: true}),
		[]string{"m-archived-star"})

	assertMessageIDs(t, "稍后 + 有附件",
		listMessageIDs(t, store, MessageListQuery{AccountID: "acc-search", View: "snoozed", HasAttachmentsOnly: true}),
		[]string{"m-snoozed-unread-att"})

	assertMessageIDs(t, "文件夹 + 未读 + 有附件",
		listMessageIDs(t, store, MessageListQuery{AccountID: "acc-search", FolderID: "fld-sent", View: "folder", UnreadOnly: true, HasAttachmentsOnly: true}),
		[]string{"m-sent-unread-att"})

	assertMessageIDs(t, "未读视图 + 星标",
		listMessageIDs(t, store, MessageListQuery{AccountID: "acc-search", View: "unread", StarredOnly: true}),
		[]string{"m-unread-att-star"})

	// accountId=all 聚合未暂停账号，排除暂停账号与远端搜索缓存。
	assertMessageIDs(t, "全部账号 + 三重筛选",
		listMessageIDs(t, store, MessageListQuery{AccountID: "all", View: "inbox", UnreadOnly: true, HasAttachmentsOnly: true, StarredOnly: true}),
		[]string{"m-unread-att-star", "m-other-unread-att-star"})
}

func TestListMessagesQuickFiltersWithPaginationAndStarredView(t *testing.T) {
	store := newSearchTestStore(t)
	seedListFilterFixture(t, store)

	firstPage := listMessageIDs(t, store, MessageListQuery{
		AccountID: "acc-search", View: "inbox", HasAttachmentsOnly: true, Limit: 1, Offset: 0,
	})
	assertMessageIDs(t, "筛选后分页第一页", firstPage, []string{"m-unread-att-star"})

	secondPage := listMessageIDs(t, store, MessageListQuery{
		AccountID: "acc-search", View: "inbox", HasAttachmentsOnly: true, Limit: 1, Offset: 1,
	})
	assertMessageIDs(t, "筛选后分页第二页", secondPage, []string{"m-read-att"})

	assertMessageIDs(t, "星标视图 + 未读",
		listMessageIDs(t, store, MessageListQuery{AccountID: "acc-search", View: "starred", UnreadOnly: true}),
		[]string{"m-unread-att-star"})

	assertMessageIDs(t, "星标视图 + 有附件",
		listMessageIDs(t, store, MessageListQuery{AccountID: "acc-search", View: "starred", HasAttachmentsOnly: true}),
		[]string{"m-unread-att-star"})
}
