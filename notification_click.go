package main

import (
	"strings"
	"sync"

	"github.com/egoist/mygo"
)

const notificationIDPrefix = "mail-new-"

// notificationIDPrefixes 列出所有可点击直达原邮件的系统通知前缀（新邮件 / 稍后到期）。
var notificationIDPrefixes = []string{"mail-new-", snoozeNotificationPrefix}

// NotificationClick 点击「新邮件」或稍后到期系统通知时，将目标邮件 ID 推送给主窗口前端。
var NotificationClick = mygo.NewEvent[string]("mail:notification-click")

// parseNotificationClickMessageID 从通知 ID 中解析目标邮件 ID；非可点击通知返回 false。
func parseNotificationClickMessageID(id string) (string, bool) {
	trimmed := strings.TrimSpace(id)
	for _, prefix := range notificationIDPrefixes {
		if !strings.HasPrefix(trimmed, prefix) {
			continue
		}
		messageID := strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
		if messageID == "" {
			return "", false
		}
		return messageID, true
	}
	return "", false
}

// notificationClickBridge 协调通知点击与前端就绪状态：
// 主窗口前端挂载并订阅事件前（包括点击通知启动应用）先暂存目标邮件 ID，等前端就绪后再取走。
type notificationClickBridge struct {
	mu      sync.Mutex
	ready   bool
	pending string
}

// record 记录一次点击；前端已就绪时返回 true，由调用方立即通过事件推送。
func (b *notificationClickBridge) record(messageID string) bool {
	messageID = strings.TrimSpace(messageID)
	if messageID == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ready {
		return true
	}
	b.pending = messageID
	return false
}

// markReady 标记前端已订阅事件，并返回此前暂存的待打开邮件 ID。
func (b *notificationClickBridge) markReady() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ready = true
	pending := b.pending
	b.pending = ""
	return pending
}
