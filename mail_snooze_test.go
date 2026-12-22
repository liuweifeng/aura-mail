package main

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

const (
	snoozeTestGUIDA = "0123456789abcdef0123456789abcdef"
	snoozeTestGUIDB = "fedcba9876543210fedcba9876543210"
	snoozeTestGUIDC = "11111111111111111111111111111111"
	snoozeTestGUIDD = "22222222222222222222222222222222"
	snoozeTestGUIDE = "33333333333333333333333333333333"
	snoozeTestGUIDF = "44444444444444444444444444444444"
	snoozeTestGUIDG = "55555555555555555555555555555555"
)

func newSnoozeTestStore(t *testing.T) *MailStore {
	t.Helper()
	store, err := openMailStore(t.TempDir())
	if err != nil {
		t.Fatalf("打开测试数据库失败：%v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func seedSnoozeTestAccount(t *testing.T, store *MailStore, accID, email string) (inbox, sent, deleted Folder) {
	t.Helper()
	acc := Account{
		ID:          accID,
		Label:       "示例邮箱",
		DisplayName: "示例用户",
		Email:       email,
		Provider:    ProviderIMAP,
	}
	if err := store.UpsertAccount(acc); err != nil {
		t.Fatalf("写入测试账号失败：%v", err)
	}
	inbox = Folder{ID: accID + "-inbox", AccountID: accID, RemoteID: "INBOX", DisplayName: "收件箱", FolderType: "inbox"}
	sent = Folder{ID: accID + "-sent", AccountID: accID, RemoteID: "Sent", DisplayName: "已发送", FolderType: "sent"}
	deleted = Folder{ID: accID + "-deleted", AccountID: accID, RemoteID: "Trash", DisplayName: "已删除", FolderType: "deleted"}
	if err := store.UpsertFolders([]Folder{inbox, sent, deleted}); err != nil {
		t.Fatalf("写入测试文件夹失败：%v", err)
	}
	return inbox, sent, deleted
}

func seedSnoozeTestMessage(t *testing.T, store *MailStore, m MessageSummary) {
	t.Helper()
	if err := store.UpsertMessageSummaries([]MessageSummary{m}); err != nil {
		t.Fatalf("写入测试邮件失败：%v", err)
	}
}

func TestNormalizeSnoozeUntil(t *testing.T) {
	now := time.Date(2030, 1, 1, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{name: "空串取消", raw: "", want: ""},
		{name: "空白串取消", raw: "   ", want: ""},
		{name: "标准 UTC", raw: "2030-01-01T12:00:00Z", want: "2030-01-01T12:00:00Z"},
		{name: "带偏移量规范为 UTC", raw: "2030-01-01T20:00:00+08:00", want: "2030-01-01T12:00:00Z"},
		{name: "纳秒截断为定长秒", raw: "2030-01-01T12:00:00.987Z", want: "2030-01-01T12:00:00Z"},
		{name: "5 秒时钟容忍内接受", raw: "2030-01-01T09:59:56Z", want: "2030-01-01T09:59:56Z"},
		{name: "超出 5 秒容忍拒绝", raw: "2030-01-01T09:59:54Z", wantErr: true},
		{name: "过去时间拒绝", raw: "2030-01-01T09:00:00Z", wantErr: true},
		{name: "旧中文文案拒绝", raw: "明天上午 09:00", wantErr: true},
		{name: "非法格式拒绝", raw: "not-a-time", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := normalizeSnoozeUntil(tt.raw, now)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("normalizeSnoozeUntil(%q) 期望报错，实际返回 %q", tt.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizeSnoozeUntil(%q) 不应报错：%v", tt.raw, err)
			}
			if got != tt.want {
				t.Fatalf("normalizeSnoozeUntil(%q) = %q，期望 %q", tt.raw, got, tt.want)
			}
			if got != "" && len(got) != 20 {
				t.Fatalf("规范结果必须为定长 20 字符 UTC RFC3339，实际 %q", got)
			}
		})
	}
}

func TestNextLocalNineAM(t *testing.T) {
	before := time.Date(2030, 1, 1, 8, 30, 0, 0, time.Local)
	if got := nextLocalNineAM(before); !got.Equal(time.Date(2030, 1, 1, 9, 0, 0, 0, time.Local)) {
		t.Fatalf("09:00 前应指向当天 09:00，实际 %v", got)
	}
	exact := time.Date(2030, 1, 1, 9, 0, 0, 0, time.Local)
	if got := nextLocalNineAM(exact); !got.Equal(time.Date(2030, 1, 2, 9, 0, 0, 0, time.Local)) {
		t.Fatalf("恰好 09:00 应指向次日 09:00，实际 %v", got)
	}
	after := time.Date(2030, 1, 1, 10, 0, 0, 0, time.Local)
	if got := nextLocalNineAM(after); !got.Equal(time.Date(2030, 1, 2, 9, 0, 0, 0, time.Local)) {
		t.Fatalf("09:00 后应指向次日 09:00，实际 %v", got)
	}
}

func TestMigrateSnoozeUntilRFC3339(t *testing.T) {
	store := newSnoozeTestStore(t)
	inbox, _, _ := seedSnoozeTestAccount(t, store, "acc-mig", "user@example.com")
	base := time.Date(2030, 1, 1, 10, 0, 0, 0, time.Local)
	msgs := []MessageSummary{
		{ID: "m-legacy", AccountID: "acc-mig", FolderID: inbox.ID, RemoteID: "r1", Subject: "旧文案"},
		{ID: "m-offset", AccountID: "acc-mig", FolderID: inbox.ID, RemoteID: "r2", Subject: "带偏移量"},
		{ID: "m-nano", AccountID: "acc-mig", FolderID: inbox.ID, RemoteID: "r3", Subject: "带纳秒"},
		{ID: "m-empty", AccountID: "acc-mig", FolderID: inbox.ID, RemoteID: "r4", Subject: "未稍后"},
	}
	seedSnoozeTestMessage(t, store, msgs[0])
	seedSnoozeTestMessage(t, store, msgs[1])
	seedSnoozeTestMessage(t, store, msgs[2])
	seedSnoozeTestMessage(t, store, msgs[3])
	rawUpdates := map[string]string{
		"m-legacy": "明天上午 09:00",
		"m-offset": "2030-01-01T09:00:00+08:00",
		"m-nano":   "2030-01-01T09:00:00.500Z",
		"m-empty":  "",
	}
	for id, raw := range rawUpdates {
		if _, err := store.db.Exec(`UPDATE messages SET local_snoozed_until = ? WHERE id = ?`, raw, id); err != nil {
			t.Fatalf("写入旧稍后数据失败：%v", err)
		}
	}
	if _, err := store.db.Exec(`DELETE FROM app_meta WHERE key = ?`, snoozeMigrationMetaKey); err != nil {
		t.Fatalf("清理迁移标记失败：%v", err)
	}

	if err := store.migrateSnoozeUntilRFC3339(base); err != nil {
		t.Fatalf("迁移旧稍后数据失败：%v", err)
	}
	expectedLegacy := nextLocalNineAM(base).UTC().Format(snoozeUntilLayout)
	wants := map[string]string{
		"m-legacy": expectedLegacy,
		"m-offset": "2030-01-01T01:00:00Z",
		"m-nano":   "2030-01-01T09:00:00Z",
		"m-empty":  "",
	}
	for id, want := range wants {
		got, err := store.GetMessageSummary(id)
		if err != nil {
			t.Fatalf("读取迁移结果失败：%v", err)
		}
		if got.LocalSnoozedUntil != want {
			t.Fatalf("%s 迁移后 = %q，期望 %q", id, got.LocalSnoozedUntil, want)
		}
	}
	var marker string
	if err := store.db.QueryRow(`SELECT value FROM app_meta WHERE key = ?`, snoozeMigrationMetaKey).Scan(&marker); err != nil || marker != "1" {
		t.Fatalf("应写入一次性迁移标记 1，实际 %q (%v)", marker, err)
	}

	// 幂等重复执行（含清除标记后再次执行）不得漂移
	if err := store.migrateSnoozeUntilRFC3339(base.Add(72 * time.Hour)); err != nil {
		t.Fatalf("重复迁移失败：%v", err)
	}
	if _, err := store.db.Exec(`DELETE FROM app_meta WHERE key = ?`, snoozeMigrationMetaKey); err != nil {
		t.Fatalf("再次清理迁移标记失败：%v", err)
	}
	if err := store.migrateSnoozeUntilRFC3339(base.Add(96 * time.Hour)); err != nil {
		t.Fatalf("清除标记后再次迁移失败：%v", err)
	}
	for id, want := range wants {
		got, err := store.GetMessageSummary(id)
		if err != nil {
			t.Fatalf("读取幂等迁移结果失败：%v", err)
		}
		if got.LocalSnoozedUntil != want {
			t.Fatalf("幂等迁移后 %s = %q，期望保持 %q", id, got.LocalSnoozedUntil, want)
		}
	}
}

func TestSetLocalSnoozedAtAndCancel(t *testing.T) {
	store := newSnoozeTestStore(t)
	inbox, _, _ := seedSnoozeTestAccount(t, store, "acc-set", "user@example.com")
	seedSnoozeTestMessage(t, store, MessageSummary{
		ID: "m-set", AccountID: "acc-set", FolderID: inbox.ID, RemoteID: "r-set", Subject: "可稍后",
	})
	fixed := time.Date(2030, 1, 1, 10, 0, 0, 0, time.UTC)

	if err := store.SetLocalSnoozedAt("m-set", "2030-01-01T20:00:00+08:00", fixed.UnixMilli()); err != nil {
		t.Fatalf("设置稍后失败：%v", err)
	}
	got, err := store.GetMessageSummary("m-set")
	if err != nil {
		t.Fatalf("读取稍后结果失败：%v", err)
	}
	if got.LocalSnoozedUntil != "2030-01-01T12:00:00Z" || got.LocalSnoozedSetAt != fixed.UnixMilli() {
		t.Fatalf("设置稍后应写入规范 UTC 与设置时刻，实际 %+v", got)
	}

	if err := store.SetLocalSnoozedAt("m-set", "  ", fixed.UnixMilli()); err != nil {
		t.Fatalf("取消稍后失败：%v", err)
	}
	got, _ = store.GetMessageSummary("m-set")
	if got.LocalSnoozedUntil != "" || got.LocalSnoozedSetAt != 0 {
		t.Fatalf("取消稍后应同步清零两列，实际 %+v", got)
	}

	if err := store.SetLocalSnoozedAt("m-set", "2030-01-01T09:00:00Z", fixed.UnixMilli()); err == nil {
		t.Fatal("过去时间应被拒绝")
	}
	if err := store.SetLocalSnoozedAt("missing", "2030-01-01T12:00:00Z", fixed.UnixMilli()); err == nil {
		t.Fatal("不存在的邮件应报错")
	}

	if err := store.SetLocalSnoozedAt("m-set", "2030-01-02T09:00:00Z", fixed.UnixMilli()); err != nil {
		t.Fatalf("再次设置稍后失败：%v", err)
	}
	if err := store.SetLocalArchived("m-set", true); err != nil {
		t.Fatalf("归档失败：%v", err)
	}
	if err := store.SetLocalSnoozedAt("m-set", "2030-01-03T09:00:00Z", fixed.UnixMilli()); err == nil || !strings.Contains(err.Error(), "已本地归档") {
		t.Fatalf("已归档邮件不应允许新增稍后，实际错误 %v", err)
	}
	if err := store.SetLocalSnoozedAt("m-set", "", fixed.UnixMilli()); err != nil {
		t.Fatalf("已归档邮件仍应允许取消稍后：%v", err)
	}
	got, _ = store.GetMessageSummary("m-set")
	if got.LocalSnoozedUntil != "" || got.LocalSnoozedSetAt != 0 {
		t.Fatalf("取消后应清零两列，实际 %+v", got)
	}
}

func TestWakeDueSnoozedMessages(t *testing.T) {
	store := newSnoozeTestStore(t)
	inbox, _, _ := seedSnoozeTestAccount(t, store, "acc-wake", "user@example.com")
	now := time.Date(2030, 1, 1, 10, 0, 0, 0, time.UTC)
	setAt := now.Add(-2 * time.Hour).UnixMilli()
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "due-1", AccountID: "acc-wake", FolderID: inbox.ID, RemoteID: "r1", Subject: "到期一", SenderName: "发件人甲", ReceivedAt: 1000})
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "due-2", AccountID: "acc-wake", FolderID: inbox.ID, RemoteID: "r2", Subject: "到期二", SenderName: "发件人乙", ReceivedAt: 2000})
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "future", AccountID: "acc-wake", FolderID: inbox.ID, RemoteID: "r3", Subject: "未到期", ReceivedAt: 3000})
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "archived", AccountID: "acc-wake", FolderID: inbox.ID, RemoteID: "r4", Subject: "已归档", ReceivedAt: 4000})
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "plain", AccountID: "acc-wake", FolderID: inbox.ID, RemoteID: "r5", Subject: "普通邮件", ReceivedAt: 5000})

	for id, until := range map[string]string{
		"due-1":    "2030-01-01T09:00:00Z",
		"due-2":    "2030-01-01T08:00:00Z",
		"future":   "2030-01-01T11:00:00Z",
		"archived": "2030-01-01T08:00:00Z",
	} {
		if err := store.SetLocalSnoozedAt(id, until, setAt); err != nil {
			t.Fatalf("设置 %s 稍后失败：%v", id, err)
		}
	}
	if err := store.SetLocalArchived("archived", true); err != nil {
		t.Fatalf("归档失败：%v", err)
	}
	if _, err := store.db.Exec(`UPDATE folders SET unread_count = 5 WHERE id = ?`, inbox.ID); err != nil {
		t.Fatalf("写入测试未读数失败：%v", err)
	}
	unreadBefore := store.GetInboxUnreadCount()

	woken, err := store.WakeDueSnoozedMessages(now)
	if err != nil {
		t.Fatalf("到期唤醒失败：%v", err)
	}
	if len(woken) != 2 || woken[0].ID != "due-2" || woken[1].ID != "due-1" {
		t.Fatalf("应按到期时间升序唤醒 due-2、due-1，实际 %+v", woken)
	}
	for _, m := range woken {
		if m.LocalSnoozedUntil != "" || m.LocalSnoozedSetAt != 0 {
			t.Fatalf("返回的唤醒摘要应已清除稍后字段：%+v", m)
		}
		got, _ := store.GetMessageSummary(m.ID)
		if got.LocalSnoozedUntil != "" || got.LocalSnoozedSetAt != 0 {
			t.Fatalf("%s 唤醒后数据库两列应清零：%+v", m.ID, got)
		}
	}
	if got, _ := store.GetMessageSummary("future"); got.LocalSnoozedUntil != "2030-01-01T11:00:00Z" || got.LocalSnoozedSetAt != setAt {
		t.Fatalf("未到期邮件不应被唤醒：%+v", got)
	}
	if got, _ := store.GetMessageSummary("archived"); got.LocalSnoozedUntil != "2030-01-01T08:00:00Z" || !got.LocalArchived {
		t.Fatalf("已归档邮件不应参与到期唤醒：%+v", got)
	}
	if got, _ := store.GetMessageSummary("plain"); got.LocalSnoozedUntil != "" {
		t.Fatalf("普通邮件不应被修改：%+v", got)
	}
	if after := store.GetInboxUnreadCount(); after != unreadBefore {
		t.Fatalf("稍后唤醒不应改变收件箱未读计数，前 %d 后 %d", unreadBefore, after)
	}

	if again, err := store.WakeDueSnoozedMessages(now); err != nil || len(again) != 0 {
		t.Fatalf("重复巡检不应再次唤醒，实际 %+v (%v)", again, err)
	}
}

func TestWakeSnoozedOnIncomingReplies(t *testing.T) {
	store := newSnoozeTestStore(t)
	inbox1, sent1, deleted1 := seedSnoozeTestAccount(t, store, "acc-1", "user1@example.com")
	inbox2, _, _ := seedSnoozeTestAccount(t, store, "acc-2", "user2@example.com")

	base := time.Date(2030, 1, 1, 10, 0, 0, 0, time.UTC)
	t0 := base.UnixMilli()
	t1 := t0 + 60_000
	incomingAfter := t1 + 10_000

	seedSnoozeTestMessage(t, store, MessageSummary{ID: "m-guid", AccountID: "acc-1", FolderID: inbox1.ID, RemoteID: "r1", Subject: "同 GUID", ConversationGUID: snoozeTestGUIDA, ConversationID: "cid-1", ReceivedAt: t0})
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "m-legacy", AccountID: "acc-1", FolderID: inbox1.ID, RemoteID: "r2", Subject: "旧会话", ConversationID: "cid-legacy", ConversationGUID: "", ReceivedAt: t0})
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "m-old", AccountID: "acc-1", FolderID: inbox1.ID, RemoteID: "r3", Subject: "旧往来", ConversationGUID: snoozeTestGUIDB, ReceivedAt: t0})
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "m-archived", AccountID: "acc-1", FolderID: inbox1.ID, RemoteID: "r4", Subject: "归档稍后", ConversationGUID: snoozeTestGUIDC, ReceivedAt: t0})
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "m-self", AccountID: "acc-1", FolderID: inbox1.ID, RemoteID: "r5", Subject: "本人会话", ConversationGUID: snoozeTestGUIDE, ReceivedAt: t0})
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "m-sent", AccountID: "acc-1", FolderID: sent1.ID, RemoteID: "r6", Subject: "已发送会话", ConversationGUID: snoozeTestGUIDD, ReceivedAt: t0})
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "m-deleted", AccountID: "acc-1", FolderID: deleted1.ID, RemoteID: "r7", Subject: "废纸篓会话", ConversationGUID: snoozeTestGUIDF, ReceivedAt: t0})
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "m-sparse", AccountID: "acc-1", FolderID: inbox1.ID, RemoteID: "r9", Subject: "稀疏摘要会话", ConversationGUID: snoozeTestGUIDG, ReceivedAt: t0})
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "m-other-acc", AccountID: "acc-2", FolderID: inbox2.ID, RemoteID: "r8", Subject: "另一账号同会话", ConversationGUID: snoozeTestGUIDA, ConversationID: "cid-1", ReceivedAt: t0})
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "in-sparse-row", AccountID: "acc-1", FolderID: inbox1.ID, RemoteID: "in-sparse-row", Subject: "稀疏入库邮件", ConversationGUID: snoozeTestGUIDG, SenderEmail: "sender@example.com", ReceivedAt: incomingAfter})

	for _, id := range []string{"m-guid", "m-legacy", "m-old", "m-archived", "m-self", "m-sent", "m-deleted", "m-sparse", "m-other-acc"} {
		if err := store.SetLocalSnoozedAt(id, "2030-01-02T09:00:00Z", t1); err != nil {
			t.Fatalf("设置 %s 稍后失败：%v", id, err)
		}
	}
	if _, err := store.db.Exec(`UPDATE messages SET local_snoozed_set_at = 0 WHERE id = 'm-legacy'`); err != nil {
		t.Fatalf("模拟旧数据缺少设置时刻失败：%v", err)
	}
	if err := store.SetLocalArchived("m-archived", true); err != nil {
		t.Fatalf("归档失败：%v", err)
	}

	incoming := []MessageSummary{
		{ID: "in-1", AccountID: "acc-1", FolderID: inbox1.ID, RemoteID: "in-1", SenderEmail: "sender@example.com", ConversationGUID: snoozeTestGUIDA, ConversationID: "cid-1", ReceivedAt: incomingAfter},
		{ID: "in-1-dup", AccountID: "acc-1", FolderID: inbox1.ID, RemoteID: "in-1-dup", SenderEmail: "sender@example.com", ConversationGUID: snoozeTestGUIDA, ConversationID: "cid-1", ReceivedAt: incomingAfter},
		{ID: "in-legacy", AccountID: "acc-1", FolderID: inbox1.ID, RemoteID: "in-legacy", SenderEmail: "sender@example.com", ConversationID: "cid-legacy", ReceivedAt: t0 + 5_000},
		{ID: "in-old", AccountID: "acc-1", FolderID: inbox1.ID, RemoteID: "in-old", SenderEmail: "sender@example.com", ConversationGUID: snoozeTestGUIDB, ReceivedAt: t1 - 1_000},
		{ID: "in-archived", AccountID: "acc-1", FolderID: inbox1.ID, RemoteID: "in-archived", SenderEmail: "sender@example.com", ConversationGUID: snoozeTestGUIDC, ReceivedAt: incomingAfter},
		{ID: "in-self", AccountID: "acc-1", FolderID: inbox1.ID, RemoteID: "in-self", SenderEmail: "user1@example.com", ConversationGUID: snoozeTestGUIDE, ReceivedAt: incomingAfter},
		{ID: "in-sent-folder", AccountID: "acc-1", FolderID: sent1.ID, RemoteID: "in-sent", SenderEmail: "sender@example.com", ConversationGUID: snoozeTestGUIDD, ReceivedAt: incomingAfter},
		{ID: "in-deleted-folder", AccountID: "acc-1", FolderID: deleted1.ID, RemoteID: "in-deleted", SenderEmail: "sender@example.com", ConversationGUID: snoozeTestGUIDF, ReceivedAt: incomingAfter},
		// 稀疏摘要（仅含本地 ID 与时间）：应回查数据库里的会话线索后仍能解除同会话稍后
		{ID: "in-sparse-row", AccountID: "acc-1", FolderID: inbox1.ID, SenderEmail: "sender@example.com", ReceivedAt: incomingAfter},
	}
	woken, err := store.WakeSnoozedOnIncomingReplies(incoming)
	if err != nil {
		t.Fatalf("提前回复解除失败：%v", err)
	}
	if len(woken) != 3 {
		t.Fatalf("应只解除 m-guid、m-legacy 与 m-sparse，实际 %+v", woken)
	}
	gotIDs := map[string]bool{woken[0].ID: true, woken[1].ID: true}
	gotIDs[woken[2].ID] = true
	if !gotIDs["m-guid"] || !gotIDs["m-legacy"] || !gotIDs["m-sparse"] {
		t.Fatalf("解除结果不正确：%+v", woken)
	}
	for _, id := range []string{"m-guid", "m-legacy", "m-sparse"} {
		got, _ := store.GetMessageSummary(id)
		if got.LocalSnoozedUntil != "" || got.LocalSnoozedSetAt != 0 {
			t.Fatalf("%s 解除后应清零两列：%+v", id, got)
		}
	}
	stillSnoozed := map[string]bool{"m-old": true, "m-archived": true, "m-self": true, "m-sent": true, "m-deleted": true, "m-other-acc": true}
	for id := range stillSnoozed {
		got, _ := store.GetMessageSummary(id)
		if got.LocalSnoozedUntil == "" {
			t.Fatalf("%s 不应被提前回复解除，实际 %+v", id, got)
		}
	}
}

func TestBuildSnoozeNotification(t *testing.T) {
	woken := []MessageSummary{
		{ID: "msg-1", SenderName: "发件人甲", SenderEmail: "a@example.com", Subject: "预算确认"},
		{ID: "msg-2", SenderName: "", SenderEmail: "b@example.com", Subject: "合同复核"},
	}
	single := buildSnoozeNotification(woken[:1], snoozeWakeReasonDue)
	if single.ID != "mail-snooze-msg-1" || single.Title != "稍后提醒到期" || single.Subtitle != "Aura Mail" ||
		single.Body != "发件人甲：预算确认" || single.Group != "aura-mail-snooze" {
		t.Fatalf("单封到期通知参数不正确：%+v", single)
	}
	singleReply := buildSnoozeNotification(woken[:1], snoozeWakeReasonReply)
	if singleReply.Subtitle != "对方已提前回复，已移回收件箱" || singleReply.Title != "稍后提醒到期" {
		t.Fatalf("单封提前回复通知参数不正确：%+v", singleReply)
	}
	multi := buildSnoozeNotification(woken, snoozeWakeReasonDue)
	if multi.ID != "mail-snooze-msg-1" || multi.Title != "有 2 封稍后邮件已到期" || multi.Body != "发件人甲：预算确认 等" || multi.Group != "aura-mail-snooze" {
		t.Fatalf("多封合并通知参数不正确：%+v", multi)
	}
	multiReply := buildSnoozeNotification(woken, snoozeWakeReasonReply)
	if multiReply.Title != "有 2 封稍后邮件已移回收件箱" || multiReply.Subtitle != "对方已提前回复，已移回收件箱" || multiReply.Body != "发件人甲：预算确认 等" {
		t.Fatalf("多封提前回复通知参数不正确：%+v", multiReply)
	}
	if empty := buildSnoozeNotification(nil, snoozeWakeReasonDue); empty.ID != "" {
		t.Fatalf("空列表不应生成通知，实际 %+v", empty)
	}
}

func TestServiceSetLocalSnoozedTogglesViewsAndKeepsUnreadCount(t *testing.T) {
	store := newSnoozeTestStore(t)
	inbox, _, _ := seedSnoozeTestAccount(t, store, "acc-svc", "user@example.com")
	seedSnoozeTestMessage(t, store, MessageSummary{
		ID: "m-svc", AccountID: "acc-svc", FolderID: inbox.ID, RemoteID: "r-svc", Subject: "待稍后", SenderName: "发件人甲", ReceivedAt: 1000,
	})
	if _, err := store.db.Exec(`UPDATE folders SET unread_count = 1 WHERE id = ?`, inbox.ID); err != nil {
		t.Fatalf("写入未读数失败：%v", err)
	}
	fixed := time.Date(2030, 1, 1, 10, 0, 0, 0, time.UTC)
	var reasons []string
	menuSyncCount := 0
	svc := &MailService{
		store:           store,
		snoozeNowFn:     func() time.Time { return fixed },
		mailUpdatedHook: func(reason string) { reasons = append(reasons, reason) },
	}
	svc.menuBarSyncHook = func() { menuSyncCount++ }
	unreadBefore := store.GetInboxUnreadCount()

	if err := svc.SetLocalSnoozed("m-svc", "2030-01-01T20:00:00+08:00"); err != nil {
		t.Fatalf("服务层设置稍后失败：%v", err)
	}
	got, _ := store.GetMessageSummary("m-svc")
	if got.LocalSnoozedUntil != "2030-01-01T12:00:00Z" || got.LocalSnoozedSetAt != fixed.UnixMilli() {
		t.Fatalf("服务层应写入规范 UTC 与设置时刻：%+v", got)
	}
	inboxList, _ := store.ListMessages(MessageListQuery{AccountID: "acc-svc", View: "inbox", Limit: 50})
	if len(inboxList) != 0 {
		t.Fatalf("稍后邮件应离开收件箱列表，实际 %+v", inboxList)
	}
	snoozedList, _ := store.ListMessages(MessageListQuery{AccountID: "acc-svc", View: "snoozed", Limit: 50})
	if len(snoozedList) != 1 || snoozedList[0].ID != "m-svc" {
		t.Fatalf("稍后邮件应出现在稍后视图，实际 %+v", snoozedList)
	}
	if store.GetInboxUnreadCount() != unreadBefore {
		t.Fatalf("设置稍后不应改变未读数")
	}
	if menuSyncCount == 0 {
		t.Fatal("设置稍后应刷新菜单栏状态")
	}
	if len(reasons) != 1 || reasons[0] != "local-triage" {
		t.Fatalf("设置稍后应广播 local-triage，实际 %v", reasons)
	}

	reasons = nil
	if err := svc.SetLocalSnoozed("m-svc", ""); err != nil {
		t.Fatalf("取消稍后失败：%v", err)
	}
	got, _ = store.GetMessageSummary("m-svc")
	if got.LocalSnoozedUntil != "" || got.LocalSnoozedSetAt != 0 {
		t.Fatalf("取消稍后应清零两列：%+v", got)
	}
	inboxList, _ = store.ListMessages(MessageListQuery{AccountID: "acc-svc", View: "inbox", Limit: 50})
	if len(inboxList) != 1 || inboxList[0].ID != "m-svc" {
		t.Fatalf("取消稍后应回到收件箱，实际 %+v", inboxList)
	}
	if len(reasons) != 1 || reasons[0] != "local-triage" {
		t.Fatalf("取消稍后应广播 local-triage，实际 %v", reasons)
	}

	if err := svc.SetLocalSnoozed("m-svc", "2029-12-31T10:00:00Z"); err == nil {
		t.Fatal("服务层应拒绝过去时间")
	}
	if err := svc.SetLocalArchived("m-svc", true); err != nil {
		t.Fatalf("归档失败：%v", err)
	}
	if err := svc.SetLocalSnoozed("m-svc", "2030-01-02T09:00:00Z"); err == nil {
		t.Fatal("已归档邮件不应允许新增稍后")
	}
}

func TestServiceWakeDueSnoozedMessagesSafeAndNotifications(t *testing.T) {
	store := newSnoozeTestStore(t)
	inbox, _, _ := seedSnoozeTestAccount(t, store, "acc-wake2", "user@example.com")
	now := time.Date(2030, 1, 1, 10, 0, 0, 0, time.UTC)
	setAt := now.Add(-3 * time.Hour).UnixMilli()
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "w-1", AccountID: "acc-wake2", FolderID: inbox.ID, RemoteID: "r1", Subject: "到期一", SenderName: "发件人甲", ReceivedAt: 1000})
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "w-2", AccountID: "acc-wake2", FolderID: inbox.ID, RemoteID: "r2", Subject: "到期二", SenderName: "发件人乙", ReceivedAt: 2000})
	for _, id := range []string{"w-1", "w-2"} {
		if err := store.SetLocalSnoozedAt(id, "2030-01-01T09:00:00Z", setAt); err != nil {
			t.Fatalf("设置稍后失败：%v", err)
		}
	}
	if _, err := store.SaveSyncSettings(SyncSettings{AutoSyncMinutes: 0, EnableNotifications: true}); err != nil {
		t.Fatalf("关闭自动同步设置失败：%v", err)
	}
	var reasons []string
	var notified []mygo.NotificationOptions
	menuSyncCount := 0
	svc := &MailService{
		store:           store,
		snoozeNowFn:     func() time.Time { return now },
		mailUpdatedHook: func(reason string) { reasons = append(reasons, reason) },
		snoozeNotifyFn:  func(opts mygo.NotificationOptions) { notified = append(notified, opts) },
		dockBadgeFn:     func(string) {},
	}
	svc.menuBarSyncHook = func() { menuSyncCount++ }

	svc.wakeDueSnoozedMessagesSafe()
	woken, _ := store.ListMessages(MessageListQuery{AccountID: "acc-wake2", View: "inbox", Limit: 50})
	if len(woken) != 2 {
		t.Fatalf("到期邮件应自动回到收件箱，实际 %+v", woken)
	}
	snoozed, _ := store.ListMessages(MessageListQuery{AccountID: "acc-wake2", View: "snoozed", Limit: 50})
	if len(snoozed) != 0 {
		t.Fatalf("唤醒后稍后视图应为空，实际 %+v", snoozed)
	}
	if len(reasons) != 1 || reasons[0] != "snooze-wake" {
		t.Fatalf("唤醒应广播 snooze-wake，实际 %v", reasons)
	}
	if menuSyncCount == 0 {
		t.Fatal("唤醒应刷新菜单栏状态")
	}
	if len(notified) != 0 {
		t.Fatalf("desktopReady 未就绪时不应弹系统通知，实际 %+v", notified)
	}

	// 开启通知且桌面就绪时，多封同时到期合并为 1 条通知
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "w-3", AccountID: "acc-wake2", FolderID: inbox.ID, RemoteID: "r3", Subject: "到期三", SenderName: "发件人丙", ReceivedAt: 3000})
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "w-4", AccountID: "acc-wake2", FolderID: inbox.ID, RemoteID: "r4", Subject: "到期四", SenderName: "发件人丁", ReceivedAt: 4000})
	for _, id := range []string{"w-3", "w-4"} {
		if err := store.SetLocalSnoozedAt(id, "2030-01-01T09:00:00Z", setAt); err != nil {
			t.Fatalf("设置稍后失败：%v", err)
		}
	}
	svc.desktopReady.Store(true)
	svc.wakeDueSnoozedMessagesSafe()
	if len(notified) != 1 {
		t.Fatalf("应发送 1 条合并通知，实际 %d", len(notified))
	}
	if notified[0].Title != "有 2 封稍后邮件已到期" || notified[0].ID != "mail-snooze-w-3" || notified[0].Group != "aura-mail-snooze" || !strings.HasSuffix(notified[0].Body, " 等") {
		t.Fatalf("合并通知参数不正确：%+v", notified[0])
	}

	// 关闭通知开关后不再弹出系统通知
	if _, err := store.SaveSyncSettings(SyncSettings{AutoSyncMinutes: 0, EnableNotifications: false}); err != nil {
		t.Fatalf("关闭通知设置失败：%v", err)
	}
	// 系统通知被关闭时状态流转仍应完成
	seedSnoozeTestMessage(t, store, MessageSummary{ID: "w-5", AccountID: "acc-wake2", FolderID: inbox.ID, RemoteID: "r5", Subject: "到期五", ReceivedAt: 5000})
	if err := store.SetLocalSnoozedAt("w-5", "2030-01-01T09:30:00Z", setAt); err != nil {
		t.Fatalf("设置稍后失败：%v", err)
	}
	svc.wakeDueSnoozedMessagesSafe()
	if len(notified) != 1 {
		t.Fatalf("关闭通知后不应再发送通知，实际 %d", len(notified))
	}
	got, _ := store.GetMessageSummary("w-5")
	if got.LocalSnoozedUntil != "" {
		t.Fatalf("通知关闭时到期唤醒仍应生效：%+v", got)
	}
}

func TestServiceWakeSnoozedByIncomingReply(t *testing.T) {
	store := newSnoozeTestStore(t)
	inbox, _, _ := seedSnoozeTestAccount(t, store, "acc-reply", "user@example.com")
	now := time.Date(2030, 1, 1, 10, 0, 0, 0, time.UTC)
	seedSnoozeTestMessage(t, store, MessageSummary{
		ID: "m-reply", AccountID: "acc-reply", FolderID: inbox.ID, RemoteID: "r-reply", Subject: "待回复",
		ConversationGUID: snoozeTestGUIDA, SenderName: "发件人甲", SenderEmail: "sender@example.com", ReceivedAt: now.UnixMilli() - 60_000,
	})
	var reasons []string
	var notified []mygo.NotificationOptions
	svc := &MailService{
		store:           store,
		snoozeNowFn:     func() time.Time { return now },
		mailUpdatedHook: func(reason string) { reasons = append(reasons, reason) },
		snoozeNotifyFn:  func(opts mygo.NotificationOptions) { notified = append(notified, opts) },
		dockBadgeFn:     func(string) {},
	}
	if err := svc.SetLocalSnoozed("m-reply", "2030-01-02T09:00:00Z"); err != nil {
		t.Fatalf("设置稍后失败：%v", err)
	}
	reasons = nil
	svc.desktopReady.Store(true)
	incoming := MessageSummary{
		ID: "in-reply", AccountID: "acc-reply", FolderID: inbox.ID, RemoteID: "in-reply",
		SenderEmail: "counterpart@example.com", ConversationGUID: snoozeTestGUIDA,
		ReceivedAt: now.UnixMilli() + 5_000, Subject: "Re: 待回复",
	}
	svc.wakeSnoozedByIncoming([]MessageSummary{incoming})
	got, _ := store.GetMessageSummary("m-reply")
	if got.LocalSnoozedUntil != "" || got.LocalSnoozedSetAt != 0 {
		t.Fatalf("对方提前回复应自动解除稍后：%+v", got)
	}
	if len(reasons) != 1 || reasons[0] != "snooze-wake" {
		t.Fatalf("提前回复解除应广播 snooze-wake，实际 %v", reasons)
	}
	if len(notified) != 1 || notified[0].Subtitle != "对方已提前回复，已移回收件箱" || notified[0].ID != "mail-snooze-m-reply" {
		t.Fatalf("提前回复通知参数不正确：%+v", notified)
	}
}

func TestEnableDesktopIntegrationWakesDueSnoozedMessages(t *testing.T) {
	store := newSnoozeTestStore(t)
	inbox, _, _ := seedSnoozeTestAccount(t, store, "acc-start", "user@example.com")
	now := time.Date(2030, 1, 1, 10, 0, 0, 0, time.UTC)
	seedSnoozeTestMessage(t, store, MessageSummary{
		ID: "m-start", AccountID: "acc-start", FolderID: inbox.ID, RemoteID: "r-start", Subject: "离线到期",
		SenderName: "发件人甲", ReceivedAt: 1000,
	})
	if err := store.SetLocalSnoozedAt("m-start", "2030-01-01T09:00:00Z", now.Add(-time.Hour).UnixMilli()); err != nil {
		t.Fatalf("设置稍后失败：%v", err)
	}
	var reasons []string
	var notified []mygo.NotificationOptions
	svc := &MailService{
		store:           store,
		snoozeNowFn:     func() time.Time { return now },
		mailUpdatedHook: func(reason string) { reasons = append(reasons, reason) },
		snoozeNotifyFn:  func(opts mygo.NotificationOptions) { notified = append(notified, opts) },
		dockBadgeFn:     func(string) {},
	}
	svc.EnableDesktopIntegration()
	got, _ := store.GetMessageSummary("m-start")
	if got.LocalSnoozedUntil != "" {
		t.Fatalf("启动时应立即唤醒离线期间到期的稍后邮件：%+v", got)
	}
	if len(reasons) != 1 || reasons[0] != "snooze-wake" {
		t.Fatalf("启动唤醒应广播 snooze-wake，实际 %v", reasons)
	}
	if len(notified) != 1 || notified[0].Title != "稍后提醒到期" {
		t.Fatalf("启动唤醒应发送到期通知，实际 %+v", notified)
	}
}
