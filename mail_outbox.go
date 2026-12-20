// 本文件承载离线/弱网幂等状态写回重试队列（Outbox）：
// 严格仅限 read / star / categories 三类幂等状态；严禁将发送、回复、转发、删除或移动邮件入队。

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
)

const (
	outboxFieldRead       = "read"
	outboxFieldStar       = "star"
	outboxFieldCategories = "categories"

	outboxMaxAttempts     = 12
	outboxFlushBatchLimit = 20
	outboxFlushTimeout    = 10 * time.Second
)

// PendingStatusWrite 表示 SQLite 中一条待同步到服务器的幂等状态修改记录。
type PendingStatusWrite struct {
	MessageID   string
	AccountID   string
	Field       string // read | star | categories
	PayloadJSON string
	Revision    int64
	Attempts    int
	NextRetryAt int64
	LastError   string
	UpdatedAt   int64
}

type outboxBoolPayload struct {
	Value bool `json:"value"`
}

// outboxCategoriesPayload 额外记录待删除的历史标签集合，确保 IMAP 连续离线改分类时不会漏删旧标签。
type outboxCategoriesPayload struct {
	Categories []string `json:"categories"`
	Removed    []string `json:"removed,omitempty"`
}

func (s *MailService) outboxNow() time.Time {
	if s.outboxNowFn != nil {
		return s.outboxNowFn()
	}
	return time.Now()
}

// tryLockOutboxFlush 按账号非阻塞加锁，保证同一账号同时只有一个 Outbox 消费循环（最外层锁）。
func (s *MailService) tryLockOutboxFlush(accountID string) (func(), bool) {
	s.outboxFlushMu.Lock()
	if s.outboxFlushLocks == nil {
		s.outboxFlushLocks = make(map[string]*sync.Mutex)
	}
	mu := s.outboxFlushLocks[accountID]
	if mu == nil {
		mu = &sync.Mutex{}
		s.outboxFlushLocks[accountID] = mu
	}
	s.outboxFlushMu.Unlock()
	if !mu.TryLock() {
		return nil, false
	}
	return mu.Unlock, true
}

func outboxBackoffDuration(attempts int) time.Duration {
	switch {
	case attempts <= 1:
		return 30 * time.Second
	case attempts == 2:
		return 1 * time.Minute
	case attempts == 3:
		return 2 * time.Minute
	case attempts == 4:
		return 5 * time.Minute
	case attempts == 5:
		return 10 * time.Minute
	default:
		return 15 * time.Minute
	}
}

func encodeOutboxBool(val bool) string {
	b, _ := json.Marshal(outboxBoolPayload{Value: val})
	return string(b)
}

func decodeOutboxBool(raw string) (bool, error) {
	var p outboxBoolPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return false, err
	}
	return p.Value, nil
}

func encodeOutboxCategories(clean, removed []string) string {
	if clean == nil {
		clean = []string{}
	}
	b, _ := json.Marshal(outboxCategoriesPayload{
		Categories: clean,
		Removed:    dedupeTrimmedStrings(removed),
	})
	return string(b)
}

func decodeOutboxCategories(raw string) (outboxCategoriesPayload, error) {
	var p outboxCategoriesPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return outboxCategoriesPayload{}, err
	}
	if p.Categories == nil {
		p.Categories = []string{}
	}
	return p, nil
}

func dedupeTrimmedStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		v := strings.TrimSpace(s)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func diffRemovedCategories(prev, next []string) []string {
	if len(prev) == 0 {
		return nil
	}
	keep := make(map[string]struct{}, len(next))
	for _, n := range next {
		keep[strings.TrimSpace(n)] = struct{}{}
	}
	var removed []string
	for _, old := range prev {
		v := strings.TrimSpace(old)
		if v == "" {
			continue
		}
		if _, ok := keep[v]; !ok {
			removed = append(removed, v)
		}
	}
	return dedupeTrimmedStrings(removed)
}

// mergeOutboxCategoriesPayload 合并同一邮件连续离线修改分类的待删除集合。
func mergeOutboxCategoriesPayload(existingRaw, incomingRaw string) string {
	next, err := decodeOutboxCategories(incomingRaw)
	if err != nil {
		return incomingRaw
	}
	old, err := decodeOutboxCategories(existingRaw)
	if err != nil {
		return encodeOutboxCategories(next.Categories, next.Removed)
	}
	keep := make(map[string]struct{}, len(next.Categories))
	for _, c := range next.Categories {
		keep[strings.TrimSpace(c)] = struct{}{}
	}
	mergedRemoved := make([]string, 0, len(old.Removed)+len(old.Categories)+len(next.Removed))
	for _, list := range [][]string{old.Removed, old.Categories, next.Removed} {
		for _, item := range list {
			v := strings.TrimSpace(item)
			if v == "" {
				continue
			}
			if _, ok := keep[v]; ok {
				continue
			}
			mergedRemoved = append(mergedRemoved, v)
		}
	}
	return encodeOutboxCategories(next.Categories, mergedRemoved)
}

func compactOutboxError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	runes := []rune(msg)
	if len(runes) > 300 {
		return string(runes[:300]) + "…"
	}
	return msg
}

// withEASWriteHintQueued 在 EAS 写回失败且已入队时附加统一提示（保留既有「本地已更新」「暂未同步到服务器」子串）。
func withEASWriteHintQueued(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%w（本地已更新，暂未同步到服务器，联网后将自动重试）", err)
}

// withStatusWriteQueuedHint 在非 EAS 通道写回失败且已入队时附加统一提示。
func withStatusWriteQueuedHint(prefix string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s，暂未同步到服务器（联网后将自动重试）：%w", prefix, err)
}

// isRetryableStatusWriteError 区分可重试的弱网/临时服务端故障与不可重试的永久错误。
func isRetryableStatusWriteError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	msg := strings.ToLower(strings.TrimSpace(err.Error()))
	// 认证/授权/凭据失效、参数或协议非法、远端对象永久不存在均属于不可重试错误
	nonRetryableMarkers := []string{
		"401", "403", "unauthorized", "forbidden",
		"认证失败", "凭据", "钥匙串", "token 已失效", "登录已过期",
		"暂不支持的协议", "非法字符", "不能包含空格", "invalid character",
		"必须是合法的 https", "http 404", "status 404", "erroritemnotfound",
	}
	for _, marker := range nonRetryableMarkers {
		if strings.Contains(msg, marker) {
			return false
		}
	}
	return true
}

// ---- SQLite pending_status_writes 持久化存取 ----

func (s *MailStore) UpsertPendingStatusWrite(accountID, messageID, field, payloadJSON, lastErr string, nextRetryAt int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	nowMs := time.Now().UnixMilli()
	var oldRev int64
	var oldPayload string
	err := s.db.QueryRow(`SELECT revision, payload_json FROM pending_status_writes WHERE message_id = ? AND field = ?`, messageID, field).Scan(&oldRev, &oldPayload)
	if err == nil {
		finalPayload := payloadJSON
		if field == outboxFieldCategories {
			finalPayload = mergeOutboxCategoriesPayload(oldPayload, payloadJSON)
		}
		newRev := oldRev + 1
		_, uErr := s.db.Exec(
			`UPDATE pending_status_writes
			 SET account_id = ?, payload_json = ?, revision = ?, attempts = 0, next_retry_at = ?, last_error = ?, updated_at = ?
			 WHERE message_id = ? AND field = ?`,
			accountID, finalPayload, newRev, nextRetryAt, lastErr, nowMs, messageID, field,
		)
		return newRev, uErr
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	_, iErr := s.db.Exec(
		`INSERT INTO pending_status_writes(message_id, account_id, field, payload_json, revision, attempts, next_retry_at, last_error, updated_at)
		 VALUES(?, ?, ?, ?, 1, 0, ?, ?, ?)`,
		messageID, accountID, field, payloadJSON, nextRetryAt, lastErr, nowMs,
	)
	return 1, iErr
}

// UpdatePendingStatusWriteIfExists 仅在队列中原本已存在该 (message_id, field) 记录时升级 revision 并更新目标值，
// 保证正常在线路径（队列为空）0 次写盘。
func (s *MailStore) UpdatePendingStatusWriteIfExists(accountID, messageID, field, payloadJSON string, nextRetryAt int64) (int64, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var oldRev int64
	var oldPayload string
	err := s.db.QueryRow(`SELECT revision, payload_json FROM pending_status_writes WHERE message_id = ? AND field = ?`, messageID, field).Scan(&oldRev, &oldPayload)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	finalPayload := payloadJSON
	if field == outboxFieldCategories {
		finalPayload = mergeOutboxCategoriesPayload(oldPayload, payloadJSON)
	}
	newRev := oldRev + 1
	_, uErr := s.db.Exec(
		`UPDATE pending_status_writes
		 SET account_id = ?, payload_json = ?, revision = ?, attempts = 0, next_retry_at = ?, last_error = '', updated_at = ?
		 WHERE message_id = ? AND field = ?`,
		accountID, finalPayload, newRev, nextRetryAt, time.Now().UnixMilli(), messageID, field,
	)
	return newRev, uErr == nil, uErr
}

func (s *MailStore) CompletePendingStatusWriteIfRevision(messageID, field string, expectedRev int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM pending_status_writes WHERE message_id = ? AND field = ? AND revision = ?`, messageID, field, expectedRev)
	return err
}

func (s *MailStore) DeletePendingStatusWriteIfRevision(messageID, field string, expectedRev int64) error {
	return s.CompletePendingStatusWriteIfRevision(messageID, field, expectedRev)
}

func (s *MailStore) MarkPendingStatusWriteFailed(messageID, field string, expectedRev int64, nextRetryAt int64, lastErr string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var attempts int
	err := s.db.QueryRow(
		`SELECT attempts FROM pending_status_writes WHERE message_id = ? AND field = ? AND revision = ?`,
		messageID, field, expectedRev,
	).Scan(&attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	nextAttempts := attempts + 1
	if nextAttempts >= outboxMaxAttempts {
		_, dErr := s.db.Exec(`DELETE FROM pending_status_writes WHERE message_id = ? AND field = ? AND revision = ?`, messageID, field, expectedRev)
		return true, dErr
	}
	_, uErr := s.db.Exec(
		`UPDATE pending_status_writes SET attempts = ?, next_retry_at = ?, last_error = ?, updated_at = ?
		 WHERE message_id = ? AND field = ? AND revision = ?`,
		nextAttempts, nextRetryAt, lastErr, time.Now().UnixMilli(), messageID, field, expectedRev,
	)
	return false, uErr
}

func (s *MailStore) ClearAccountPendingStatusWrites(accountID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.db.Exec(`DELETE FROM pending_status_writes WHERE account_id = ?`, accountID)
	return err
}

func (s *MailStore) CountDuePendingStatusWrites(nowMs int64) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM pending_status_writes WHERE next_retry_at <= ?`, nowMs).Scan(&n)
	return n
}

func (s *MailStore) ListDuePendingStatusWrites(accountID string, nowMs int64, limit int) ([]PendingStatusWrite, error) {
	if limit <= 0 {
		limit = outboxFlushBatchLimit
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(
		`SELECT message_id, account_id, field, payload_json, revision, attempts, next_retry_at, last_error, updated_at
		 FROM pending_status_writes
		 WHERE account_id = ? AND next_retry_at <= ?
		 ORDER BY next_retry_at ASC, updated_at ASC
		 LIMIT ?`,
		accountID, nowMs, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPendingStatusWrites(rows)
}

func (s *MailStore) ListPendingStatusWritesByFolder(accountID, folderID string) ([]PendingStatusWrite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(
		`SELECT p.message_id, p.account_id, p.field, p.payload_json, p.revision, p.attempts, p.next_retry_at, p.last_error, p.updated_at
		 FROM pending_status_writes p
		 JOIN messages m ON m.id = p.message_id
		 WHERE p.account_id = ? AND m.folder_id = ?`,
		accountID, folderID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPendingStatusWrites(rows)
}

func (s *MailStore) ListAllPendingStatusWrites(accountID string) ([]PendingStatusWrite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(
		`SELECT message_id, account_id, field, payload_json, revision, attempts, next_retry_at, last_error, updated_at
		 FROM pending_status_writes
		 WHERE account_id = ?
		 ORDER BY updated_at ASC`,
		accountID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanPendingStatusWrites(rows)
}

func scanPendingStatusWrites(rows *sql.Rows) ([]PendingStatusWrite, error) {
	var out []PendingStatusWrite
	for rows.Next() {
		var p PendingStatusWrite
		if err := rows.Scan(&p.MessageID, &p.AccountID, &p.Field, &p.PayloadJSON, &p.Revision, &p.Attempts, &p.NextRetryAt, &p.LastError, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *MailService) recordPendingStatusWriteOutcome(
	store *MailStore,
	accountID, messageID, field, payloadJSON string,
	preRev int64,
	hasPre bool,
	easAttempted bool,
	prefix string,
	syncErr error,
) error {
	if syncErr == nil {
		if hasPre {
			_ = store.CompletePendingStatusWriteIfRevision(messageID, field, preRev)
		}
		return nil
	}
	if isRetryableStatusWriteError(syncErr) {
		// 首次失败将 next_retry_at 设为当前时刻，保证用户恢复网络后点同步或下一拍 30s 轮询可立即补写；
		// 仅在后续后台重试继续失败时才按指数退避（30s -> 1m -> 2m -> 5m -> 10m -> 15m）拉长间隔。
		if hasPre {
			_, _ = store.MarkPendingStatusWriteFailed(messageID, field, preRev, s.outboxNow().UnixMilli(), compactOutboxError(syncErr))
		} else {
			_, _ = store.UpsertPendingStatusWrite(accountID, messageID, field, payloadJSON, compactOutboxError(syncErr), s.outboxNow().UnixMilli())
		}
		if easAttempted {
			return withEASWriteHintQueued(syncErr)
		}
		return withStatusWriteQueuedHint(prefix, syncErr)
	}
	if hasPre {
		_ = store.DeletePendingStatusWriteIfRevision(messageID, field, preRev)
	}
	if easAttempted {
		return withEASWriteHint(syncErr)
	}
	return fmt.Errorf("%s，但同步至服务器失败：%w", prefix, syncErr)
}

func (s *MailService) recordPendingStatusWriteQueuedOrFail(
	store *MailStore,
	accountID, messageID, field, payloadJSON string,
	preRev int64,
	hasPre bool,
	prefix string,
	err error,
) error {
	return s.recordPendingStatusWriteOutcome(store, accountID, messageID, field, payloadJSON, preRev, hasPre, false, prefix, err)
}

// ---- 同步入库保护 ----

// restorePendingStatusWritesForFolder 在远端元数据同步入库后，用本地待同步队列中的最新目标值覆盖服务器旧状态。
func (s *MailService) restorePendingStatusWritesForFolder(store *MailStore, accountID, folderID string) {
	if store == nil || strings.TrimSpace(accountID) == "" || strings.TrimSpace(folderID) == "" {
		return
	}
	items, err := store.ListPendingStatusWritesByFolder(accountID, folderID)
	if err != nil || len(items) == 0 {
		return
	}
	for _, item := range items {
		switch item.Field {
		case outboxFieldRead:
			if v, err := decodeOutboxBool(item.PayloadJSON); err == nil {
				_ = store.MarkLocalRead(item.MessageID, v)
			}
		case outboxFieldStar:
			if v, err := decodeOutboxBool(item.PayloadJSON); err == nil {
				_ = store.SetLocalStarred(item.MessageID, v)
			}
		case outboxFieldCategories:
			if p, err := decodeOutboxCategories(item.PayloadJSON); err == nil {
				_, _ = store.UpdateMessageCategories(item.MessageID, p.Categories)
			}
		}
	}
}

// ---- 共享的底层远端状态写回函数 ----

func (s *MailService) syncMessageReadRemote(
	ctx context.Context,
	store *MailStore,
	acc Account,
	secret AccountSecret,
	summary MessageSummary,
	isRead bool,
) (bool, error) {
	easAttempted := false
	var syncErr error
	switch acc.Provider {
	case ProviderExchangeGraph:
		syncErr = s.graphClient.SetReadStatus(ctx, acc.Endpoint, secret.AccessToken, summary.RemoteID, isRead)
	case ProviderExchangeEWS:
		_, syncErr = s.runEWSDualWrite(ctx, acc,
			func(c context.Context) error {
				if strings.HasPrefix(summary.RemoteID, "eas:") {
					// 该邮件系外网 EAS 通道收取，EWS 无法处理（未发起任何写请求），交由调度改走 EAS
					return errEASOnlyTarget
				}
				return s.ewsClient.SetReadStatus(c, acc.Endpoint, EWSAuthType(acc.AuthMode), secret.Username, secret.Password, summary.RemoteID, isRead)
			},
			func(c context.Context) error {
				easAttempted = true
				easSecret := s.ensureEASSecretReady(acc, secret)
				folder, easMsgID, resolveErr := s.resolveEASMessageTarget(c, store, acc, easSecret, summary)
				if resolveErr != nil {
					return resolveErr
				}
				_, wErr := s.easItemWriteWithSelfHealResult(c, store, acc, easSecret, folder, summary, easMsgID, func(cc context.Context, fldID, syncKey, msgID string, updater func(string)) (string, error) {
					return s.getEASClient().SetReadStatus(cc, easEndpointForAccount(acc), easSecret.Username, easSecret.Password, easSecret.DeviceID, easSecret.ProtocolVersion, easSecret.PolicyKey, fldID, syncKey, msgID, isRead, updater)
				})
				return wErr
			},
		)
	case ProviderExchangeEAS:
		easAttempted = true
		folder, fErr := store.GetFolder(summary.FolderID)
		if fErr != nil {
			syncErr = fmt.Errorf("未找到邮件所属目录：%w", fErr)
			break
		}
		easMsgID := easMessageRemoteID(summary)
		if easMsgID == "" {
			syncErr = errors.New("该邮件缺少服务器索引，请先同步账号后重试")
			break
		}
		_, syncErr = s.easItemWriteWithSelfHealResult(ctx, store, acc, secret, folder, summary, easMsgID, func(cc context.Context, fldID, syncKey, msgID string, updater func(string)) (string, error) {
			return s.getEASClient().SetReadStatus(cc, acc.Endpoint, secret.Username, secret.Password, secret.DeviceID, secret.ProtocolVersion, secret.PolicyKey, fldID, syncKey, msgID, isRead, updater)
		})
	case ProviderIMAP:
		if isRead {
			syncErr = s.getIMAPClient().SetFlags(ctx, imapAuthFor(acc, secret), imapRefFor(summary), []imap.Flag{imap.FlagSeen}, nil)
		} else {
			syncErr = s.getIMAPClient().SetFlags(ctx, imapAuthFor(acc, secret), imapRefFor(summary), nil, []imap.Flag{imap.FlagSeen})
		}
	default:
		syncErr = fmt.Errorf("暂不支持的协议：%s", acc.Provider)
	}
	return easAttempted, syncErr
}

func (s *MailService) syncMessageStarRemote(
	ctx context.Context,
	store *MailStore,
	acc Account,
	secret AccountSecret,
	summary MessageSummary,
	starred bool,
) (bool, error) {
	easAttempted := false
	var syncErr error
	switch acc.Provider {
	case ProviderExchangeGraph:
		syncErr = s.graphClient.SetFlagStatus(ctx, acc.Endpoint, secret.AccessToken, summary.RemoteID, starred)
	case ProviderExchangeEWS:
		_, syncErr = s.runEWSDualWrite(ctx, acc,
			func(c context.Context) error {
				if strings.HasPrefix(summary.RemoteID, "eas:") {
					return errEASOnlyTarget
				}
				return s.ewsClient.SetFlagStatus(c, acc.Endpoint, EWSAuthType(acc.AuthMode), secret.Username, secret.Password, summary.RemoteID, starred)
			},
			func(c context.Context) error {
				easAttempted = true
				easSecret := s.ensureEASSecretReady(acc, secret)
				folder, easMsgID, resolveErr := s.resolveEASMessageTarget(c, store, acc, easSecret, summary)
				if resolveErr != nil {
					return resolveErr
				}
				_, wErr := s.easItemWriteWithSelfHealResult(c, store, acc, easSecret, folder, summary, easMsgID, func(cc context.Context, fldID, syncKey, msgID string, updater func(string)) (string, error) {
					return s.getEASClient().SetFlagStatus(cc, easEndpointForAccount(acc), easSecret.Username, easSecret.Password, easSecret.DeviceID, easSecret.ProtocolVersion, easSecret.PolicyKey, fldID, syncKey, msgID, starred, updater)
				})
				return wErr
			},
		)
	case ProviderExchangeEAS:
		easAttempted = true
		folder, fErr := store.GetFolder(summary.FolderID)
		if fErr != nil {
			syncErr = fmt.Errorf("未找到邮件所属目录：%w", fErr)
			break
		}
		easMsgID := easMessageRemoteID(summary)
		if easMsgID == "" {
			syncErr = errors.New("该邮件缺少外网通道索引，请先同步账号后重试")
			break
		}
		_, syncErr = s.easItemWriteWithSelfHealResult(ctx, store, acc, secret, folder, summary, easMsgID, func(cc context.Context, fldID, syncKey, msgID string, updater func(string)) (string, error) {
			return s.getEASClient().SetFlagStatus(cc, acc.Endpoint, secret.Username, secret.Password, secret.DeviceID, secret.ProtocolVersion, secret.PolicyKey, fldID, syncKey, msgID, starred, updater)
		})
	case ProviderIMAP:
		if starred {
			syncErr = s.getIMAPClient().SetFlags(ctx, imapAuthFor(acc, secret), imapRefFor(summary), []imap.Flag{imap.FlagFlagged}, nil)
		} else {
			syncErr = s.getIMAPClient().SetFlags(ctx, imapAuthFor(acc, secret), imapRefFor(summary), nil, []imap.Flag{imap.FlagFlagged})
		}
	default:
		syncErr = fmt.Errorf("暂不支持的协议：%s", acc.Provider)
	}
	return easAttempted, syncErr
}

func (s *MailService) syncMessageCategoriesRemote(
	ctx context.Context,
	store *MailStore,
	acc Account,
	secret AccountSecret,
	summary MessageSummary,
	removedCategories []string,
	clean []string,
) (bool, error) {
	easAttempted := false
	var syncErr error
	switch acc.Provider {
	case ProviderExchangeGraph:
		syncErr = s.graphClient.UpdateCategories(ctx, acc.Endpoint, secret.AccessToken, summary.RemoteID, clean)
	case ProviderExchangeEWS:
		_, syncErr = s.runEWSDualWrite(ctx, acc,
			func(c context.Context) error {
				if strings.HasPrefix(summary.RemoteID, "eas:") {
					return errEASOnlyTarget
				}
				return s.ewsClient.UpdateCategories(c, acc.Endpoint, EWSAuthType(acc.AuthMode), secret.Username, secret.Password, summary.RemoteID, clean)
			},
			func(c context.Context) error {
				easAttempted = true
				easSecret := s.ensureEASSecretReady(acc, secret)
				folder, easMsgID, resolveErr := s.resolveEASMessageTarget(c, store, acc, easSecret, summary)
				if resolveErr != nil {
					return resolveErr
				}
				return s.easItemWriteWithSelfHeal(c, store, acc, easSecret, folder, summary, easMsgID, func(cc context.Context, fldID, syncKey, msgID string, updater func(string)) (string, error) {
					return s.getEASClient().UpdateCategories(cc, easEndpointForAccount(acc), easSecret.Username, easSecret.Password, easSecret.DeviceID, easSecret.ProtocolVersion, easSecret.PolicyKey, fldID, syncKey, msgID, clean, updater)
				})
			},
		)
	case ProviderExchangeEAS:
		easAttempted = true
		folder, fErr := store.GetFolder(summary.FolderID)
		if fErr != nil {
			syncErr = fmt.Errorf("未找到邮件所属目录：%w", fErr)
			break
		}
		easMsgID := easMessageRemoteID(summary)
		if easMsgID == "" {
			syncErr = errors.New("该邮件缺少外网通道索引，请先同步账号后重试")
			break
		}
		syncErr = s.easItemWriteWithSelfHeal(ctx, store, acc, secret, folder, summary, easMsgID, func(cc context.Context, fldID, syncKey, msgID string, updater func(string)) (string, error) {
			return s.getEASClient().UpdateCategories(cc, acc.Endpoint, secret.Username, secret.Password, secret.DeviceID, secret.ProtocolVersion, secret.PolicyKey, fldID, syncKey, msgID, clean, updater)
		})
	case ProviderIMAP:
		keep := make(map[string]bool, len(clean))
		var add []imap.Flag
		for _, name := range clean {
			keep[name] = true
			if flag, fErr := imapCategoryFlag(name); fErr == nil {
				add = append(add, flag)
			}
		}
		var remove []imap.Flag
		for _, name := range removedCategories {
			if keep[name] {
				continue
			}
			if flag, fErr := imapCategoryFlag(name); fErr == nil {
				remove = append(remove, flag)
			}
		}
		if len(add) > 0 || len(remove) > 0 {
			syncErr = s.getIMAPClient().SetFlags(ctx, imapAuthFor(acc, secret), imapRefFor(summary), add, remove)
		}
	default:
		syncErr = fmt.Errorf("暂不支持的协议：%s", acc.Provider)
	}
	return easAttempted, syncErr
}

// ---- Outbox 消费引擎 ----

// flushPendingStatusWrites 安全消费指定账号下到期的幂等状态写回任务（单飞、限时、只读保护优先）。
func (s *MailService) flushPendingStatusWrites(ctx context.Context, accountID string) int {
	unlock, ok := s.tryLockOutboxFlush(accountID)
	if !ok {
		return 0
	}
	defer unlock()

	store, err := s.ensureStore()
	if err != nil {
		return 0
	}
	acc, err := store.GetAccount(accountID)
	if err != nil || acc.Paused {
		return 0
	}
	if acc.ReadOnlyMode {
		_ = store.ClearAccountPendingStatusWrites(accountID)
		return 0
	}

	now := s.outboxNow()
	nowMs := now.UnixMilli()
	items, err := store.ListDuePendingStatusWrites(accountID, nowMs, outboxFlushBatchLimit)
	if err != nil || len(items) == 0 {
		return 0
	}

	fCtx, cancel := context.WithTimeout(ctx, outboxFlushTimeout)
	defer cancel()

	secret, secErr := s.resolveValidSecret(fCtx, acc)
	if secErr != nil {
		return 0
	}

	flushed := 0
	consecutiveTransportFailures := 0
	for _, item := range items {
		if fCtx.Err() != nil {
			break
		}
		summary, gErr := store.GetMessageSummary(item.MessageID)
		if gErr != nil {
			if errors.Is(gErr, sql.ErrNoRows) {
				_ = store.DeletePendingStatusWriteIfRevision(item.MessageID, item.Field, item.Revision)
			}
			continue
		}

		var writeErr error
		switch item.Field {
		case outboxFieldRead:
			isRead, dErr := decodeOutboxBool(item.PayloadJSON)
			if dErr != nil {
				_ = store.DeletePendingStatusWriteIfRevision(item.MessageID, item.Field, item.Revision)
				continue
			}
			_, writeErr = s.syncMessageReadRemote(fCtx, store, acc, secret, summary, isRead)
			_ = store.MarkLocalRead(item.MessageID, isRead)
		case outboxFieldStar:
			starred, dErr := decodeOutboxBool(item.PayloadJSON)
			if dErr != nil {
				_ = store.DeletePendingStatusWriteIfRevision(item.MessageID, item.Field, item.Revision)
				continue
			}
			_, writeErr = s.syncMessageStarRemote(fCtx, store, acc, secret, summary, starred)
			_ = store.SetLocalStarred(item.MessageID, starred)
		case outboxFieldCategories:
			payload, dErr := decodeOutboxCategories(item.PayloadJSON)
			if dErr != nil {
				_ = store.DeletePendingStatusWriteIfRevision(item.MessageID, item.Field, item.Revision)
				continue
			}
			_, writeErr = s.syncMessageCategoriesRemote(fCtx, store, acc, secret, summary, payload.Removed, payload.Categories)
			_, _ = store.UpdateMessageCategories(item.MessageID, payload.Categories)
		default:
			_ = store.DeletePendingStatusWriteIfRevision(item.MessageID, item.Field, item.Revision)
			continue
		}

		if writeErr == nil {
			_ = store.CompletePendingStatusWriteIfRevision(item.MessageID, item.Field, item.Revision)
			flushed++
			consecutiveTransportFailures = 0
			continue
		}

		if !isRetryableStatusWriteError(writeErr) {
			log.Printf("[outbox] 丢弃不可重试状态写回 account=%s field=%s err=%v", accountID, item.Field, compactOutboxError(writeErr))
			_ = store.DeletePendingStatusWriteIfRevision(item.MessageID, item.Field, item.Revision)
			continue
		}

		nextRetryAt := s.outboxNow().Add(outboxBackoffDuration(item.Attempts + 1)).UnixMilli()
		dropped, _ := store.MarkPendingStatusWriteFailed(item.MessageID, item.Field, item.Revision, nextRetryAt, compactOutboxError(writeErr))
		if dropped {
			log.Printf("[outbox] 状态写回达到最大重试次数后放弃 account=%s field=%s err=%v", accountID, item.Field, compactOutboxError(writeErr))
		}
		consecutiveTransportFailures++
		if consecutiveTransportFailures >= 2 {
			// 连续网络/服务端失败说明通道当前不可用，提前结束本轮避免逐条空等超时
			break
		}
	}

	if flushed > 0 {
		s.RefreshDockBadge()
	}
	return flushed
}

func (s *MailService) flushDuePendingStatusWritesSafe() {
	store, err := s.ensureStore()
	if err != nil {
		return
	}
	if store.CountDuePendingStatusWrites(s.outboxNow().UnixMilli()) == 0 {
		return
	}
	accounts, err := store.ListAccounts()
	if err != nil || len(accounts) == 0 {
		return
	}
	for _, acc := range accounts {
		if acc.Paused {
			continue
		}
		if acc.ReadOnlyMode {
			_ = store.ClearAccountPendingStatusWrites(acc.ID)
			continue
		}
		s.flushPendingStatusWrites(context.Background(), acc.ID)
	}
}
