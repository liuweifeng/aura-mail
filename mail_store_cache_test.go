package main

import (
	"testing"
	"time"
)

func readFTSBodyText(t *testing.T, store *MailStore, messageID string) (bodyText string, rows int) {
	t.Helper()
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM messages_fts WHERE message_id = ?`, messageID).Scan(&rows); err != nil {
		t.Fatalf("查询 FTS 行数失败：%v", err)
	}
	if rows == 0 {
		return "", 0
	}
	if err := store.db.QueryRow(`SELECT COALESCE(MAX(body_text), '') FROM messages_fts WHERE message_id = ?`, messageID).Scan(&bodyText); err != nil {
		t.Fatalf("查询 FTS body_text 失败：%v", err)
	}
	return bodyText, rows
}

func TestFTSIndexSyncOnUpsertBodyUpdateAndDelete(t *testing.T) {
	store := newSearchTestStore(t)
	now := time.Now().UnixMilli()
	msg := MessageSummary{
		ID: "msg-fts-sync", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "fts-1",
		Subject: "初始主题", SenderName: "同事", SenderEmail: "peer@example.net",
		BodyPreview: "初始预览", ReceivedAt: now, IsRead: true,
	}
	if err := store.UpsertMessageSummaries([]MessageSummary{msg}); err != nil {
		t.Fatalf("写入邮件失败：%v", err)
	}
	body, rows := readFTSBodyText(t, store, msg.ID)
	if rows != 1 || body != "" {
		t.Fatalf("新邮件应有一条空正文 FTS 记录，实际 rows=%d body=%q", rows, body)
	}

	if err := store.SaveCachedBody(msg.ID, "text", "", "正文独有词 alpha", 20); err != nil {
		t.Fatalf("写入正文失败：%v", err)
	}
	if body, rows = readFTSBodyText(t, store, msg.ID); rows != 1 || body != "正文独有词 alpha" {
		t.Fatalf("缓存正文后 FTS body_text 应同步，实际 rows=%d body=%q", rows, body)
	}
	hits, err := store.SearchLocal("acc-search", "alpha", 10)
	if err != nil || len(hits) != 1 || hits[0].ID != msg.ID {
		t.Fatalf("正文词应可被本地搜索命中：err=%v hits=%+v", err, hits)
	}

	if err := store.SaveCachedBody(msg.ID, "text", "", "更新后的正文 beta", 20); err != nil {
		t.Fatalf("更新正文失败：%v", err)
	}
	if body, rows = readFTSBodyText(t, store, msg.ID); rows != 1 || body != "更新后的正文 beta" {
		t.Fatalf("更新正文后 FTS body_text 应替换，实际 rows=%d body=%q", rows, body)
	}
	if hits, _ = store.SearchLocal("acc-search", "alpha", 10); len(hits) != 0 {
		t.Fatalf("旧正文词不应继续命中：%+v", hits)
	}
	if hits, _ = store.SearchLocal("acc-search", "beta", 10); len(hits) != 1 {
		t.Fatalf("新正文词应命中：%+v", hits)
	}

	msg.Subject = "更新主题 gamma"
	msg.SenderName = "新发件人"
	if err := store.UpsertMessageSummaries([]MessageSummary{msg}); err != nil {
		t.Fatalf("更新摘要失败：%v", err)
	}
	if body, rows = readFTSBodyText(t, store, msg.ID); rows != 1 || body != "更新后的正文 beta" {
		t.Fatalf("摘要更新不应丢失已缓存正文 FTS，实际 rows=%d body=%q", rows, body)
	}
	if hits, _ = store.SearchLocal("acc-search", "gamma", 10); len(hits) != 1 {
		t.Fatalf("更新后的主题应命中：%+v", hits)
	}

	if err := store.DeleteMessageLocal(msg.ID); err != nil {
		t.Fatalf("删除本地邮件失败：%v", err)
	}
	if _, rows = readFTSBodyText(t, store, msg.ID); rows != 0 {
		t.Fatalf("删除邮件后 FTS 记录应清理，实际 rows=%d", rows)
	}
	if hits, _ = store.SearchLocal("acc-search", "gamma", 10); len(hits) != 0 {
		t.Fatalf("删除后的邮件不应再被搜索命中：%+v", hits)
	}
}

func TestLRUEvictionClearsFTSBodyText(t *testing.T) {
	store := newSearchTestStore(t)
	now := time.Now().UnixMilli()
	msgs := []MessageSummary{
		{
			ID: "msg-lru-old", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "lru-1",
			Subject: "旧缓存邮件", SenderEmail: "peer@example.net", ReceivedAt: now, IsRead: true,
		},
		{
			ID: "msg-lru-new", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "lru-2",
			Subject: "新缓存邮件", SenderEmail: "peer@example.net", ReceivedAt: now - 1000, IsRead: true,
		},
	}
	if err := store.UpsertMessageSummaries(msgs); err != nil {
		t.Fatalf("写入邮件失败：%v", err)
	}
	oldBody := "evictmeunique 被淘汰正文"
	newBody := "keepmeunique 保留正文"
	if err := store.SaveCachedBody(msgs[0].ID, "text", "", oldBody, 20); err != nil {
		t.Fatalf("写入旧正文失败：%v", err)
	}
	if err := store.SaveCachedBody(msgs[1].ID, "text", "", newBody, 20); err != nil {
		t.Fatalf("写入新正文失败：%v", err)
	}
	if _, err := store.db.Exec(`UPDATE message_bodies SET last_accessed_at = 1000 WHERE message_id = ?`, msgs[0].ID); err != nil {
		t.Fatalf("调整旧缓存访问时间失败：%v", err)
	}
	if _, err := store.db.Exec(`UPDATE message_bodies SET last_accessed_at = 2000 WHERE message_id = ?`, msgs[1].ID); err != nil {
		t.Fatalf("调整新缓存访问时间失败：%v", err)
	}
	if hits, _ := store.SearchLocal("acc-search", "evictmeunique", 10); len(hits) != 1 {
		t.Fatalf("淘汰前旧正文应可检索：%+v", hits)
	}

	// 只够保留最新一封正文，触发旧正文 LRU 淘汰。
	if err := store.enforceBodyCacheBytes(int64(len(newBody))); err != nil {
		t.Fatalf("LRU 淘汰失败：%v", err)
	}
	var remaining int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM message_bodies WHERE message_id = ?`, msgs[0].ID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("旧正文缓存应被淘汰：rows=%d err=%v", remaining, err)
	}
	var bodyCached int
	if err := store.db.QueryRow(`SELECT body_cached FROM messages WHERE id = ?`, msgs[0].ID).Scan(&bodyCached); err != nil || bodyCached != 0 {
		t.Fatalf("淘汰后 body_cached 应清零：cached=%d err=%v", bodyCached, err)
	}
	if body, rows := readFTSBodyText(t, store, msgs[0].ID); rows != 1 || body != "" {
		t.Fatalf("淘汰后 messages_fts.body_text 必须清空且保留元数据行，实际 rows=%d body=%q", rows, body)
	}
	if hits, _ := store.SearchLocal("acc-search", "evictmeunique", 10); len(hits) != 0 {
		t.Fatalf("被淘汰正文词不应再被本地搜索命中：%+v", hits)
	}
	if result, err := store.RetrieveLocalMailCandidates("acc-search", "evictmeunique", 10); err != nil || len(result.Candidates) != 0 {
		t.Fatalf("被淘汰正文词不应再被混合召回命中：err=%v result=%+v", err, result)
	}
	if body, rows := readFTSBodyText(t, store, msgs[1].ID); rows != 1 || body != newBody {
		t.Fatalf("最新正文应保留：rows=%d body=%q", rows, body)
	}
	if result, err := store.RetrieveLocalMailCandidates("acc-search", "keepmeunique", 10); err != nil || len(result.Candidates) != 1 {
		t.Fatalf("保留正文应仍可混合召回：err=%v result=%+v", err, result)
	}
}

func TestClearBodyCacheClearsFTSBodyText(t *testing.T) {
	store := newSearchTestStore(t)
	now := time.Now().UnixMilli()
	msg := MessageSummary{
		ID: "msg-clear-body", AccountID: "acc-search", FolderID: "fld-inbox", RemoteID: "clear-1",
		Subject: "清空缓存测试", SenderEmail: "peer@example.net", ReceivedAt: now, IsRead: true,
	}
	if err := store.UpsertMessageSummaries([]MessageSummary{msg}); err != nil {
		t.Fatalf("写入邮件失败：%v", err)
	}
	if err := store.SaveCachedBody(msg.ID, "text", "", "clearmetoken 正文", 20); err != nil {
		t.Fatalf("写入正文失败：%v", err)
	}
	if body, rows := readFTSBodyText(t, store, msg.ID); rows != 1 || body != "clearmetoken 正文" {
		t.Fatalf("清空前 FTS 应含正文：rows=%d body=%q", rows, body)
	}
	if err := store.ClearBodyCache(); err != nil {
		t.Fatalf("清空正文缓存失败：%v", err)
	}
	if body, rows := readFTSBodyText(t, store, msg.ID); rows != 1 || body != "" {
		t.Fatalf("清空缓存后 FTS body_text 必须同步清空：rows=%d body=%q", rows, body)
	}
	if result, err := store.RetrieveLocalMailCandidates("acc-search", "clearmetoken", 10); err != nil || len(result.Candidates) != 0 {
		t.Fatalf("清空缓存后正文词不应再被召回：err=%v result=%+v", err, result)
	}
}
