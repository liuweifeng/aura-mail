package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type sendQueueTestClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *sendQueueTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *sendQueueTestClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type sendQueueTimerEntry struct {
	delay    time.Duration
	callback func()
	canceled bool
	fired    bool
}

type sendQueueTestTimer struct {
	mu      sync.Mutex
	entries []*sendQueueTimerEntry
}

func (f *sendQueueTestTimer) after(d time.Duration, fn func()) func() {
	entry := &sendQueueTimerEntry{delay: d, callback: fn}
	f.mu.Lock()
	f.entries = append(f.entries, entry)
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		entry.canceled = true
		f.mu.Unlock()
	}
}

func (f *sendQueueTestTimer) lastEntry() *sendQueueTimerEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.entries) == 0 {
		return nil
	}
	return f.entries[len(f.entries)-1]
}

func (f *sendQueueTestTimer) entryAt(index int) *sendQueueTimerEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	if index < 0 || index >= len(f.entries) {
		return nil
	}
	return f.entries[index]
}

func (f *sendQueueTestTimer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.entries)
}

func (f *sendQueueTestTimer) fire(entry *sendQueueTimerEntry) bool {
	f.mu.Lock()
	if entry == nil || entry.canceled || entry.fired {
		f.mu.Unlock()
		return false
	}
	entry.fired = true
	fn := entry.callback
	f.mu.Unlock()
	fn()
	return true
}

func (f *sendQueueTestTimer) fireLast() bool {
	return f.fire(f.lastEntry())
}

type sendQueueEventCapture struct {
	mu     sync.Mutex
	events []SendQueueUpdatedPayload
}

func (c *sendQueueEventCapture) record(payload SendQueueUpdatedPayload) {
	copied := SendQueueUpdatedPayload{
		Items:       append([]PendingSendView{}, payload.Items...),
		ActiveCount: payload.ActiveCount,
		Timestamp:   payload.Timestamp,
	}
	if payload.Item != nil {
		item := *payload.Item
		item.ToSummary = append([]string{}, item.ToSummary...)
		copied.Item = &item
	}
	c.mu.Lock()
	c.events = append(c.events, copied)
	c.mu.Unlock()
}

func (c *sendQueueEventCapture) snapshot() []SendQueueUpdatedPayload {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]SendQueueUpdatedPayload{}, c.events...)
}

func (c *sendQueueEventCapture) itemStates() []string {
	states := make([]string, 0)
	for _, ev := range c.snapshot() {
		if ev.Item != nil {
			states = append(states, string(ev.Item.State))
		}
	}
	return states
}

type fakeSendQueueDispatcher struct {
	mu      sync.Mutex
	calls   []PendingSendItem
	err     error
	gate    chan struct{}
	started chan struct{}
}

func (d *fakeSendQueueDispatcher) dispatch(_ context.Context, item PendingSendItem) error {
	d.mu.Lock()
	d.calls = append(d.calls, item)
	gate := d.gate
	started := d.started
	err := d.err
	d.mu.Unlock()
	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	if gate != nil {
		<-gate
	}
	return err
}

func (d *fakeSendQueueDispatcher) callCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.calls)
}

func (d *fakeSendQueueDispatcher) callsSnapshot() []PendingSendItem {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]PendingSendItem{}, d.calls...)
}

func (d *fakeSendQueueDispatcher) setErr(err error) {
	d.mu.Lock()
	d.err = err
	d.mu.Unlock()
}

func newSendQueueTestService(t *testing.T, undoSendSeconds int) (*MailService, *MailStore, *sendQueueTestClock, *sendQueueTestTimer, *sendQueueEventCapture) {
	t.Helper()
	store, err := openMailStore(t.TempDir())
	if err != nil {
		t.Fatalf("打开测试数据库失败：%v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	acc := Account{
		ID:          "acc-queue",
		Label:       "队列测试",
		DisplayName: "示例用户",
		Email:       "alice@example.test",
		Provider:    ProviderExchangeEWS,
		AuthMode:    "basic",
	}
	if err := store.UpsertAccount(acc); err != nil {
		t.Fatalf("写入测试账号失败：%v", err)
	}
	if undoSendSeconds >= 0 {
		if _, err := store.SaveSendSettings(SendSettings{
			UndoSendSeconds:        undoSendSeconds,
			WarnMissingAttachment:  true,
			WarnExternalRecipients: true,
		}); err != nil {
			t.Fatalf("写入发信设置失败：%v", err)
		}
	}
	clock := &sendQueueTestClock{now: time.Date(2030, 1, 1, 10, 0, 0, 0, time.UTC)}
	timer := &sendQueueTestTimer{}
	capture := &sendQueueEventCapture{}
	svc := &MailService{store: store}
	svc.sendQueueNowFn = clock.Now
	svc.sendQueueTimerFn = timer.after
	svc.sendQueueUpdatedHook = capture.record
	return svc, store, clock, timer, capture
}

func seedSendQueueTestMessage(t *testing.T, store *MailStore, id, subject, senderEmail string) MessageSummary {
	t.Helper()
	acc := Account{ID: "acc-queue", Label: "队列测试", Email: "alice@example.test", Provider: ProviderExchangeEWS, AuthMode: "basic"}
	folder := Folder{ID: "acc-queue-inbox", AccountID: acc.ID, RemoteID: "INBOX", DisplayName: "收件箱", FolderType: "inbox"}
	if err := store.UpsertFolders([]Folder{folder}); err != nil {
		t.Fatalf("写入测试文件夹失败：%v", err)
	}
	msg := MessageSummary{
		ID:          id,
		AccountID:   acc.ID,
		FolderID:    folder.ID,
		RemoteID:    "remote-" + id,
		Subject:     subject,
		SenderEmail: senderEmail,
		SenderName:  "示例发件人",
		ReceivedAt:  time.Now().UnixMilli(),
	}
	if err := store.UpsertMessageSummaries([]MessageSummary{msg}); err != nil {
		t.Fatalf("写入测试邮件失败：%v", err)
	}
	return msg
}

func sendQueueStringPtr(value string) *string {
	return &value
}

func sampleQueueSendInput(key string) EnqueueSendInput {
	return EnqueueSendInput{
		Kind:           sendQueueKindSend,
		IdempotencyKey: key,
		DraftBody:      sendQueueStringPtr("原始正文内容"),
		SendMailInput: &SendMailInput{
			AccountID:       "acc-queue",
			To:              []string{"bob@example.test"},
			Cc:              []string{"carol@example.test"},
			Bcc:             []string{"dave@example.test"},
			Subject:         "季度评审材料",
			Body:            "最终发送正文",
			BodyHTML:        "<p>最终发送正文</p>",
			Importance:      "high",
			AttachmentPaths: []string{"/tmp/aura-mail-queue-test/report.pdf"},
			InlineAttachments: []InlineAttachmentInput{
				{ContentID: "cid-1", Path: "/tmp/aura-mail-queue-test/image.png", Name: "image.png", ContentType: "image/png"},
			},
		},
		Attachments: []OutgoingAttachment{
			{Path: "/tmp/aura-mail-queue-test/report.pdf", Name: "report.pdf", SizeBytes: 1024, ContentType: "application/pdf"},
		},
		InlineAttachments: []InlineAttachmentInput{
			{ContentID: "cid-1", Path: "/tmp/aura-mail-queue-test/image.png", Name: "image.png", ContentType: "image/png"},
		},
	}
}

func TestSendQueueCancelBeforeExpiryRestoresDraftAndAttachments(t *testing.T) {
	svc, store, _, timer, capture := newSendQueueTestService(t, 5)
	dispatcher := &fakeSendQueueDispatcher{}
	svc.sendQueueDispatchFn = dispatcher.dispatch

	view, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("key-cancel-1"))
	if err != nil {
		t.Fatalf("入队失败：%v", err)
	}
	if view.State != SendQueueStateQueued || view.ID == "" || view.DraftID == "" {
		t.Fatalf("入队视图不符合预期：%+v", view)
	}
	if view.SendAtMs-view.CreatedAtMs != 5000 {
		t.Fatalf("默认 5 秒缓冲应反映在 sendAtMs 上，差值=%d", view.SendAtMs-view.CreatedAtMs)
	}
	entry := timer.lastEntry()
	if entry == nil || entry.delay != 5*time.Second {
		t.Fatalf("定时器延迟应为 5s，实际=%v", entry)
	}
	stored, err := store.GetLocalDraft(view.DraftID)
	if err != nil {
		t.Fatalf("入队前应已保存本地草稿：%v", err)
	}
	if stored.Body != "原始正文内容" || stored.Subject != "季度评审材料" || stored.To != "bob@example.test" {
		t.Fatalf("草稿内容不符合预期：%+v", stored)
	}

	result, err := svc.CancelQueuedSend(view.ID)
	if err != nil {
		t.Fatalf("取消失败：%v", err)
	}
	if !result.Cancelled || result.DraftID != view.DraftID {
		t.Fatalf("取消结果不符合预期：%+v", result)
	}
	if result.Draft == nil || result.Draft.Body != "原始正文内容" {
		t.Fatalf("取消应返回可恢复草稿快照：%+v", result.Draft)
	}
	if result.Snapshot == nil || result.Snapshot.Subject != "季度评审材料" || result.Snapshot.Body != "最终发送正文" {
		t.Fatalf("取消快照缺失正文或主题：%+v", result.Snapshot)
	}
	if len(result.Snapshot.Attachments) != 1 || result.Snapshot.Attachments[0].Name != "report.pdf" {
		t.Fatalf("取消快照应保留附件元信息：%+v", result.Snapshot.Attachments)
	}
	if len(result.Snapshot.InlineAttachments) != 1 || result.Snapshot.InlineAttachments[0].ContentID != "cid-1" {
		t.Fatalf("取消快照应保留内联图元信息：%+v", result.Snapshot.InlineAttachments)
	}
	if got := len(result.Snapshot.To); got != 1 || result.Snapshot.To[0] != "bob@example.test" {
		t.Fatalf("取消快照应保留收件人：%+v", result.Snapshot.To)
	}
	if result.Snapshot.Importance != "high" || len(result.Snapshot.AttachmentPaths) != 1 {
		t.Fatalf("取消快照应保留重要性与附件路径：%+v", result.Snapshot)
	}

	if timer.fireLast() {
		t.Fatalf("已取消任务的定时器不应触发派发")
	}
	if dispatcher.callCount() != 0 {
		t.Fatalf("撤销后不应出网，实际发信次数=%d", dispatcher.callCount())
	}
	if _, err := store.GetLocalDraft(view.DraftID); err != nil {
		t.Fatalf("撤销后草稿必须保留：%v", err)
	}
	if pending, _ := svc.ListPendingSends(); len(pending) != 0 {
		t.Fatalf("取消后队列应为空：%+v", pending)
	}
	again, err := svc.CancelQueuedSend(view.ID)
	if err != nil || again.Cancelled || again.Reason == "" {
		t.Fatalf("重复取消应返回 cancelled=false 与提示：%+v err=%v", again, err)
	}
	states := strings.Join(capture.itemStates(), ",")
	if states != "queued,canceled" {
		t.Fatalf("事件状态流转应为 queued,canceled，实际=%s", states)
	}
}

func TestSendQueueExpirySendsOnceAndCleansDraft(t *testing.T) {
	svc, store, _, timer, capture := newSendQueueTestService(t, 8)
	dispatcher := &fakeSendQueueDispatcher{}
	svc.sendQueueDispatchFn = dispatcher.dispatch

	view, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("key-expire-1"))
	if err != nil {
		t.Fatalf("入队失败：%v", err)
	}
	if view.SendAtMs-view.CreatedAtMs != 8000 {
		t.Fatalf("默认缓冲应为 8 秒，差值=%d", view.SendAtMs-view.CreatedAtMs)
	}
	entry := timer.lastEntry()
	if entry == nil || entry.delay != 8*time.Second {
		t.Fatalf("定时器延迟应为 8s，实际=%v", entry)
	}
	if !timer.fire(entry) {
		t.Fatalf("到期定时器应成功触发")
	}
	if dispatcher.callCount() != 1 {
		t.Fatalf("到期应真实发信 1 次，实际=%d", dispatcher.callCount())
	}
	calls := dispatcher.callsSnapshot()
	if calls[0].Kind != sendQueueKindSend || calls[0].SendMailInput == nil {
		t.Fatalf("派发载荷不符合预期：%+v", calls[0])
	}
	if calls[0].SendMailInput == nil || calls[0].SendMailInput.DraftID != view.DraftID {
		t.Fatalf("派发载荷应携带草稿 ID 便于发送后清理：%+v", calls[0].SendMailInput)
	}
	if _, err := store.GetLocalDraft(view.DraftID); err == nil {
		t.Fatalf("真实发送成功后应清理本地草稿")
	}
	if pending, _ := svc.ListPendingSends(); len(pending) != 0 {
		t.Fatalf("发送完成后队列应为空：%+v", pending)
	}
	states := strings.Join(capture.itemStates(), ",")
	if states != "queued,dispatching,sent" {
		t.Fatalf("事件状态流转应为 queued,dispatching,sent，实际=%s", states)
	}
	if _, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("key-expire-1")); err == nil || !strings.Contains(err.Error(), "请勿重复发送") {
		t.Fatalf("发送完成后同一幂等键仍应被短期拦截：%v", err)
	}
	result, err := svc.CancelQueuedSend(view.ID)
	if err != nil || result.Cancelled {
		t.Fatalf("已发送任务无法撤销：%+v err=%v", result, err)
	}
}

func TestSendQueueConcurrentCancelAndExpiryRace(t *testing.T) {
	svc, _, _, timer, _ := newSendQueueTestService(t, 8)
	dispatcher := &fakeSendQueueDispatcher{}
	svc.sendQueueDispatchFn = dispatcher.dispatch

	const iterations = 60
	for i := 0; i < iterations; i++ {
		input := sampleQueueSendInput("race-key-" + time.Duration(i).String())
		view, err := svc.QueueSendMail(context.Background(), input)
		if err != nil {
			t.Fatalf("第 %d 轮入队失败：%v", i, err)
		}
		entry := timer.lastEntry()
		if entry == nil {
			t.Fatalf("第 %d 轮缺少定时器", i)
		}
		beforeCalls := dispatcher.callCount()
		start := make(chan struct{})
		var cancelWins atomic.Int32
		var wg sync.WaitGroup
		for c := 0; c < 10; c++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				result, cancelErr := svc.CancelQueuedSend(view.ID)
				if cancelErr == nil && result.Cancelled {
					cancelWins.Add(1)
				}
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			timer.fire(entry)
		}()
		close(start)
		wg.Wait()

		delta := dispatcher.callCount() - beforeCalls
		if delta < 0 || delta > 1 {
			t.Fatalf("第 %d 轮发信次数应严格 ∈ {0,1}，实际=%d", i, delta)
		}
		if delta == 1 && cancelWins.Load() != 0 {
			t.Fatalf("第 %d 轮已发出邮件却返回撤销成功，cancelled 次数=%d", i, cancelWins.Load())
		}
		if delta == 0 && cancelWins.Load() != 1 {
			t.Fatalf("第 %d 轮未发出邮件时应有且仅有 1 次撤销成功，实际=%d", i, cancelWins.Load())
		}
		// 确保该轮任务已清理，避免下一轮干扰
		if delta == 1 {
			if pending, _ := svc.ListPendingSends(); len(pending) != 0 {
				t.Fatalf("第 %d 轮发送后队列应清空：%+v", i, pending)
			}
		}
	}
}

func TestSendQueueDuplicateIdempotencyKeyAndTTL(t *testing.T) {
	svc, _, clock, timer, _ := newSendQueueTestService(t, 5)
	dispatcher := &fakeSendQueueDispatcher{}
	svc.sendQueueDispatchFn = dispatcher.dispatch

	view, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("dup-key"))
	if err != nil {
		t.Fatalf("首次入队失败：%v", err)
	}
	if _, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("dup-key")); err == nil || !strings.Contains(err.Error(), "请勿重复发送") {
		t.Fatalf("相同幂等键重复入队应被拦截：%v", err)
	}
	// 即使把时钟推进超过 10 分钟，只要原任务仍在队列中仍不可重复入队
	clock.Advance(11 * time.Minute)
	if _, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("dup-key")); err == nil || !strings.Contains(err.Error(), "请勿重复发送") {
		t.Fatalf("活跃任务不应因 TTL 被重复入队：%v", err)
	}
	if timer.fireLast() != true {
		t.Fatalf("到期应触发发送")
	}
	if dispatcher.callCount() != 1 {
		t.Fatalf("应仅发送 1 次，实际=%d", dispatcher.callCount())
	}
	// 完成后再推进超过 10 分钟，短期幂等键惰性清理后允许重新使用（新请求）
	clock.Advance(11 * time.Minute)
	if _, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("dup-key")); err != nil {
		t.Fatalf("超过 TTL 后新请求应允许入队：%v", err)
	}
	if _, err := svc.CancelQueuedSend(view.ID); err != nil {
		t.Fatalf("清理测试任务失败：%v", err)
	}
}

func TestSendQueueConcurrentDuplicateEnqueueOnlyOneWins(t *testing.T) {
	svc, store, _, _, _ := newSendQueueTestService(t, 8)
	dispatcher := &fakeSendQueueDispatcher{}
	svc.sendQueueDispatchFn = dispatcher.dispatch

	const workers = 12
	start := make(chan struct{})
	var wg sync.WaitGroup
	var success atomic.Int32
	var fail atomic.Int32
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("concurrent-dup")); err != nil {
				fail.Add(1)
				return
			}
			success.Add(1)
		}()
	}
	close(start)
	wg.Wait()
	if success.Load() != 1 {
		t.Fatalf("并发相同幂等键应仅 1 个入队成功，实际成功=%d 失败=%d", success.Load(), fail.Load())
	}
	if fail.Load() != workers-1 {
		t.Fatalf("其余并发请求应全部被拒绝，实际成功=%d 失败=%d", success.Load(), fail.Load())
	}
	pending, _ := svc.ListPendingSends()
	if len(pending) != 1 {
		t.Fatalf("并发去重后队列应只有 1 条：%+v", pending)
	}
	drafts, err := store.ListDrafts()
	if err != nil {
		t.Fatalf("读取草稿失败：%v", err)
	}
	if len(drafts) != 1 {
		t.Fatalf("并发同幂等键不应重复写入草稿，实际草稿数=%d", len(drafts))
	}
}

func TestSendQueueSendQueuedNowAndCancelAfterDispatching(t *testing.T) {
	svc, store, _, timer, capture := newSendQueueTestService(t, 8)
	dispatcher := &fakeSendQueueDispatcher{
		gate:    make(chan struct{}),
		started: make(chan struct{}, 1),
	}
	svc.sendQueueDispatchFn = dispatcher.dispatch

	view, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("key-now-1"))
	if err != nil {
		t.Fatalf("入队失败：%v", err)
	}
	if err := svc.SendQueuedNow(view.ID); err != nil {
		t.Fatalf("立即发送失败：%v", err)
	}
	select {
	case <-dispatcher.started:
	case <-time.After(2 * time.Second):
		t.Fatalf("立即发送未进入派发")
	}
	result, err := svc.CancelQueuedSend(view.ID)
	if err != nil {
		t.Fatalf("派发中取消返回错误：%v", err)
	}
	if result.Cancelled || !strings.Contains(result.Reason, "无法撤销") {
		t.Fatalf("派发中不应允许撤销：%+v", result)
	}
	if err := svc.SendQueuedNow(view.ID); err == nil {
		t.Fatalf("重复立即发送应报错")
	}
	if pending, _ := svc.ListPendingSends(); len(pending) != 1 || pending[0].State != SendQueueStateDispatching {
		t.Fatalf("派发中条目应保持 dispatching 视图：%+v", pending)
	}
	close(dispatcher.gate)
	waitSendQueueCondition(t, 2*time.Second, func() bool {
		pending, _ := svc.ListPendingSends()
		return len(pending) == 0 && dispatcher.callCount() == 1
	})
	if timer.fireLast() {
		t.Fatalf("立即发送后原定时器已被取消，不应再次触发")
	}
	if dispatcher.callCount() != 1 {
		t.Fatalf("立即发送应只执行 1 次，实际=%d", dispatcher.callCount())
	}
	if _, err := store.GetLocalDraft(view.DraftID); err == nil {
		t.Fatalf("发送成功后草稿应清理")
	}
	states := strings.Join(capture.itemStates(), ",")
	if states != "queued,dispatching,sent" {
		t.Fatalf("立即发送事件状态应为 queued,dispatching,sent，实际=%s", states)
	}
	if err := svc.SendQueuedNow("send-missing"); err == nil {
		t.Fatalf("不存在的队列 ID 应报错")
	}
}

func TestSendQueueCancelAllOnQuit(t *testing.T) {
	svc, store, _, timer, capture := newSendQueueTestService(t, 8)
	dispatcher := &fakeSendQueueDispatcher{}
	svc.sendQueueDispatchFn = dispatcher.dispatch

	view1, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("quit-key-1"))
	if err != nil {
		t.Fatalf("入队 1 失败：%v", err)
	}
	view2, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("quit-key-2"))
	if err != nil {
		t.Fatalf("入队 2 失败：%v", err)
	}
	if !svc.HasPendingQueuedSends() {
		t.Fatalf("退出前应检测到 queued 任务")
	}
	if canceled := svc.CancelAllOnQuit(); canceled != 2 {
		t.Fatalf("退出应取消全部 2 个 queued 任务，实际=%d", canceled)
	}
	if svc.HasPendingQueuedSends() {
		t.Fatalf("取消后不应再有 queued 任务")
	}
	if pending, _ := svc.ListPendingSends(); len(pending) != 0 {
		t.Fatalf("退出取消后队列应为空：%+v", pending)
	}
	for i := 0; i < timer.count(); i++ {
		timer.fire(timer.entryAt(i))
	}
	if dispatcher.callCount() != 0 {
		t.Fatalf("退出取消后绝不偷发，实际发信次数=%d", dispatcher.callCount())
	}
	for _, id := range []string{view1.DraftID, view2.DraftID} {
		if _, err := store.GetLocalDraft(id); err != nil {
			t.Fatalf("退出取消必须保留草稿 %s：%v", id, err)
		}
	}
	canceledEvents := 0
	for _, ev := range capture.snapshot() {
		if ev.Item != nil && ev.Item.State == SendQueueStateCanceled {
			canceledEvents++
		}
	}
	if canceledEvents != 2 {
		t.Fatalf("应推送 2 条 canceled 事件，实际=%d", canceledEvents)
	}
}

func TestSendQueueCloseStopsTimersWithoutSending(t *testing.T) {
	store, err := openMailStore(t.TempDir())
	if err != nil {
		t.Fatalf("打开测试数据库失败：%v", err)
	}
	acc := Account{ID: "acc-close", Label: "关闭测试", Email: "alice@example.test", Provider: ProviderExchangeEWS, AuthMode: "basic"}
	if err := store.UpsertAccount(acc); err != nil {
		t.Fatalf("写入账号失败：%v", err)
	}
	timer := &sendQueueTestTimer{}
	clock := &sendQueueTestClock{now: time.Now()}
	dispatcher := &fakeSendQueueDispatcher{}
	svc := &MailService{store: store}
	svc.sendQueueNowFn = clock.Now
	svc.sendQueueTimerFn = timer.after
	svc.sendQueueDispatchFn = dispatcher.dispatch

	input := sampleQueueSendInput("close-key-1")
	input.SendMailInput.AccountID = acc.ID
	if _, err := svc.QueueSendMail(context.Background(), input); err != nil {
		t.Fatalf("入队失败：%v", err)
	}
	if err := svc.Close(); err != nil {
		t.Fatalf("关闭服务失败：%v", err)
	}
	for i := 0; i < timer.count(); i++ {
		timer.fire(timer.entryAt(i))
	}
	if dispatcher.callCount() != 0 {
		t.Fatalf("关闭服务后不得发出未到期邮件，实际=%d", dispatcher.callCount())
	}
}

func TestSendQueueFailureRetainsDraftNoAutoRetryAndAllowsNewRetry(t *testing.T) {
	svc, store, _, timer, capture := newSendQueueTestService(t, 5)
	dispatcher := &fakeSendQueueDispatcher{err: errors.New("SMTP 连接中断，发送结果未知")}
	svc.sendQueueDispatchFn = dispatcher.dispatch

	view, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("fail-key-1"))
	if err != nil {
		t.Fatalf("入队失败：%v", err)
	}
	if !timer.fireLast() {
		t.Fatalf("到期定时器应触发")
	}
	if dispatcher.callCount() != 1 {
		t.Fatalf("发送失败后绝不自动重试，实际发信次数=%d", dispatcher.callCount())
	}
	if _, err := store.GetLocalDraft(view.DraftID); err != nil {
		t.Fatalf("发送失败后必须保留草稿：%v", err)
	}
	if pending, _ := svc.ListPendingSends(); len(pending) != 0 {
		t.Fatalf("失败条目应结束并清理活跃队列：%+v", pending)
	}
	var failedEvent *SendQueueUpdatedPayload
	for _, ev := range capture.snapshot() {
		if ev.Item != nil && ev.Item.State == SendQueueStateFailed {
			copied := ev
			failedEvent = &copied
		}
	}
	if failedEvent == nil || !strings.Contains(failedEvent.Item.Error, "结果未知") {
		t.Fatalf("应推送包含中文错误文案的 failed 事件：%+v", failedEvent)
	}
	if len(failedEvent.Item.Attachments) != 1 || len(failedEvent.Item.InlineAttachments) != 1 {
		t.Fatalf("失败事件应保留附件与内联图元信息便于重开草稿：%+v", failedEvent.Item)
	}
	if _, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("fail-key-1")); err == nil {
		t.Fatalf("失败后同一幂等键应立即重挡，避免网络重试重复投递")
	}
	dispatcher.setErr(nil)
	retryInput := sampleQueueSendInput("fail-key-2")
	retryInput.SendMailInput.DraftID = view.DraftID
	if _, err := svc.QueueSendMail(context.Background(), retryInput); err != nil {
		t.Fatalf("用户显式重试应允许新幂等键入队：%v", err)
	}
	if !timer.fireLast() {
		t.Fatalf("重试到期应触发")
	}
	if dispatcher.callCount() != 2 {
		t.Fatalf("显式重试后应再发 1 次，总计=%d", dispatcher.callCount())
	}
	if _, err := store.GetLocalDraft(view.DraftID); err == nil {
		t.Fatalf("重试成功后应清理草稿")
	}
}

func TestSendQueueExpiryRevalidatesAccountAndAttachments(t *testing.T) {
	t.Run("账号在缓冲期内被暂停", func(t *testing.T) {
		svc, store, _, timer, capture := newSendQueueTestService(t, 5)
		view, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("paused-key"))
		if err != nil {
			t.Fatalf("入队失败：%v", err)
		}
		acc, _ := store.GetAccount("acc-queue")
		acc.Paused = true
		if err := store.UpsertAccount(acc); err != nil {
			t.Fatalf("更新账号失败：%v", err)
		}
		if !timer.fireLast() {
			t.Fatalf("到期应触发派发")
		}
		assertLastFailedEventContains(t, capture, "暂停")
		if _, err := store.GetLocalDraft(view.DraftID); err != nil {
			t.Fatalf("失败后应保留草稿：%v", err)
		}
	})
	t.Run("账号在缓冲期内开启只读保护", func(t *testing.T) {
		svc, store, _, timer, capture := newSendQueueTestService(t, 5)
		view, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("readonly-key"))
		if err != nil {
			t.Fatalf("入队失败：%v", err)
		}
		acc, _ := store.GetAccount("acc-queue")
		acc.ReadOnlyMode = true
		if err := store.UpsertAccount(acc); err != nil {
			t.Fatalf("更新账号失败：%v", err)
		}
		if !timer.fireLast() {
			t.Fatalf("到期应触发派发")
		}
		assertLastFailedEventContains(t, capture, "只读保护")
		if _, err := store.GetLocalDraft(view.DraftID); err != nil {
			t.Fatalf("失败后应保留草稿：%v", err)
		}
	})
	t.Run("本地附件在缓冲期内被移动或删除", func(t *testing.T) {
		svc, store, _, timer, capture := newSendQueueTestService(t, 5)
		input := sampleQueueSendInput("missing-att-key")
		missing := filepath.Join(t.TempDir(), "已经被移动的附件.pdf")
		input.SendMailInput.AttachmentPaths = []string{missing}
		input.Attachments = nil
		input.SendMailInput.InlineAttachments = nil
		input.InlineAttachments = nil
		view, err := svc.QueueSendMail(context.Background(), input)
		if err != nil {
			t.Fatalf("入队失败：%v", err)
		}
		if !timer.fireLast() {
			t.Fatalf("到期应触发派发")
		}
		assertLastFailedEventContains(t, capture, "读取附件失败")
		if _, err := store.GetLocalDraft(view.DraftID); err != nil {
			t.Fatalf("失败后应保留草稿：%v", err)
		}
	})
}

func assertLastFailedEventContains(t *testing.T, capture *sendQueueEventCapture, want string) {
	t.Helper()
	var last *PendingSendView
	for _, ev := range capture.snapshot() {
		if ev.Item != nil {
			copied := *ev.Item
			last = &copied
		}
	}
	if last == nil || last.State != SendQueueStateFailed {
		t.Fatalf("应收到 failed 状态事件，实际=%+v", last)
	}
	if !strings.Contains(last.Error, want) {
		t.Fatalf("失败文案应包含 %q，实际=%q", want, last.Error)
	}
}

func TestSendQueueReplyAndForwardDraftMetadata(t *testing.T) {
	svc, store, _, _, _ := newSendQueueTestService(t, 8)
	msg := seedSendQueueTestMessage(t, store, "msg-reply-1", "项目排期确认", "bob@example.test")

	replyView, err := svc.QueueSendMail(context.Background(), EnqueueSendInput{
		IdempotencyKey: "reply-key-1",
		ReplyMailInput: &ReplyMailInput{
			AccountID: "acc-queue",
			MessageID: msg.ID,
			ReplyAll:  true,
			Body:      "收到，稍后确认",
		},
		DraftBody: sendQueueStringPtr("收到，稍后确认"),
	})
	if err != nil {
		t.Fatalf("回复入队失败：%v", err)
	}
	if replyView.Kind != sendQueueKindReplyAll || !replyView.ReplyAll || replyView.Subject != "Re: 项目排期确认" {
		t.Fatalf("回复队列元数据不符合预期：%+v", replyView)
	}
	if len(replyView.ToSummary) != 1 || replyView.ToSummary[0] != "bob@example.test" {
		t.Fatalf("回复收件人摘要应回退原邮件发件人：%+v", replyView.ToSummary)
	}
	draft, err := store.GetLocalDraft(replyView.DraftID)
	if err != nil {
		t.Fatalf("回复草稿应落库：%v", err)
	}
	if draft.ReplyToMessageID != msg.ID || draft.Subject != "Re: 项目排期确认" {
		t.Fatalf("回复草稿字段不符合预期：%+v", draft)
	}
	result, err := svc.CancelQueuedSend(replyView.ID)
	if err != nil || !result.Cancelled || result.Snapshot == nil {
		t.Fatalf("取消回复队列失败：%+v err=%v", result, err)
	}
	if result.Snapshot.MessageID != msg.ID || result.Snapshot.Subject != "Re: 项目排期确认" || !result.Snapshot.ReplyAll {
		t.Fatalf("回复取消快照不符合预期：%+v", result.Snapshot)
	}

	forwardView, err := svc.QueueSendMail(context.Background(), EnqueueSendInput{
		IdempotencyKey: "forward-key-1",
		ForwardMailInput: &ForwardMailInput{
			AccountID: "acc-queue",
			MessageID: msg.ID,
			To:        []string{"carol@example.test"},
			Body:      "请参考转发内容",
		},
		DraftBody: sendQueueStringPtr("请参考转发内容"),
	})
	if err != nil {
		t.Fatalf("转发出队失败：%v", err)
	}
	if forwardView.Kind != sendQueueKindForward || forwardView.Subject != "Fwd: 项目排期确认" {
		t.Fatalf("转发队列元数据不符合预期：%+v", forwardView)
	}
	fwdDraft, err := store.GetLocalDraft(forwardView.DraftID)
	if err != nil {
		t.Fatalf("转发草稿应落库：%v", err)
	}
	if fwdDraft.ReplyToMessageID != msg.ID || fwdDraft.To != "carol@example.test" {
		t.Fatalf("转发草稿字段不符合预期：%+v", fwdDraft)
	}
}

func TestSendQueueValidationAndSettingsDelay(t *testing.T) {
	svc, store, _, timer, _ := newSendQueueTestService(t, -1)
	// 未写入设置时默认 8 秒
	view, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("settings-key-1"))
	if err != nil {
		t.Fatalf("默认设置入队失败：%v", err)
	}
	if view.SendAtMs-view.CreatedAtMs != 8000 {
		t.Fatalf("默认缓冲应为 8 秒，实际=%d", view.SendAtMs-view.CreatedAtMs)
	}
	if _, err := svc.CancelQueuedSend(view.ID); err != nil {
		t.Fatalf("取消失败：%v", err)
	}

	if _, err := svc.QueueSendMail(context.Background(), EnqueueSendInput{IdempotencyKey: "no-payload"}); err == nil {
		t.Fatalf("缺少载荷应报错")
	}
	if _, err := svc.QueueSendMail(context.Background(), EnqueueSendInput{
		SendMailInput: &SendMailInput{AccountID: "acc-queue", To: []string{"bob@example.test"}, Subject: "x", Body: "y"},
	}); err == nil {
		t.Fatalf("缺少幂等键应报错")
	}
	if _, err := svc.QueueSendMail(context.Background(), EnqueueSendInput{
		IdempotencyKey: "bad-payload",
		Kind:           sendQueueKindReply,
		SendMailInput:  &SendMailInput{AccountID: "acc-queue", To: []string{"bob@example.test"}},
	}); err == nil {
		t.Fatalf("载荷与类型不匹配应报错")
	}
	if _, err := store.SaveSendSettings(SendSettings{
		UndoSendSeconds:        7,
		WarnMissingAttachment:  true,
		WarnExternalRecipients: true,
	}); err != nil {
		t.Fatalf("保存非法设置失败：%v", err)
	}
	if got := store.GetSendSettings().UndoSendSeconds; got != 8 {
		t.Fatalf("非法缓冲时长应回落 8 秒，实际=%d", got)
	}
	if _, err := store.SaveSendSettings(SendSettings{
		UndoSendSeconds:        5,
		WarnMissingAttachment:  true,
		WarnExternalRecipients: true,
	}); err != nil {
		t.Fatalf("保存 5 秒设置失败：%v", err)
	}
	view5, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("settings-key-5"))
	if err != nil {
		t.Fatalf("5 秒设置入队失败：%v", err)
	}
	if view5.SendAtMs-view5.CreatedAtMs != 5000 {
		t.Fatalf("配置 5 秒后缓冲应为 5 秒，实际=%d", view5.SendAtMs-view5.CreatedAtMs)
	}
	if _, err := svc.CancelQueuedSend(view5.ID); err != nil {
		t.Fatalf("取消失败：%v", err)
	}
	if _, err := store.SaveSendSettings(SendSettings{UndoSendSeconds: 0, WarnMissingAttachment: true, WarnExternalRecipients: true}); err != nil {
		t.Fatalf("保存关闭延迟设置失败：%v", err)
	}
	view0, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("settings-key-0"))
	if err != nil {
		t.Fatalf("0 秒设置入队失败：%v", err)
	}
	if view0.SendAtMs != view0.CreatedAtMs {
		t.Fatalf("关闭延迟时 sendAtMs 应等于 createdAtMs：%+v", view0)
	}
	if _, err := svc.CancelQueuedSend(view0.ID); err != nil {
		t.Fatalf("取消失败：%v", err)
	}
	if timer.count() == 0 {
		t.Fatalf("入队应创建定时器")
	}

	// 暂停/只读账号入队时直接拒绝
	acc, _ := store.GetAccount("acc-queue")
	acc.Paused = true
	_ = store.UpsertAccount(acc)
	if _, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("paused-enqueue")); err == nil || !strings.Contains(err.Error(), "暂停") {
		t.Fatalf("暂停账号入队应被拒绝：%v", err)
	}
	acc.Paused = false
	acc.ReadOnlyMode = true
	_ = store.UpsertAccount(acc)
	if _, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("readonly-enqueue")); err == nil || !strings.Contains(err.Error(), "只读保护") {
		t.Fatalf("只读账号入队应被拒绝：%v", err)
	}
	// 校验失败释放幂等键占位后，用户修正账号状态可用同一幂等键重试成功
	acc.ReadOnlyMode = false
	_ = store.UpsertAccount(acc)
	retried, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("readonly-enqueue"))
	if err != nil {
		t.Fatalf("确定性拒绝后释放占位应允许同键重试：%v", err)
	}
	if _, err := svc.CancelQueuedSend(retried.ID); err != nil {
		t.Fatalf("清理重试任务失败：%v", err)
	}
}

func TestSendQueueExplicitEmptyDraftBodyWithRichSignature(t *testing.T) {
	svc, store, _, _, _ := newSendQueueTestService(t, 5)
	input := sampleQueueSendInput("empty-body-key")
	finalBody := "\n\n--\n示例用户\n示例公司"
	input.SendMailInput.Body = finalBody
	input.SendMailInput.BodyHTML = "<p>示例公司</p>"
	input.DraftBody = sendQueueStringPtr("")
	view, err := svc.QueueSendMail(context.Background(), input)
	if err != nil {
		t.Fatalf("入队失败：%v", err)
	}
	stored, err := store.GetLocalDraft(view.DraftID)
	if err != nil {
		t.Fatalf("应保存草稿：%v", err)
	}
	if stored.Body != "" {
		t.Fatalf("显式空 DraftBody 应保持空正文，不得回落带签名的最终正文，实际=%q", stored.Body)
	}
	result, err := svc.CancelQueuedSend(view.ID)
	if err != nil || !result.Cancelled || result.Draft == nil {
		t.Fatalf("取消应返回草稿：%+v err=%v", result, err)
	}
	if result.Draft.Body != "" {
		t.Fatalf("撤销恢复草稿正文应为空，实际=%q", result.Draft.Body)
	}
	if result.Snapshot == nil || result.Snapshot.Body != finalBody {
		t.Fatalf("取消快照仍应保留实际发信正文供参考：%+v", result.Snapshot)
	}
}

func TestSendQueuependingSendQueueCountsIncludeDispatching(t *testing.T) {
	svc, _, _, _, _ := newSendQueueTestService(t, 8)
	dispatcher := &fakeSendQueueDispatcher{
		gate:    make(chan struct{}),
		started: make(chan struct{}, 1),
	}
	svc.sendQueueDispatchFn = dispatcher.dispatch
	view, err := svc.QueueSendMail(context.Background(), sampleQueueSendInput("counts-key-1"))
	if err != nil {
		t.Fatalf("入队失败：%v", err)
	}
	if queued, dispatching := svc.pendingSendQueueCounts(); queued != 1 || dispatching != 0 {
		t.Fatalf("入队后计数应为 queued=1 dispatching=0，实际=%d/%d", queued, dispatching)
	}
	if err := svc.SendQueuedNow(view.ID); err != nil {
		t.Fatalf("立即发送失败：%v", err)
	}
	select {
	case <-dispatcher.started:
	case <-time.After(2 * time.Second):
		t.Fatalf("等待派发启动超时")
	}
	if queued, dispatching := svc.pendingSendQueueCounts(); queued != 0 || dispatching != 1 {
		t.Fatalf("派发中计数应为 queued=0 dispatching=1，实际=%d/%d", queued, dispatching)
	}
	if svc.HasPendingQueuedSends() {
		t.Fatalf("dispatching 状态不应被误判为仍可撤销的 queued")
	}
	if canceled := svc.CancelAllOnQuit(); canceled != 0 {
		t.Fatalf("CancelAllOnQuit 只取消 queued，不应计入 dispatching，实际=%d", canceled)
	}
	close(dispatcher.gate)
	waitSendQueueCondition(t, 2*time.Second, func() bool {
		queued, dispatching := svc.pendingSendQueueCounts()
		return queued == 0 && dispatching == 0 && dispatcher.callCount() == 1
	})
}

func waitSendQueueCondition(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("等待发送队列条件超时")
}
