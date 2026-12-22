// 本文件承载真·稍后处理（Snooze）的存储校验、存量迁移、到期巡检、提前回复解除与原生通知联动。

package main

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

const (
	snoozeMigrationMetaKey   = "migration_v4_snooze_rfc3339"
	snoozeUntilLayout        = "2006-01-02T15:04:05Z"
	snoozeWakeReasonDue      = "due"
	snoozeWakeReasonReply    = "reply"
	snoozeWakeUpdatedReason  = "snooze-wake"
	snoozeNotificationPrefix = "mail-snooze-"
	snoozeNotificationGroup  = "aura-mail-snooze"
)

// SnoozeWokenPayload 描述一次稍后邮件唤醒（到期或对方提前回复），供主窗口展示轻提示与静默刷新。
type SnoozeWokenPayload struct {
	Reason   string           `json:"reason"` // due | reply
	Messages []MessageSummary `json:"messages"`
}

// SnoozeWoken 在稍后邮件被唤醒回收时推送给主窗口前端。
var SnoozeWoken = mygo.NewEvent[SnoozeWokenPayload]("mail:snooze-woken")

// normalizeSnoozeUntil 校验并规范化稍后时间：空串表示取消稍后；非空必须是合法 RFC3339 且不早于当前时间（5 秒时钟容忍）。
// 返回值统一为定长 UTC RFC3339（2006-01-02T15:04:05Z），保证 SQLite 字典序比较与定长格式一致。
func normalizeSnoozeUntil(raw string, now time.Time) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, trimmed)
	if err != nil {
		parsed, err = time.Parse(time.RFC3339, trimmed)
	}
	if err != nil {
		return "", errors.New("稍后处理时间格式无效，请重新选择时间")
	}
	if parsed.Before(now.Add(-5 * time.Second)) {
		return "", errors.New("稍后处理时间不能早于当前时间")
	}
	return parsed.UTC().Format(snoozeUntilLayout), nil
}

// nextLocalNineAM 返回严格晚于 now 的下一个本地时区上午 09:00，用于统一迁移无法解析的旧版中文稍后文案。
func nextLocalNineAM(now time.Time) time.Time {
	localNow := now.In(time.Local)
	candidate := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 9, 0, 0, 0, time.Local)
	if !candidate.After(localNow) {
		candidate = time.Date(localNow.Year(), localNow.Month(), localNow.Day()+1, 9, 0, 0, 0, time.Local)
	}
	return candidate
}

// normalizeLegacySnoozeValue 迁移旧库里的稍后时间：可解析的规范为 UTC 定长 RFC3339；旧中文文案映射为下一个本地 09:00。
func normalizeLegacySnoozeValue(raw string, now time.Time) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			return parsed.UTC().Format(snoozeUntilLayout)
		}
	}
	return nextLocalNineAM(now).UTC().Format(snoozeUntilLayout)
}

// migrateSnoozeUntilRFC3339 一次性（幂等）迁移存量 local_snoozed_until 到 UTC 定长 RFC3339。
func (s *MailStore) migrateSnoozeUntilRFC3339(now time.Time) error {
	var flag string
	err := s.db.QueryRow(`SELECT value FROM app_meta WHERE key = ?`, snoozeMigrationMetaKey).Scan(&flag)
	if err == nil && strings.TrimSpace(flag) == "1" {
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("读取稍后处理迁移标记失败：%w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("开启稍后处理迁移事务失败：%w", err)
	}
	defer tx.Rollback()

	rows, err := tx.Query(`SELECT id, local_snoozed_until FROM messages WHERE local_snoozed_until != ''`)
	if err != nil {
		return fmt.Errorf("读取待迁移稍后邮件失败：%w", err)
	}
	type snoozeUpdate struct {
		id, until string
	}
	updates := make([]snoozeUpdate, 0)
	for rows.Next() {
		var id, raw string
		if scanErr := rows.Scan(&id, &raw); scanErr != nil {
			_ = rows.Close()
			return fmt.Errorf("读取待迁移稍后邮件失败：%w", scanErr)
		}
		normalized := normalizeLegacySnoozeValue(raw, now)
		if normalized != raw {
			updates = append(updates, snoozeUpdate{id: id, until: normalized})
		}
	}
	if rErr := rows.Err(); rErr != nil {
		_ = rows.Close()
		return fmt.Errorf("遍历待迁移稍后邮件失败：%w", rErr)
	}
	if cErr := rows.Close(); cErr != nil {
		return fmt.Errorf("关闭待迁移稍后邮件游标失败：%w", cErr)
	}

	if len(updates) > 0 {
		stmt, pErr := tx.Prepare(`UPDATE messages SET local_snoozed_until = ? WHERE id = ?`)
		if pErr != nil {
			return fmt.Errorf("准备稍后处理迁移语句失败：%w", pErr)
		}
		for _, u := range updates {
			if _, eErr := stmt.Exec(u.until, u.id); eErr != nil {
				_ = stmt.Close()
				return fmt.Errorf("迁移稍后邮件 %s 失败：%w", u.id, eErr)
			}
		}
		if cErr := stmt.Close(); cErr != nil {
			return fmt.Errorf("关闭稍后处理迁移语句失败：%w", cErr)
		}
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO app_meta (key, value) VALUES (?, '1')`, snoozeMigrationMetaKey); err != nil {
		return fmt.Errorf("写入稍后处理迁移标记失败：%w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交稍后处理迁移事务失败：%w", err)
	}
	return nil
}

// SetLocalSnoozedAt 事务内同时更新 local_snoozed_until 与 local_snoozed_set_at；空串表示立即取消稍后（两列同步归零）。
func (s *MailStore) SetLocalSnoozedAt(messageID string, until string, setAtMs int64) error {
	id := strings.TrimSpace(messageID)
	if id == "" {
		return errors.New("未找到目标邮件")
	}
	now := time.Now()
	if setAtMs > 0 {
		now = time.UnixMilli(setAtMs)
	}
	normalized, err := normalizeSnoozeUntil(until, now)
	if err != nil {
		return err
	}
	if setAtMs <= 0 {
		setAtMs = now.UnixMilli()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var archived int
	if qErr := tx.QueryRow(`SELECT local_archived FROM messages WHERE id = ?`, id).Scan(&archived); qErr != nil {
		if errors.Is(qErr, sql.ErrNoRows) {
			return errors.New("未找到目标邮件")
		}
		return qErr
	}
	if normalized != "" && archived != 0 {
		return errors.New("该邮件已本地归档，请先取消归档后再设置稍后处理")
	}
	if normalized == "" {
		if _, err := tx.Exec(`UPDATE messages SET local_snoozed_until = '', local_snoozed_set_at = 0 WHERE id = ?`, id); err != nil {
			return err
		}
	} else {
		if _, err := tx.Exec(`UPDATE messages SET local_snoozed_until = ?, local_snoozed_set_at = ? WHERE id = ?`, normalized, setAtMs, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SetLocalSnoozed 保持既有存储层签名兼容：空串取消稍后；非空强校验 RFC3339 并同时记录设置时刻。
func (s *MailStore) SetLocalSnoozed(messageID string, until string) error {
	return s.SetLocalSnoozedAt(messageID, until, time.Now().UnixMilli())
}

const snoozeSummaryColumns = `
SELECT m.id, m.account_id, m.folder_id, m.remote_id, m.eas_remote_id, m.conversation_id, m.conversation_guid, m.internet_message_id,
	m.subject, m.sender_name, m.sender_email, m.to_json, m.cc_json, m.received_at,
	m.body_preview, m.is_read, m.has_attachments, m.local_starred, m.flag_status, m.importance, m.last_verb, m.categories_json, m.meeting_json, m.local_archived,
	m.local_snoozed_until, m.local_snoozed_set_at, m.body_cached, (m.eas_remote_id != '') AS has_eas_identity, m.read_state_revision
FROM messages m`

// WakeDueSnoozedMessages 在单事务内查出已到期的未归档稍后邮件，清零两列并返回被唤醒的邮件列表。
func (s *MailStore) WakeDueSnoozedMessages(now time.Time) ([]MessageSummary, error) {
	cutoff := now.UTC().Format(snoozeUntilLayout)
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	rows, err := tx.Query(snoozeSummaryColumns+`
WHERE m.local_snoozed_until != '' AND m.local_archived = 0 AND m.local_snoozed_until <= ?
ORDER BY m.local_snoozed_until ASC, m.received_at ASC`, cutoff)
	if err != nil {
		return nil, err
	}
	woken := make([]MessageSummary, 0)
	for rows.Next() {
		m, scanErr := scanMessageSummary(rows)
		if scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		woken = append(woken, m)
	}
	if rErr := rows.Err(); rErr != nil {
		_ = rows.Close()
		return nil, rErr
	}
	if cErr := rows.Close(); cErr != nil {
		return nil, cErr
	}
	if len(woken) == 0 {
		return []MessageSummary{}, nil
	}

	stmt, err := tx.Prepare(`UPDATE messages SET local_snoozed_until = '', local_snoozed_set_at = 0 WHERE id = ?`)
	if err != nil {
		return nil, err
	}
	for i := range woken {
		if _, err := stmt.Exec(woken[i].ID); err != nil {
			_ = stmt.Close()
			return nil, err
		}
	}
	if err := stmt.Close(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	for i := range woken {
		woken[i].LocalSnoozedUntil = ""
		woken[i].LocalSnoozedSetAt = 0
	}
	return woken, nil
}

// WakeSnoozedOnIncomingReplies 对每封新入库邮件检查同账号同会话内已稍后的邮件：
// 若该新邮件晚于稍后设置时刻（或旧数据缺失设置时刻时晚于原邮件时间），则视为对方提前回复并自动解除稍后。
func (s *MailStore) WakeSnoozedOnIncomingReplies(incoming []MessageSummary) ([]MessageSummary, error) {
	if len(incoming) == 0 {
		return []MessageSummary{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	accountEmails := make(map[string]string)
	folderTypes := make(map[string]string)
	wokenByID := make(map[string]MessageSummary)
	order := make([]string, 0)

	for _, in := range incoming {
		id := strings.TrimSpace(in.ID)
		accID := strings.TrimSpace(in.AccountID)
		if id == "" || accID == "" {
			continue
		}
		folderType, ok := folderTypes[in.FolderID]
		if !ok {
			qErr := tx.QueryRow(`SELECT folder_type FROM folders WHERE id = ?`, in.FolderID).Scan(&folderType)
			if qErr != nil && !errors.Is(qErr, sql.ErrNoRows) {
				return nil, qErr
			}
			if errors.Is(qErr, sql.ErrNoRows) {
				folderType = ""
			}
			folderTypes[in.FolderID] = folderType
		}
		switch folderType {
		case "sent", "drafts", "deleted", "junk":
			continue
		}
		accEmail, ok := accountEmails[accID]
		if !ok {
			var email string
			qErr := tx.QueryRow(`SELECT email FROM accounts WHERE id = ?`, accID).Scan(&email)
			if qErr != nil && !errors.Is(qErr, sql.ErrNoRows) {
				return nil, qErr
			}
			accEmail = strings.ToLower(strings.TrimSpace(email))
			accountEmails[accID] = accEmail
		}
		if accEmail != "" && strings.EqualFold(strings.TrimSpace(in.SenderEmail), accEmail) {
			continue
		}

		convGUID := effectiveConversationGUID(in.ConversationGUID, in.ConversationID)
		convID := strings.TrimSpace(in.ConversationID)
		if convGUID == "" && convID == "" {
			var dbConvID, dbConvGUID string
			qErr := tx.QueryRow(`SELECT conversation_id, conversation_guid FROM messages WHERE id = ? AND account_id = ?`, id, accID).Scan(&dbConvID, &dbConvGUID)
			if qErr != nil && !errors.Is(qErr, sql.ErrNoRows) {
				return nil, qErr
			}
			if qErr == nil {
				convID = strings.TrimSpace(dbConvID)
				convGUID = effectiveConversationGUID(dbConvGUID, dbConvID)
			}
			if convGUID == "" && convID == "" {
				continue
			}
		}
		query := snoozeSummaryColumns + `
WHERE m.account_id = ? AND m.local_snoozed_until != '' AND m.local_archived = 0 AND m.id != ?`
		args := []any{accID, id}
		if convGUID != "" {
			query += ` AND (m.conversation_guid = ?`
			args = append(args, convGUID)
			if convID != "" {
				query += ` OR (m.conversation_guid = '' AND m.conversation_id = ?)`
				args = append(args, convID)
			}
			query += `)`
		} else {
			query += ` AND m.conversation_guid = '' AND m.conversation_id = ?`
			args = append(args, convID)
		}

		rows, qErr := tx.Query(query, args...)
		if qErr != nil {
			return nil, qErr
		}
		candidates := make([]MessageSummary, 0)
		for rows.Next() {
			cand, scanErr := scanMessageSummary(rows)
			if scanErr != nil {
				_ = rows.Close()
				return nil, scanErr
			}
			candidates = append(candidates, cand)
		}
		if rErr := rows.Err(); rErr != nil {
			_ = rows.Close()
			return nil, rErr
		}
		if cErr := rows.Close(); cErr != nil {
			return nil, cErr
		}

		for _, cand := range candidates {
			if _, seen := wokenByID[cand.ID]; seen {
				continue
			}
			after := false
			if cand.LocalSnoozedSetAt > 0 {
				after = in.ReceivedAt > cand.LocalSnoozedSetAt
			} else {
				after = in.ReceivedAt > cand.ReceivedAt
			}
			if !after {
				continue
			}
			wokenByID[cand.ID] = cand
			order = append(order, cand.ID)
		}
	}

	if len(order) == 0 {
		return []MessageSummary{}, nil
	}
	stmt, err := tx.Prepare(`UPDATE messages SET local_snoozed_until = '', local_snoozed_set_at = 0 WHERE id = ?`)
	if err != nil {
		return nil, err
	}
	for _, id := range order {
		if _, err := stmt.Exec(id); err != nil {
			_ = stmt.Close()
			return nil, err
		}
	}
	if err := stmt.Close(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	woken := make([]MessageSummary, 0, len(order))
	for _, id := range order {
		m := wokenByID[id]
		m.LocalSnoozedUntil = ""
		m.LocalSnoozedSetAt = 0
		m.Source = "local"
		woken = append(woken, m)
	}
	return woken, nil
}

func (s *MailService) snoozeNow() time.Time {
	if s.snoozeNowFn != nil {
		return s.snoozeNowFn()
	}
	return time.Now()
}

// wakeDueSnoozedMessagesSafe 在后台 30s 巡检或应用启动时安全唤醒已到期稍后邮件。
func (s *MailService) wakeDueSnoozedMessagesSafe() {
	store, err := s.ensureStore()
	if err != nil {
		log.Printf("snooze: 读取本地存储失败: %v", err)
		return
	}
	woken, err := store.WakeDueSnoozedMessages(s.snoozeNow())
	if err != nil {
		log.Printf("snooze: 检查到期稍后邮件失败: %v", err)
		return
	}
	if len(woken) == 0 {
		return
	}
	s.handleSnoozedAwakened(woken, snoozeWakeReasonDue)
}

// wakeSnoozedByIncoming 在新邮件入库成功后自动解除同会话内已稍后邮件。
func (s *MailService) wakeSnoozedByIncoming(incoming []MessageSummary) {
	if len(incoming) == 0 {
		return
	}
	store, err := s.ensureStore()
	if err != nil {
		log.Printf("snooze: 读取本地存储失败: %v", err)
		return
	}
	woken, err := store.WakeSnoozedOnIncomingReplies(incoming)
	if err != nil {
		log.Printf("snooze: 解除提前回复的稍后邮件失败: %v", err)
		return
	}
	if len(woken) == 0 {
		return
	}
	s.handleSnoozedAwakened(woken, snoozeWakeReasonReply)
}

// handleSnoozedAwakened 统一处理稍后邮件唤醒后的角标、菜单栏、主窗口事件与原生通知，
// 调用方需确保已释放同步目录/账号锁，避免在持锁状态下回调前端或触发概览刷新。
func (s *MailService) handleSnoozedAwakened(woken []MessageSummary, reason string) {
	if len(woken) == 0 {
		return
	}
	if s.desktopReady.Load() {
		s.RefreshDockBadge()
	} else {
		s.notifyMenuBarSync()
	}
	s.emitMailUpdated(snoozeWakeUpdatedReason)
	_ = SnoozeWoken.Broadcast(SnoozeWokenPayload{Reason: reason, Messages: woken})
	s.notifySnoozedAwakened(woken, reason)
	s.triggerAutoMenuBarOverviewAsync()
}

func snoozeMessageDisplayLine(m MessageSummary) string {
	sender := strings.TrimSpace(m.SenderName)
	if sender == "" {
		sender = strings.TrimSpace(m.SenderEmail)
	}
	if sender == "" {
		sender = "未知发件人"
	}
	subject := strings.TrimSpace(m.Subject)
	if subject == "" {
		subject = "（无主题）"
	}
	return sender + "：" + subject
}

// buildSnoozeNotification 组装稍后唤醒原生通知；多封同时到期合并为 1 条避免刷屏。
func buildSnoozeNotification(woken []MessageSummary, reason string) mygo.NotificationOptions {
	if len(woken) == 0 {
		return mygo.NotificationOptions{}
	}
	first := woken[0]
	opts := mygo.NotificationOptions{
		ID:       snoozeNotificationPrefix + first.ID,
		Title:    "稍后提醒到期",
		Subtitle: "Aura Mail",
		Body:     snoozeMessageDisplayLine(first),
		Group:    snoozeNotificationGroup,
	}
	if reason == snoozeWakeReasonReply {
		opts.Subtitle = "对方已提前回复，已移回收件箱"
		if len(woken) > 1 {
			opts.Title = fmt.Sprintf("有 %d 封稍后邮件已移回收件箱", len(woken))
			opts.Body = snoozeMessageDisplayLine(first) + " 等"
		}
		return opts
	}
	if len(woken) > 1 {
		opts.Title = fmt.Sprintf("有 %d 封稍后邮件已到期", len(woken))
		opts.Body = snoozeMessageDisplayLine(first) + " 等"
	}
	return opts
}

func (s *MailService) notifySnoozedAwakened(woken []MessageSummary, reason string) {
	if len(woken) == 0 || !s.desktopReady.Load() {
		return
	}
	store, err := s.ensureStore()
	if err != nil {
		return
	}
	if !store.GetSyncSettings().EnableNotifications {
		return
	}
	opts := buildSnoozeNotification(woken, reason)
	if s.snoozeNotifyFn != nil {
		s.snoozeNotifyFn(opts)
		return
	}
	n := mygo.NewNotification(opts)
	_ = n.Show()
}
