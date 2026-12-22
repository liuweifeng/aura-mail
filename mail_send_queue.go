// 本文件承载 Undo Send 延迟发送缓冲队列：互斥状态机、幂等防重、撤销快照与退出保护。

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

const (
	sendQueueRecentKeyTTL = 10 * time.Minute

	sendQueueKindSend     = "send"
	sendQueueKindReply    = "reply"
	sendQueueKindReplyAll = "reply-all"
	sendQueueKindForward  = "forward"
)

// SendQueueUpdated 在延迟发送队列条目状态变化或队列内容变化时推送给主窗口前端。
var SendQueueUpdated = mygo.NewEvent[SendQueueUpdatedPayload]("mail:send-queue-updated")

type queuedSendPrepared struct {
	kind              string
	accountID         string
	draftID           string
	messageID         string
	replyAll          bool
	subject           string
	toSummary         []string
	attachments       []OutgoingAttachment
	inlineAttachments []InlineAttachmentInput
	sendInput         *SendMailInput
	replyInput        *ReplyMailInput
	forwardInput      *ForwardMailInput
}

func (s *MailService) sendQueueNow() time.Time {
	if s.sendQueueNowFn != nil {
		return s.sendQueueNowFn()
	}
	return time.Now()
}

func (s *MailService) ensureSendQueueLocked() {
	if s.sendQueue == nil {
		s.sendQueue = make(map[string]*PendingSendItem)
	}
	if s.sendQueueTimers == nil {
		s.sendQueueTimers = make(map[string]func())
	}
	if s.sendQueueRecentKeys == nil {
		s.sendQueueRecentKeys = make(map[string]int64)
	}
	if s.sendQueueReservedKeys == nil {
		s.sendQueueReservedKeys = make(map[string]int64)
	}
}

func (s *MailService) scheduleSendQueueTimer(delay time.Duration, fn func()) func() {
	if s.sendQueueTimerFn != nil {
		return s.sendQueueTimerFn(delay, fn)
	}
	timer := time.AfterFunc(delay, fn)
	return func() { timer.Stop() }
}

func (s *MailService) cleanupSendQueueRecentKeysLocked(nowMs int64) {
	ttlMs := sendQueueRecentKeyTTL.Milliseconds()
	for key, ts := range s.sendQueueRecentKeys {
		if nowMs-ts > ttlMs {
			delete(s.sendQueueRecentKeys, key)
		}
	}
}

// sendQueueKeyInUseLocked 同时检查 10 分钟短期幂等表与当前活跃条目，防止同一幂等键重复入队。
func (s *MailService) sendQueueKeyInUseLocked(key string, nowMs int64) bool {
	s.cleanupSendQueueRecentKeysLocked(nowMs)
	if _, dup := s.sendQueueRecentKeys[key]; dup {
		return true
	}
	if _, dup := s.sendQueueReservedKeys[key]; dup {
		return true
	}
	for _, item := range s.sendQueue {
		if item != nil && item.IdempotencyKey == key && (item.State == SendQueueStateQueued || item.State == SendQueueStateDispatching) {
			return true
		}
	}
	return false
}

func (s *MailService) broadcastSendQueueUpdated(payload SendQueueUpdatedPayload) {
	if payload.Timestamp == 0 {
		payload.Timestamp = s.sendQueueNow().UnixMilli()
	}
	if payload.Items == nil {
		payload.Items = []PendingSendView{}
	}
	if s.sendQueueUpdatedHook != nil {
		s.sendQueueUpdatedHook(payload)
		return
	}
	_ = SendQueueUpdated.Broadcast(payload)
}

func newSendQueueID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		return "send-" + hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("send-%d", time.Now().UnixNano())
}

func newSendQueueDraftID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err == nil {
		return "draft-" + hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("draft-%d", time.Now().UnixNano())
}

func cloneOutgoingAttachments(in []OutgoingAttachment) []OutgoingAttachment {
	if len(in) == 0 {
		return nil
	}
	out := make([]OutgoingAttachment, len(in))
	copy(out, in)
	return out
}

func cloneInlineAttachments(in []InlineAttachmentInput) []InlineAttachmentInput {
	if len(in) == 0 {
		return nil
	}
	out := make([]InlineAttachmentInput, len(in))
	copy(out, in)
	return out
}

func outgoingAttachmentsFromPaths(paths []string) []OutgoingAttachment {
	out := make([]OutgoingAttachment, 0, len(paths))
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		name := filepath.Base(p)
		ct := mime.TypeByExtension(filepath.Ext(name))
		if ct == "" {
			ct = "application/octet-stream"
		}
		att := OutgoingAttachment{Path: p, Name: name, ContentType: ct}
		if info, err := os.Stat(p); err == nil {
			att.SizeBytes = info.Size()
		}
		out = append(out, att)
	}
	return out
}

func pendingSendViewFromItem(item *PendingSendItem) PendingSendView {
	if item == nil {
		return PendingSendView{}
	}
	return PendingSendView{
		ID:                item.ID,
		IdempotencyKey:    item.IdempotencyKey,
		Kind:              item.Kind,
		AccountID:         item.AccountID,
		DraftID:           item.DraftID,
		MessageID:         item.MessageID,
		ReplyAll:          item.ReplyAll,
		Subject:           item.Subject,
		ToSummary:         append([]string{}, item.ToSummary...),
		SendAtMs:          item.SendAtMs,
		CreatedAtMs:       item.CreatedAtMs,
		DispatchedAtMs:    item.DispatchedAtMs,
		State:             item.State,
		Error:             item.Error,
		Attachments:       cloneOutgoingAttachments(item.Attachments),
		InlineAttachments: cloneInlineAttachments(item.InlineAttachments),
	}
}

func queuedSendSnapshotFromItem(item *PendingSendItem) QueuedSendSnapshot {
	snap := QueuedSendSnapshot{
		Kind:              item.Kind,
		AccountID:         item.AccountID,
		DraftID:           item.DraftID,
		MessageID:         item.MessageID,
		ReplyAll:          item.ReplyAll,
		Subject:           item.Subject,
		Attachments:       cloneOutgoingAttachments(item.Attachments),
		InlineAttachments: cloneInlineAttachments(item.InlineAttachments),
	}
	switch {
	case item.SendMailInput != nil:
		p := item.SendMailInput
		if snap.AccountID == "" {
			snap.AccountID = p.AccountID
		}
		if snap.DraftID == "" {
			snap.DraftID = p.DraftID
		}
		snap.To = append([]string(nil), p.To...)
		snap.Cc = append([]string(nil), p.Cc...)
		snap.Bcc = append([]string(nil), p.Bcc...)
		if snap.Subject == "" {
			snap.Subject = p.Subject
		}
		snap.Body = p.Body
		snap.BodyHTML = p.BodyHTML
		snap.Importance = p.Importance
		snap.AttachmentPaths = append([]string(nil), p.AttachmentPaths...)
	case item.ReplyMailInput != nil:
		p := item.ReplyMailInput
		if snap.AccountID == "" {
			snap.AccountID = p.AccountID
		}
		if snap.DraftID == "" {
			snap.DraftID = p.DraftID
		}
		if snap.MessageID == "" {
			snap.MessageID = p.MessageID
		}
		snap.ReplyAll = p.ReplyAll
		snap.To = append([]string(nil), p.To...)
		snap.Cc = append([]string(nil), p.Cc...)
		snap.Bcc = append([]string(nil), p.Bcc...)
		if snap.Subject == "" {
			snap.Subject = p.Subject
		}
		snap.Body = p.Body
		snap.BodyHTML = p.BodyHTML
		snap.Importance = p.Importance
		snap.AttachmentPaths = append([]string(nil), p.AttachmentPaths...)
	case item.ForwardMailInput != nil:
		p := item.ForwardMailInput
		if snap.AccountID == "" {
			snap.AccountID = p.AccountID
		}
		if snap.DraftID == "" {
			snap.DraftID = p.DraftID
		}
		if snap.MessageID == "" {
			snap.MessageID = p.MessageID
		}
		snap.To = append([]string(nil), p.To...)
		snap.Cc = append([]string(nil), p.Cc...)
		snap.Bcc = append([]string(nil), p.Bcc...)
		snap.Body = p.Body
		snap.BodyHTML = p.BodyHTML
		snap.Importance = p.Importance
		snap.AttachmentPaths = append([]string(nil), p.AttachmentPaths...)
	}
	return snap
}

// prepareQueuedSend 校验入队载荷、解析草稿标题与账号，并在入队前把最新内容落库 local_drafts，
// 确保退出或失败时用户内容不会丢失。禁止在持有 sendQueueMu 时调用（内部会访问 SQLite）。
func (s *MailService) prepareQueuedSend(store *MailStore, input EnqueueSendInput, now time.Time) (queuedSendPrepared, error) {
	payloadCount := 0
	if input.SendMailInput != nil {
		payloadCount++
	}
	if input.ReplyMailInput != nil {
		payloadCount++
	}
	if input.ForwardMailInput != nil {
		payloadCount++
	}
	if payloadCount != 1 {
		return queuedSendPrepared{}, errors.New("发送队列载荷必须且只能包含一种发送类型")
	}

	kind := strings.ToLower(strings.TrimSpace(input.Kind))
	if kind == "" {
		switch {
		case input.SendMailInput != nil:
			kind = sendQueueKindSend
		case input.ReplyMailInput != nil:
			if input.ReplyMailInput.ReplyAll {
				kind = sendQueueKindReplyAll
			} else {
				kind = sendQueueKindReply
			}
		case input.ForwardMailInput != nil:
			kind = sendQueueKindForward
		}
	}

	var (
		out             queuedSendPrepared
		accountID       string
		messageID       string
		draftID         string
		subject         string
		body            string
		toList          []string
		ccList          []string
		bccList         []string
		attachmentPaths []string
		inlineInPayload []InlineAttachmentInput
	)

	switch kind {
	case sendQueueKindSend:
		if input.SendMailInput == nil {
			return queuedSendPrepared{}, errors.New("发送队列载荷与类型不匹配")
		}
		p := *input.SendMailInput
		accountID = strings.TrimSpace(p.AccountID)
		if accountID == "" {
			return queuedSendPrepared{}, errors.New("缺少发信账号")
		}
		p.AccountID = accountID
		draftID = strings.TrimSpace(p.DraftID)
		subject = strings.TrimSpace(p.Subject)
		body = p.Body
		toList = append([]string(nil), p.To...)
		ccList = append([]string(nil), p.Cc...)
		bccList = append([]string(nil), p.Bcc...)
		attachmentPaths = append([]string(nil), p.AttachmentPaths...)
		inlineInPayload = append([]InlineAttachmentInput(nil), p.InlineAttachments...)
		out.sendInput = &p
	case sendQueueKindReply, sendQueueKindReplyAll:
		if input.ReplyMailInput == nil {
			return queuedSendPrepared{}, errors.New("发送队列载荷与类型不匹配")
		}
		p := *input.ReplyMailInput
		if kind == sendQueueKindReply && p.ReplyAll {
			kind = sendQueueKindReplyAll
		}
		if kind == sendQueueKindReplyAll {
			p.ReplyAll = true
		}
		messageID = strings.TrimSpace(p.MessageID)
		if messageID == "" {
			return queuedSendPrepared{}, errors.New("缺少待回复的原邮件")
		}
		summary, err := store.GetMessageSummary(messageID)
		if err != nil {
			return queuedSendPrepared{}, fmt.Errorf("未找到待回复的原邮件：%w", err)
		}
		accountID = strings.TrimSpace(p.AccountID)
		if accountID == "" {
			accountID = summary.AccountID
		}
		if accountID == "" {
			return queuedSendPrepared{}, errors.New("缺少发信账号")
		}
		p.AccountID = accountID
		p.MessageID = messageID
		draftID = strings.TrimSpace(p.DraftID)
		subject = strings.TrimSpace(p.Subject)
		if subject == "" {
			subject = ensureSubjectPrefix(summary.Subject, "Re: ")
		}
		p.Subject = subject
		body = p.Body
		toList = append([]string(nil), p.To...)
		if len(toList) == 0 && strings.TrimSpace(summary.SenderEmail) != "" {
			toList = []string{strings.TrimSpace(summary.SenderEmail)}
		}
		ccList = append([]string(nil), p.Cc...)
		bccList = append([]string(nil), p.Bcc...)
		attachmentPaths = append([]string(nil), p.AttachmentPaths...)
		inlineInPayload = append([]InlineAttachmentInput(nil), p.InlineAttachments...)
		out.replyAll = p.ReplyAll
		out.replyInput = &p
	case sendQueueKindForward:
		if input.ForwardMailInput == nil {
			return queuedSendPrepared{}, errors.New("发送队列载荷与类型不匹配")
		}
		p := *input.ForwardMailInput
		messageID = strings.TrimSpace(p.MessageID)
		if messageID == "" {
			return queuedSendPrepared{}, errors.New("缺少待转发的原邮件")
		}
		summary, err := store.GetMessageSummary(messageID)
		if err != nil {
			return queuedSendPrepared{}, fmt.Errorf("未找到待转发的原邮件：%w", err)
		}
		accountID = strings.TrimSpace(p.AccountID)
		if accountID == "" {
			accountID = summary.AccountID
		}
		if accountID == "" {
			return queuedSendPrepared{}, errors.New("缺少发信账号")
		}
		p.AccountID = accountID
		p.MessageID = messageID
		draftID = strings.TrimSpace(p.DraftID)
		subject = ensureSubjectPrefix(summary.Subject, "Fwd: ")
		body = p.Body
		toList = append([]string(nil), p.To...)
		ccList = append([]string(nil), p.Cc...)
		bccList = append([]string(nil), p.Bcc...)
		attachmentPaths = append([]string(nil), p.AttachmentPaths...)
		inlineInPayload = append([]InlineAttachmentInput(nil), p.InlineAttachments...)
		out.forwardInput = &p
	default:
		return queuedSendPrepared{}, fmt.Errorf("暂不支持的发送类型：%s", kind)
	}

	acc, err := store.GetAccount(accountID)
	if err != nil {
		return queuedSendPrepared{}, fmt.Errorf("未找到发信账号：%w", err)
	}
	if acc.Paused {
		return queuedSendPrepared{}, errors.New("该账号当前已暂停使用，请在「设置 → 账号与发件人」恢复后再发送")
	}
	if acc.ReadOnlyMode {
		return queuedSendPrepared{}, errors.New("该账号当前开启了「只读保护模式」，请在「设置 → 账号与发件人」关闭只读保护后再发送")
	}

	if draftID == "" {
		draftID = newSendQueueDraftID()
	}
	switch kind {
	case sendQueueKindSend:
		out.sendInput.DraftID = draftID
	case sendQueueKindReply, sendQueueKindReplyAll:
		out.replyInput.DraftID = draftID
	case sendQueueKindForward:
		out.forwardInput.DraftID = draftID
	}

	// 撤销恢复时尽量还原用户编辑区的原始正文（而非附带发信渲染签名的最终正文），避免恢复后重复追加签名。
	// DraftBody 为指针：显式空串表示用户正文确实为空（例如仅富文本签名/纯附件邮件），nil 才回落到载荷正文。
	draftBody := body
	if input.DraftBody != nil {
		draftBody = *input.DraftBody
	}
	draft := LocalDraft{
		ID:               draftID,
		AccountID:        accountID,
		ReplyToMessageID: messageID,
		To:               strings.Join(toList, ", "),
		Cc:               strings.Join(ccList, ", "),
		Bcc:              strings.Join(bccList, ", "),
		Subject:          subject,
		Body:             draftBody,
		Source:           "user",
		UpdatedAt:        now.UnixMilli(),
	}
	if existing, getErr := store.GetLocalDraft(draftID); getErr == nil {
		draft.RemoteID = existing.RemoteID
		draft.SyncedToServer = existing.SyncedToServer
		draft.Attachments = existing.Attachments
		if strings.TrimSpace(existing.Source) != "" {
			draft.Source = existing.Source
			draft.SourceAgent = existing.SourceAgent
		}
	}
	saved, saveErr := store.SaveDraft(draft)
	if saveErr != nil {
		return queuedSendPrepared{}, fmt.Errorf("保存待发草稿失败：%w", saveErr)
	}

	attachments := input.Attachments
	if len(attachments) == 0 {
		attachments = outgoingAttachmentsFromPaths(attachmentPaths)
	}
	attachments = cloneOutgoingAttachments(attachments)
	inlineAttachments := input.InlineAttachments
	if len(inlineAttachments) == 0 {
		inlineAttachments = inlineInPayload
	}
	inlineAttachments = cloneInlineAttachments(inlineAttachments)

	out.kind = kind
	out.accountID = accountID
	out.draftID = saved.ID
	out.messageID = messageID
	out.subject = subject
	out.toSummary = append([]string{}, toList...)
	out.attachments = attachments
	out.inlineAttachments = inlineAttachments
	return out, nil
}

func (s *MailService) activeSendQueueViewsLocked() []PendingSendView {
	items := make([]*PendingSendItem, 0, len(s.sendQueue))
	for _, item := range s.sendQueue {
		if item == nil {
			continue
		}
		if item.State == SendQueueStateQueued || item.State == SendQueueStateDispatching {
			items = append(items, item)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].CreatedAtMs != items[j].CreatedAtMs {
			return items[i].CreatedAtMs < items[j].CreatedAtMs
		}
		return items[i].ID < items[j].ID
	})
	views := make([]PendingSendView, 0, len(items))
	for _, item := range items {
		views = append(views, pendingSendViewFromItem(item))
	}
	return views
}

// QueueSendMail 将一次显式人工发送请求放入受控延迟缓冲队列，返回脱敏视图。
// 幂等键在 10 分钟内重复提交会被直接拒绝，防止连点或 IPC 重试造成重复投递。
func (s *MailService) QueueSendMail(ctx context.Context, input EnqueueSendInput) (PendingSendView, error) {
	store, err := s.ensureStore()
	if err != nil {
		return PendingSendView{}, err
	}
	key := strings.TrimSpace(input.IdempotencyKey)
	if key == "" {
		return PendingSendView{}, errors.New("缺少发送幂等键，请重新发起发送")
	}
	now := s.sendQueueNow()
	nowMs := now.UnixMilli()

	s.sendQueueMu.Lock()
	s.ensureSendQueueLocked()
	if s.sendQueueKeyInUseLocked(key, nowMs) {
		s.sendQueueMu.Unlock()
		return PendingSendView{}, errors.New("该发送请求已提交，请勿重复发送")
	}
	// 先占位幂等键，阻止并发同键请求穿透首次检查后各自写草稿；校验/落库失败会在下方释放占位。
	s.sendQueueReservedKeys[key] = nowMs
	s.sendQueueMu.Unlock()

	prepared, err := s.prepareQueuedSend(store, input, now)
	if err != nil {
		s.sendQueueMu.Lock()
		delete(s.sendQueueReservedKeys, key)
		s.sendQueueMu.Unlock()
		return PendingSendView{}, err
	}
	delaySeconds := store.GetSendSettings().UndoSendSeconds
	if delaySeconds < 0 {
		delaySeconds = 0
	}
	item := &PendingSendItem{
		ID:                newSendQueueID(),
		IdempotencyKey:    key,
		Kind:              prepared.kind,
		AccountID:         prepared.accountID,
		DraftID:           prepared.draftID,
		MessageID:         prepared.messageID,
		ReplyAll:          prepared.replyAll,
		Subject:           prepared.subject,
		ToSummary:         append([]string{}, prepared.toSummary...),
		SendAtMs:          nowMs + int64(delaySeconds)*1000,
		CreatedAtMs:       nowMs,
		State:             SendQueueStateQueued,
		Attachments:       cloneOutgoingAttachments(prepared.attachments),
		InlineAttachments: cloneInlineAttachments(prepared.inlineAttachments),
		SendMailInput:     prepared.sendInput,
		ReplyMailInput:    prepared.replyInput,
		ForwardMailInput:  prepared.forwardInput,
	}

	s.sendQueueMu.Lock()
	s.ensureSendQueueLocked()
	delete(s.sendQueueReservedKeys, key)
	nowAtInsertMs := s.sendQueueNow().UnixMilli()
	if _, dup := s.sendQueueRecentKeys[key]; dup {
		s.sendQueueMu.Unlock()
		return PendingSendView{}, errors.New("该发送请求已提交，请勿重复发送")
	}
	s.sendQueue[item.ID] = item
	s.sendQueueRecentKeys[key] = nowAtInsertMs
	cancel := s.scheduleSendQueueTimer(time.Duration(delaySeconds)*time.Second, func() {
		s.dispatchQueuedSendByTimer(item.ID)
	})
	s.sendQueueTimers[item.ID] = cancel
	view := pendingSendViewFromItem(item)
	active := s.activeSendQueueViewsLocked()
	s.sendQueueMu.Unlock()

	s.broadcastSendQueueUpdated(SendQueueUpdatedPayload{
		Item:        &view,
		Items:       active,
		ActiveCount: len(active),
		Timestamp:   nowMs,
	})
	return view, nil
}

// 返回待发队列当前活跃条目（queued / dispatching），供前端重新挂载时恢复 Toast。
func (s *MailService) ListPendingSends() ([]PendingSendView, error) {
	s.sendQueueMu.Lock()
	defer s.sendQueueMu.Unlock()
	s.ensureSendQueueLocked()
	s.cleanupSendQueueRecentKeysLocked(s.sendQueueNow().UnixMilli())
	return s.activeSendQueueViewsLocked(), nil
}

// CancelQueuedSend 原子取消仍在撤销窗口内的任务；与到期派发竞争同一把互斥锁，严格互补。
// 进入 dispatching 后返回 cancelled=false 与中文提示，避免“点撤销但邮件已发出”的假撤销。
func (s *MailService) CancelQueuedSend(queueID string) (CancelSendResult, error) {
	id := strings.TrimSpace(queueID)
	s.sendQueueMu.Lock()
	s.ensureSendQueueLocked()
	item, ok := s.sendQueue[id]
	if !ok || item == nil {
		s.sendQueueMu.Unlock()
		return CancelSendResult{Cancelled: false, QueueID: id, Reason: "该邮件已不在撤销窗口内"}, nil
	}
	if item.State != SendQueueStateQueued {
		reason := "该邮件已不在撤销窗口内"
		if item.State == SendQueueStateDispatching {
			reason = "邮件已进入发送通道，无法撤销"
		}
		s.sendQueueMu.Unlock()
		return CancelSendResult{Cancelled: false, QueueID: id, Reason: reason}, nil
	}
	item.State = SendQueueStateCanceled
	if cancel, ok := s.sendQueueTimers[id]; ok {
		cancel()
		delete(s.sendQueueTimers, id)
	}
	delete(s.sendQueue, id)
	snapshot := queuedSendSnapshotFromItem(item)
	view := pendingSendViewFromItem(item)
	active := s.activeSendQueueViewsLocked()
	draftID := item.DraftID
	timestamp := s.sendQueueNow().UnixMilli()
	s.sendQueueMu.Unlock()

	// 草稿绝不删除；读取失败时仍返回快照，确保前端可重建撰写窗口。
	var draft *LocalDraft
	if store, err := s.ensureStore(); err == nil && strings.TrimSpace(draftID) != "" {
		if loaded, dErr := store.GetLocalDraft(draftID); dErr == nil {
			d := loaded
			draft = &d
		}
	}
	s.broadcastSendQueueUpdated(SendQueueUpdatedPayload{
		Item:        &view,
		Items:       active,
		ActiveCount: len(active),
		Timestamp:   timestamp,
	})
	return CancelSendResult{
		Cancelled: true,
		QueueID:   id,
		DraftID:   draftID,
		Draft:     draft,
		Snapshot:  &snapshot,
	}, nil
}

// SendQueuedNow 跳过剩余等待立即派发，同样经互斥锁原子 CAS 从 queued 进入 dispatching。
func (s *MailService) SendQueuedNow(queueID string) error {
	id := strings.TrimSpace(queueID)
	s.sendQueueMu.Lock()
	s.ensureSendQueueLocked()
	item, ok := s.sendQueue[id]
	if !ok || item == nil {
		s.sendQueueMu.Unlock()
		return errors.New("该发送任务已结束或不存在")
	}
	if item.State != SendQueueStateQueued {
		s.sendQueueMu.Unlock()
		return errors.New("邮件已进入发送通道，请勿重复发送")
	}
	snapshot, transitioned := s.beginSendDispatchLocked(id)
	active := s.activeSendQueueViewsLocked()
	s.sendQueueMu.Unlock()
	if !transitioned {
		return errors.New("该发送任务已不在撤销窗口内")
	}
	view := pendingSendViewFromItem(&snapshot)
	s.broadcastSendQueueUpdated(SendQueueUpdatedPayload{
		Item:        &view,
		Items:       active,
		ActiveCount: len(active),
		Timestamp:   snapshot.DispatchedAtMs,
	})
	go s.executeQueuedSend(snapshot)
	return nil
}

// beginSendDispatchLocked 要求调用方持有 sendQueueMu，把 queued 原子转移为 dispatching 并停表。
func (s *MailService) beginSendDispatchLocked(queueID string) (PendingSendItem, bool) {
	item, ok := s.sendQueue[queueID]
	if !ok || item == nil || item.State != SendQueueStateQueued {
		return PendingSendItem{}, false
	}
	nowMs := s.sendQueueNow().UnixMilli()
	item.State = SendQueueStateDispatching
	item.DispatchedAtMs = nowMs
	s.sendQueueRecentKeys[item.IdempotencyKey] = nowMs
	if cancel, ok := s.sendQueueTimers[queueID]; ok {
		cancel()
		delete(s.sendQueueTimers, queueID)
	}
	return *item, true
}

func (s *MailService) dispatchQueuedSendByTimer(queueID string) {
	s.sendQueueMu.Lock()
	s.ensureSendQueueLocked()
	_, ok := s.sendQueue[queueID]
	if !ok {
		s.sendQueueMu.Unlock()
		return
	}
	snapshot, transitioned := s.beginSendDispatchLocked(queueID)
	active := s.activeSendQueueViewsLocked()
	s.sendQueueMu.Unlock()
	if !transitioned {
		return
	}
	view := pendingSendViewFromItem(&snapshot)
	s.broadcastSendQueueUpdated(SendQueueUpdatedPayload{
		Item:        &view,
		Items:       active,
		ActiveCount: len(active),
		Timestamp:   snapshot.DispatchedAtMs,
	})
	s.executeQueuedSend(snapshot)
}

// executeQueuedSend 在锁外执行真实发送；绝不自动重试，失败后保留草稿并推送中文错误文案。
func (s *MailService) executeQueuedSend(item PendingSendItem) {
	ctx := context.Background()
	var err error
	if s.sendQueueDispatchFn != nil {
		err = s.sendQueueDispatchFn(ctx, item)
	} else {
		err = s.dispatchQueuedSendDefault(ctx, item)
	}
	if err == nil && strings.TrimSpace(item.DraftID) != "" {
		// 真实发信链路已在 cleanupDraftAfterSend 内删除草稿；此处兜底覆盖注入发送器场景。
		if store, storeErr := s.ensureStore(); storeErr == nil {
			_ = store.DeleteLocalDraft(item.DraftID)
		}
	}
	finishedAt := s.sendQueueNow().UnixMilli()

	s.sendQueueMu.Lock()
	s.ensureSendQueueLocked()
	delete(s.sendQueue, item.ID)
	if cancel, ok := s.sendQueueTimers[item.ID]; ok {
		cancel()
		delete(s.sendQueueTimers, item.ID)
	}
	active := s.activeSendQueueViewsLocked()
	s.sendQueueMu.Unlock()

	finished := item
	if err != nil {
		finished.State = SendQueueStateFailed
		finished.Error = strings.TrimSpace(err.Error())
		if finished.Error == "" {
			finished.Error = "发送失败，请检查草稿后重试"
		}
	} else {
		finished.State = SendQueueStateSent
		finished.Error = ""
	}
	view := pendingSendViewFromItem(&finished)
	s.broadcastSendQueueUpdated(SendQueueUpdatedPayload{
		Item:        &view,
		Items:       active,
		ActiveCount: len(active),
		Timestamp:   finishedAt,
	})
}

func (s *MailService) dispatchQueuedSendDefault(ctx context.Context, item PendingSendItem) error {
	switch item.Kind {
	case sendQueueKindSend:
		if item.SendMailInput == nil {
			return errors.New("发送队列载荷缺失")
		}
		return s.SendMail(ctx, *item.SendMailInput)
	case sendQueueKindReply, sendQueueKindReplyAll:
		if item.ReplyMailInput == nil {
			return errors.New("回复队列载荷缺失")
		}
		in := *item.ReplyMailInput
		if item.Kind == sendQueueKindReplyAll {
			in.ReplyAll = true
		}
		return s.ReplyMail(ctx, in)
	case sendQueueKindForward:
		if item.ForwardMailInput == nil {
			return errors.New("转发队列载荷缺失")
		}
		return s.ForwardMail(ctx, *item.ForwardMailInput)
	default:
		return fmt.Errorf("暂不支持的发送类型：%s", item.Kind)
	}
}

// pendingSendQueueCounts 返回当前仍处于撤销窗口内（queued）与已进入发送通道（dispatching）的任务数量。
func (s *MailService) pendingSendQueueCounts() (queued int, dispatching int) {
	s.sendQueueMu.Lock()
	defer s.sendQueueMu.Unlock()
	for _, item := range s.sendQueue {
		if item == nil {
			continue
		}
		switch item.State {
		case SendQueueStateQueued:
			queued++
		case SendQueueStateDispatching:
			dispatching++
		}
	}
	return queued, dispatching
}

// HasPendingQueuedSends 返回是否仍有尚在撤销窗口内（queued）的待发任务。
func (s *MailService) HasPendingQueuedSends() bool {
	queued, _ := s.pendingSendQueueCounts()
	return queued > 0
}

// CancelAllOnQuit 在应用退出前原子取消全部 queued 任务并保留草稿，返回被取消数量；绝不静默偷发。
func (s *MailService) CancelAllOnQuit() int {
	canceled, active := s.cancelAllQueuedSendsLocked()
	if len(canceled) == 0 {
		return 0
	}
	timestamp := s.sendQueueNow().UnixMilli()
	for i := range canceled {
		view := canceled[i]
		s.broadcastSendQueueUpdated(SendQueueUpdatedPayload{
			Item:        &view,
			Items:       active,
			ActiveCount: len(active),
			Timestamp:   timestamp,
		})
	}
	return len(canceled)
}

func (s *MailService) cancelAllQueuedSendsLocked() ([]PendingSendView, []PendingSendView) {
	s.sendQueueMu.Lock()
	defer s.sendQueueMu.Unlock()
	s.ensureSendQueueLocked()
	items := make([]*PendingSendItem, 0)
	for _, item := range s.sendQueue {
		if item != nil && item.State == SendQueueStateQueued {
			items = append(items, item)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].CreatedAtMs != items[j].CreatedAtMs {
			return items[i].CreatedAtMs < items[j].CreatedAtMs
		}
		return items[i].ID < items[j].ID
	})
	canceled := make([]PendingSendView, 0, len(items))
	for _, item := range items {
		item.State = SendQueueStateCanceled
		if cancel, ok := s.sendQueueTimers[item.ID]; ok {
			cancel()
			delete(s.sendQueueTimers, item.ID)
		}
		delete(s.sendQueue, item.ID)
		canceled = append(canceled, pendingSendViewFromItem(item))
	}
	return canceled, s.activeSendQueueViewsLocked()
}

// stopSendQueueOnClose 在进程退出收尾时静默停表并丢弃未到期任务（不广播，不触发任何网络发送）。
func (s *MailService) stopSendQueueOnClose() {
	_, _ = s.cancelAllQueuedSendsLocked()
	s.sendQueueMu.Lock()
	s.ensureSendQueueLocked()
	for id, cancel := range s.sendQueueTimers {
		cancel()
		delete(s.sendQueueTimers, id)
	}
	for key := range s.sendQueueReservedKeys {
		delete(s.sendQueueReservedKeys, key)
	}
	s.sendQueueMu.Unlock()
}
