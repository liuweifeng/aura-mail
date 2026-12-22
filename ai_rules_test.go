package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type ruleFixture struct {
	svc   *MailService
	store *MailStore
	acc   Account
	inbox Folder
}

func newRuleFixture(t *testing.T) *ruleFixture {
	t.Helper()
	store, err := openMailStore(t.TempDir())
	if err != nil {
		t.Fatalf("打开测试数据库失败：%v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	acc := Account{
		ID: "acc-rules", Label: "公司", Email: "me@example.com", DisplayName: "我",
		Provider: ProviderExchangeEWS, Endpoint: "https://mail.example.com/EWS/Exchange.asmx", AuthMode: "basic",
	}
	if err := store.UpsertAccount(acc); err != nil {
		t.Fatalf("写入账号失败：%v", err)
	}
	inbox := Folder{ID: folderLocalID(acc.ID, "inbox"), AccountID: acc.ID, RemoteID: "inbox", DisplayName: "收件箱", FolderType: "inbox"}
	if err := store.UpsertFolders([]Folder{inbox}); err != nil {
		t.Fatalf("写入文件夹失败：%v", err)
	}
	svc := &MailService{store: store, creds: newCredentialStoreWithBackend(newMemorySecretBackend())}
	return &ruleFixture{svc: svc, store: store, acc: acc, inbox: inbox}
}

func (f *ruleFixture) addInboxMessage(t *testing.T, id, sender, subject string) MessageSummary {
	t.Helper()
	msg := MessageSummary{
		ID: id, AccountID: f.acc.ID, FolderID: f.inbox.ID, RemoteID: id,
		Subject: subject, SenderName: "发件人", SenderEmail: sender,
		To:         []EmailAddress{{Name: "我", Email: f.acc.Email}},
		ReceivedAt: time.Now().Add(-time.Duration(len(id)) * time.Second).UnixMilli(),
	}
	if err := f.store.UpsertMessageSummaries([]MessageSummary{msg}); err != nil {
		t.Fatalf("写入邮件 %s 失败：%v", id, err)
	}
	return msg
}

func (f *ruleFixture) saveRule(t *testing.T, input SaveClassificationRuleInput) SaveRuleResult {
	t.Helper()
	res, err := f.store.SaveClassificationRuleRecord(input)
	if err != nil {
		t.Fatalf("保存规则失败：%v", err)
	}
	return res
}

func mustRuleMeta(t *testing.T, store *MailStore, messageID string) MessageAIMeta {
	t.Helper()
	meta, ok, err := store.GetMessageAIMeta(messageID)
	if err != nil || !ok {
		t.Fatalf("读取邮件 %s 元数据失败：ok=%v err=%v", messageID, ok, err)
	}
	return meta
}

func TestClassificationRulePriorityOrderAndDomainSafety(t *testing.T) {
	if !domainMatchesRule("mail.company.example", "company.example") {
		t.Fatal("子域名应命中父域名规则")
	}
	if !domainMatchesRule("company.example", "company.example") {
		t.Fatal("相同域名应命中域名规则")
	}
	if domainMatchesRule("evilcompany.example", "company.example") {
		t.Fatal("伪造后缀 evilcompany.example 绝不能命中 company.example")
	}
	if domainMatchesRule("notcompany.example", "company.example") {
		t.Fatal("notcompany.example 绝不能命中 company.example")
	}
	if got := cleanSenderEmail("  Boss <Boss@Partner.Example> "); got != "boss@partner.example" {
		t.Fatalf("发件人邮箱应清洗为小写真实地址，实际 %q", got)
	}
	if cleanSenderEmail("不是邮箱") != "" || cleanSenderEmail("a@b@c.example") != "" {
		t.Fatal("非法发件人邮箱应被拒绝")
	}
	if domain, err := normalizeRuleDomain("  @.Partner.Example. "); err != nil || domain != "partner.example" {
		t.Fatalf("域名规范化不符合预期：domain=%q err=%v", domain, err)
	}
	for _, bad := range []string{"", "a b.example", "a@b.example", "bad/domain", "-bad.example", "bad-.example"} {
		if _, err := normalizeRuleDomain(bad); err == nil {
			t.Fatalf("非法域名 %q 应被拒绝", bad)
		}
	}

	fx := newRuleFixture(t)
	msg := fx.addInboxMessage(t, "m-prio", "boss@partner.example", "请拍板预算")

	// ① 全局域名 → ② 账号域名
	globalDomain := fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: "", MatchType: ClassificationMatchSenderDomain, MatchValue: "partner.example",
		ActionCategory: ClassificationActionSystem,
	})
	if meta := mustRuleMeta(t, fx.store, msg.ID); meta.MatchedRuleID != globalDomain.Rule.ID || meta.DecisionSource != DecisionSourceRuleDomain {
		t.Fatalf("全局域名规则应生效：%+v", meta)
	}
	accountDomain := fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: fx.acc.ID, MatchType: ClassificationMatchSenderDomain, MatchValue: "partner.example",
		ActionCategory: ClassificationActionCC,
	})
	if meta := mustRuleMeta(t, fx.store, msg.ID); meta.MatchedRuleID != accountDomain.Rule.ID {
		t.Fatalf("账号级域名规则应优先于全局域名：%+v", meta)
	}

	// ③ 全局发件人 → ④ 账号发件人
	globalSender := fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: "", MatchType: ClassificationMatchSenderEmail, MatchValue: "boss@partner.example",
		ActionCategory: ClassificationActionCC,
	})
	if meta := mustRuleMeta(t, fx.store, msg.ID); meta.MatchedRuleID != globalSender.Rule.ID || meta.DecisionSource != DecisionSourceRuleSender {
		t.Fatalf("全局发件人规则应优先于账号域名：%+v", meta)
	}
	accountSender := fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: fx.acc.ID, MatchType: ClassificationMatchSenderEmail, MatchValue: "boss@partner.example",
		ActionCategory: ClassificationActionAction,
	})
	if meta := mustRuleMeta(t, fx.store, msg.ID); meta.MatchedRuleID != accountSender.Rule.ID {
		t.Fatalf("账号级发件人规则应优先于全局发件人：%+v", meta)
	}

	// ⑤ 单封纠偏优先级最高
	override := fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: fx.acc.ID, MatchType: ClassificationMatchMessageOverride, MatchValue: msg.ID,
		ActionCategory: ClassificationActionSystem,
	})
	meta := mustRuleMeta(t, fx.store, msg.ID)
	if meta.MatchedRuleID != override.Rule.ID || meta.DecisionSource != DecisionSourceRuleOverride ||
		meta.Category != "system" || meta.IntentLabel != "已折叠通知" || meta.Priority != "low" {
		t.Fatalf("单封纠偏应压过所有发件人/域名规则：%+v", meta)
	}

	// 伪造后缀域名不命中
	spoof := fx.addInboxMessage(t, "m-spoof", "attacker@evilcompany.example", "伪造域名")
	fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: "", MatchType: ClassificationMatchSenderDomain, MatchValue: "company.example",
		ActionCategory: ClassificationActionAction,
	})
	if meta, ok, _ := fx.store.GetMessageAIMeta(spoof.ID); ok && meta.MatchedRuleID != "" {
		t.Fatalf("evilcompany.example 不应命中 company.example 规则：%+v", meta)
	}
	sub := fx.addInboxMessage(t, "m-sub", "alice@mail.company.example", "子域名")
	fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: "", MatchType: ClassificationMatchSenderDomain, MatchValue: "company.example",
		ActionCategory: ClassificationActionAction,
	})
	if meta := mustRuleMeta(t, fx.store, sub.ID); meta.DecisionSource != DecisionSourceRuleDomain {
		t.Fatalf("mail.company.example 应命中 company.example 域规则：%+v", meta)
	}
}

func TestSaveRuleImmediateApplyConflictOverwriteAndUndo(t *testing.T) {
	fx := newRuleFixture(t)
	boss := fx.addInboxMessage(t, "m-boss", "boss@partner.example", "紧急：合同审批")
	other := fx.addInboxMessage(t, "m-other", "peer@other.example", "普通通知")

	vipRes := fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: fx.acc.ID, MatchType: ClassificationMatchSenderEmail, MatchValue: "boss@partner.example",
		ActionCategory: ClassificationActionAction, IsVIP: true,
	})
	if vipRes.AffectedCount != 1 || vipRes.PreviousRule != nil || len(vipRes.PreviousMetas) != 1 {
		t.Fatalf("VIP 规则应即时影响 1 封邮件：%+v", vipRes)
	}
	meta := mustRuleMeta(t, fx.store, boss.ID)
	if meta.Category != "action" || meta.IntentLabel != "VIP 必看" || meta.Priority != "high" ||
		meta.DecisionSource != DecisionSourceRuleVIP || meta.MatchedRuleID != vipRes.Rule.ID {
		t.Fatalf("VIP 规则写入字段不符合方案：%+v", meta)
	}
	if !strings.Contains(meta.Reason, "本地规则 · VIP 必看（发件人 boss@partner.example）") {
		t.Fatalf("VIP 原因说明应透明可读：%q", meta.Reason)
	}
	if _, ok, _ := fx.store.GetMessageAIMeta(other.ID); ok {
		t.Fatal("无关发件人不应被 VIP 规则影响")
	}
	brief, err := fx.svc.GetTodayBriefing(context.Background(), fx.acc.ID)
	if err != nil {
		t.Fatalf("获取今日聚焦失败：%v", err)
	}
	foundAction := false
	for _, m := range brief.ActionMessages {
		if m.ID == boss.ID {
			foundAction = true
		}
	}
	if !foundAction {
		t.Fatalf("设为 VIP 后应 0ms 进入今日聚焦待你行动：%+v", brief.ActionMessages)
	}
	// is:vip 已接入新规则语义：命中 rule_vip 的邮件可被搜索与召回。
	vipSearch, err := fx.store.SearchLocalStructured(fx.acc.ID, "is:vip", 10)
	if err != nil || len(vipSearch.Matches) != 1 || vipSearch.Matches[0].ID != boss.ID || len(vipSearch.Warnings) != 0 {
		t.Fatalf("is:vip 应命中本机 VIP 规则邮件且无占位警示：matches=%+v warnings=%+v err=%v", vipSearch.Matches, vipSearch.Warnings, err)
	}
	vipRetrieval, err := fx.store.RetrieveLocalMailCandidates(fx.acc.ID, "is:vip", 10)
	if err != nil || len(vipRetrieval.Candidates) != 1 || vipRetrieval.Candidates[0].Message.ID != boss.ID {
		t.Fatalf("本地召回 is:vip 应命中 VIP 邮件：%+v err=%v", vipRetrieval, err)
	}

	// 同一发件人改设「始终折叠为通知」：同键覆盖旧 VIP，previousRule 保留快照
	foldRes := fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: fx.acc.ID, MatchType: ClassificationMatchSenderEmail, MatchValue: "boss@partner.example",
		ActionCategory: ClassificationActionSystem, IsVIP: false,
	})
	if foldRes.PreviousRule == nil || !foldRes.PreviousRule.IsVIP || foldRes.PreviousRule.ID != vipRes.Rule.ID {
		t.Fatalf("覆盖 VIP 为折叠时应返回 previousRule 快照：%+v", foldRes.PreviousRule)
	}
	if len(foldRes.PreviousMetas) != 1 || foldRes.PreviousMetas[0].DecisionSource != DecisionSourceRuleVIP {
		t.Fatalf("应返回被覆盖前的 VIP 元数据快照：%+v", foldRes.PreviousMetas)
	}
	foldedMeta := mustRuleMeta(t, fx.store, boss.ID)
	if foldedMeta.Category != "system" || foldedMeta.IntentLabel != "已折叠通知" || foldedMeta.Priority != "low" ||
		foldedMeta.MatchedRuleID != foldRes.Rule.ID {
		t.Fatalf("始终折叠规则字段不符合方案：%+v", foldedMeta)
	}
	rules, err := fx.svc.ListClassificationRules(fx.acc.ID)
	if err != nil || len(rules) != 1 {
		t.Fatalf("同发件人同作用域只能存在 1 条规则：len=%d err=%v rules=%+v", len(rules), err, rules)
	}
	// 不归档、不标已读、不删除
	bossAfter, err := fx.store.GetMessageSummary(boss.ID)
	if err != nil || bossAfter.LocalArchived || bossAfter.IsRead {
		t.Fatalf("始终折叠不得归档/标已读/删除：%+v err=%v", bossAfter, err)
	}
	brief, _ = fx.svc.GetTodayBriefing(context.Background(), fx.acc.ID)
	for _, m := range brief.ActionMessages {
		if m.ID == boss.ID {
			t.Fatalf("折叠通知不应继续留在待你行动：%+v", brief.ActionMessages)
		}
	}
	foundFoldGroup := false
	for _, g := range brief.NoiseGroups {
		if g.BadgeType == "system" {
			for _, id := range g.MessageIDs {
				if id == boss.ID {
					foundFoldGroup = true
				}
			}
		}
	}
	if !foundFoldGroup {
		t.Fatalf("始终折叠后应进入系统通知折叠组：%+v", brief.NoiseGroups)
	}
	vipSearch, err = fx.store.SearchLocalStructured(fx.acc.ID, "is:vip", 10)
	if err != nil || len(vipSearch.Matches) != 0 {
		t.Fatalf("VIP 被覆盖为折叠后 is:vip 不应再命中：%+v err=%v", vipSearch.Matches, err)
	}

	// 撤销（前端契约）：删除新规则并还原 previousMetas，再恢复 previousRule
	if err := fx.svc.DeleteClassificationRule(foldRes.Rule.ID, foldRes.PreviousMetas); err != nil {
		t.Fatalf("撤销删除失败：%v", err)
	}
	restored := mustRuleMeta(t, fx.store, boss.ID)
	if restored.DecisionSource != DecisionSourceRuleVIP || restored.Category != "action" {
		t.Fatalf("撤销应还原 previousMetas：%+v", restored)
	}
	prev := foldRes.PreviousRule
	if _, err := fx.svc.SaveClassificationRule(SaveClassificationRuleInput{
		ID: prev.ID, AccountID: prev.AccountID, MatchType: prev.MatchType, MatchValue: prev.MatchValue,
		ActionCategory: prev.ActionCategory, IsVIP: prev.IsVIP, PriorityOverride: prev.PriorityOverride,
		Enabled: &prev.Enabled, Note: prev.Note,
	}); err != nil {
		t.Fatalf("撤销恢复旧规则失败：%v", err)
	}
	if restored := mustRuleMeta(t, fx.store, boss.ID); restored.DecisionSource != DecisionSourceRuleVIP || restored.MatchedRuleID != vipRes.Rule.ID {
		t.Fatalf("撤销恢复旧规则后应回到 VIP 状态：%+v", restored)
	}
}

func TestSystemTodoCorrectionToSystemNotificationAndDeleteClearsDecision(t *testing.T) {
	fx := newRuleFixture(t)
	msg := fx.addInboxMessage(t, "m-sys-todo", "oa@company.example", "请假单审批")
	now := time.Now().UnixMilli()
	if err := fx.store.UpsertMessageAIMeta(MessageAIMeta{
		MessageID: msg.ID, Category: "action", IntentLabel: "系统待办", Priority: "low",
		Confidence: 90, Reason: "AI 识别为外部系统待办", DecisionModel: "jev", DecidedAt: now,
		DecisionSource: DecisionSourceAI, OneLineAsk: "需要审批请假单",
		SummaryPoints: []string{"张三请假 1 天"}, SummarizedAt: now, SummaryModel: "deepseek-chat",
		SensitiveHR: true,
	}); err != nil {
		t.Fatalf("写入初始元数据失败：%v", err)
	}
	todos, err := fx.store.ListUnarchivedSystemTodos(fx.acc.ID, 60)
	if err != nil || len(todos) != 1 || todos[0].ID != msg.ID {
		t.Fatalf("纠偏前系统待办应被召回：todos=%+v err=%v", todos, err)
	}

	res := fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: fx.acc.ID, MatchType: ClassificationMatchMessageOverride, MatchValue: msg.ID,
		ActionCategory: ClassificationActionSystem,
	})
	meta := mustRuleMeta(t, fx.store, msg.ID)
	if meta.Category != "system" || meta.IntentLabel != "已折叠通知" || meta.DecisionSource != DecisionSourceRuleOverride {
		t.Fatalf("纠偏为系统通知后字段不符合预期：%+v", meta)
	}
	if !meta.SensitiveHR {
		t.Fatal("规则纠偏绝不能改变既有 sensitive_hr 标记")
	}
	if meta.OneLineAsk != "需要审批请假单" || len(meta.SummaryPoints) != 1 || meta.SummarizedAt != now {
		t.Fatalf("规则纠偏必须保留单封摘要字段：%+v", meta)
	}
	todos, err = fx.store.ListUnarchivedSystemTodos(fx.acc.ID, 60)
	if err != nil || len(todos) != 0 {
		t.Fatalf("纠偏为系统通知后不应再被 ListUnarchivedSystemTodos 召回：%+v err=%v", todos, err)
	}

	// 删除长期规则：清理判定字段但保留摘要字段
	if err := fx.svc.DeleteClassificationRule(res.Rule.ID, nil); err != nil {
		t.Fatalf("删除规则失败：%v", err)
	}
	cleared := mustRuleMeta(t, fx.store, msg.ID)
	if cleared.DecisionSource != "" || cleared.MatchedRuleID != "" || cleared.DecidedAt != 0 ||
		cleared.Category != "" || cleared.IntentLabel != "" || cleared.Reason != "" {
		t.Fatalf("删除规则应清理 decision_source/matched_rule_id/decided_at 等判定字段：%+v", cleared)
	}
	if cleared.OneLineAsk != "需要审批请假单" || len(cleared.SummaryPoints) != 1 ||
		cleared.SummarizedAt != now || !cleared.SensitiveHR {
		t.Fatalf("删除规则必须保留单封摘要与敏感标记：%+v", cleared)
	}
}

func TestUpsertMessageAIMetaProtectionAgainstAIAndBuiltinOverwrite(t *testing.T) {
	fx := newRuleFixture(t)
	msg := fx.addInboxMessage(t, "m-protect", "boss@partner.example", "需要你确认")
	res := fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: fx.acc.ID, MatchType: ClassificationMatchSenderEmail, MatchValue: "boss@partner.example",
		ActionCategory: ClassificationActionAction, IsVIP: true,
	})
	ruleMeta := mustRuleMeta(t, fx.store, msg.ID)

	now := time.Now().UnixMilli() + 1000
	if err := fx.store.UpsertMessageAIMeta(MessageAIMeta{
		MessageID: msg.ID, Category: "cc", IntentLabel: "仅知悉", Priority: "low",
		Confidence: 70, Reason: "AI 重算结果", DecisionModel: "jev", DecidedAt: now,
		DecisionSource: DecisionSourceAI, OneLineAsk: "摘要更新", SummaryPoints: []string{"要点"},
		SummarizedAt: now, SummaryModel: "deepseek-chat", SensitiveHR: true,
	}); err != nil {
		t.Fatalf("写入 AI 元数据失败：%v", err)
	}
	meta := mustRuleMeta(t, fx.store, msg.ID)
	if meta.Category != "action" || meta.IntentLabel != "VIP 必看" || meta.Priority != "high" ||
		meta.Reason != ruleMeta.Reason || meta.DecisionSource != DecisionSourceRuleVIP ||
		meta.MatchedRuleID != res.Rule.ID || meta.DecidedAt != ruleMeta.DecidedAt {
		t.Fatalf("AI 写入不得覆盖 rule_* 分类字段：%+v", meta)
	}
	if meta.OneLineAsk != "摘要更新" || len(meta.SummaryPoints) != 1 || meta.SummarizedAt != now {
		t.Fatalf("AI 写入仍应更新摘要字段：%+v", meta)
	}
	if !meta.SensitiveHR {
		t.Fatal("AI 识别出的 sensitive_hr 仍应持久化")
	}

	// builtin_rule 同样不得覆盖 rule_*
	if err := fx.store.UpsertMessageAIMeta(MessageAIMeta{
		MessageID: msg.ID, Category: "fyi_sent", IntentLabel: "已发出", Priority: "low",
		DecisionModel: "rule", DecidedAt: now + 1, DecisionSource: DecisionSourceBuiltinRule,
	}); err != nil {
		t.Fatalf("写入内置规则元数据失败：%v", err)
	}
	meta = mustRuleMeta(t, fx.store, msg.ID)
	if meta.Category != "action" || meta.DecisionSource != DecisionSourceRuleVIP {
		t.Fatalf("builtin_rule 不得覆盖 rule_*：%+v", meta)
	}

	// 规则写入本身绝不改变已有 sensitive_hr
	other := fx.addInboxMessage(t, "m-sensitive", "hr@partner.example", "薪资调整")
	if err := fx.store.UpsertMessageAIMeta(MessageAIMeta{
		MessageID: other.ID, Category: "cc", IntentLabel: "仅知悉", Priority: "low",
		DecidedAt: now, DecisionSource: DecisionSourceAI, SensitiveHR: true,
	}); err != nil {
		t.Fatalf("写入敏感元数据失败：%v", err)
	}
	fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: fx.acc.ID, MatchType: ClassificationMatchSenderEmail, MatchValue: "hr@partner.example",
		ActionCategory: ClassificationActionAction, IsVIP: true,
	})
	sensitiveMeta := mustRuleMeta(t, fx.store, other.ID)
	if !sensitiveMeta.SensitiveHR || sensitiveMeta.DecisionSource != DecisionSourceRuleVIP {
		t.Fatalf("VIP 规则不得清除 sensitive_hr：%+v", sensitiveMeta)
	}
}

func TestBuiltinRuleNeverClearsSensitiveHR(t *testing.T) {
	fx := newRuleFixture(t)
	sent := Folder{ID: folderLocalID(fx.acc.ID, "sent"), AccountID: fx.acc.ID, RemoteID: "sent", DisplayName: "已发送", FolderType: "sent"}
	if err := fx.store.UpsertFolders([]Folder{sent}); err != nil {
		t.Fatalf("写入已发送文件夹失败：%v", err)
	}
	msg := MessageSummary{
		ID: "m-builtin-sensitive", AccountID: fx.acc.ID, FolderID: sent.ID, RemoteID: "m-builtin-sensitive",
		Subject: "季度工作周报与人员调整", SenderName: "我", SenderEmail: fx.acc.Email,
		To: []EmailAddress{{Name: "同事", Email: "peer@partner.example"}}, ReceivedAt: time.Now().UnixMilli(),
	}
	if err := fx.store.UpsertMessageSummaries([]MessageSummary{msg}); err != nil {
		t.Fatalf("写入已发送邮件失败：%v", err)
	}
	now := time.Now().UnixMilli()
	if err := fx.store.UpsertMessageAIMeta(MessageAIMeta{
		MessageID: msg.ID, Category: "action", IntentLabel: "待答复", Priority: "medium",
		DecidedAt: now, DecisionSource: DecisionSourceAI, SensitiveHR: true,
	}); err != nil {
		t.Fatalf("写入 AI 敏感元数据失败：%v", err)
	}

	// 直接写入 builtin_rule 不得抹掉已有 sensitive_hr 标记。
	if err := fx.store.UpsertMessageAIMeta(MessageAIMeta{
		MessageID: msg.ID, Category: "fyi_sent", IntentLabel: "已发出", Priority: "low",
		DecisionModel: "rule", DecidedAt: now + 1, DecisionSource: DecisionSourceBuiltinRule,
		SensitiveHR: false,
	}); err != nil {
		t.Fatalf("写入内置规则元数据失败：%v", err)
	}
	meta := mustRuleMeta(t, fx.store, msg.ID)
	if !meta.SensitiveHR || meta.DecisionSource != DecisionSourceBuiltinRule {
		t.Fatalf("builtin_rule 写入不得清零 sensitive_hr：%+v", meta)
	}

	// force=true 重算 sent_by_me / 周期汇报内置规则时同样保留 sensitive_hr。
	if _, err := fx.svc.AnalyzeMessagesSystemOne(context.Background(), fx.acc.ID, []string{msg.ID}, true); err != nil {
		t.Fatalf("强制重算内置规则失败：%v", err)
	}
	meta = mustRuleMeta(t, fx.store, msg.ID)
	if !meta.SensitiveHR || meta.DecisionSource != DecisionSourceBuiltinRule || meta.IntentLabel != "周期汇报" {
		t.Fatalf("force 重算 builtin_rule 后 sensitive_hr 或分类异常：%+v", meta)
	}

	// evaluateSentExpectsReply 的周期汇报本地兜底分支同样不得清零 sensitive_hr。
	if err := fx.store.UpsertMessageAIMeta(MessageAIMeta{
		MessageID: msg.ID, Category: "action", IntentLabel: "待答复", Priority: "medium",
		DecidedAt: now + 2, DecisionSource: DecisionSourceAI, SensitiveHR: true,
	}); err != nil {
		t.Fatalf("重置 AI 元数据失败：%v", err)
	}
	if expects := fx.svc.evaluateSentExpectsReply(context.Background(), fx.store, AIConfig{}, "", msg); expects {
		t.Fatal("周期汇报不应期待对方回复")
	}
	meta = mustRuleMeta(t, fx.store, msg.ID)
	if !meta.SensitiveHR || meta.IntentLabel != "周期汇报" || meta.DecisionSource != DecisionSourceBuiltinRule {
		t.Fatalf("evaluateSentExpectsReply 内置规则分支不得清零 sensitive_hr：%+v", meta)
	}
}

func TestDeleteHighPriorityRuleFallsBackToNextEnabledRule(t *testing.T) {
	fx := newRuleFixture(t)
	msg := fx.addInboxMessage(t, "m-fallback", "boss@partner.example", "删除高优规则回退")
	domainFold := fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: "", MatchType: ClassificationMatchSenderDomain, MatchValue: "partner.example",
		ActionCategory: ClassificationActionSystem,
	})
	vip := fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: fx.acc.ID, MatchType: ClassificationMatchSenderEmail, MatchValue: "boss@partner.example",
		ActionCategory: ClassificationActionAction, IsVIP: true,
	})
	if meta := mustRuleMeta(t, fx.store, msg.ID); meta.DecisionSource != DecisionSourceRuleVIP || meta.MatchedRuleID != vip.Rule.ID {
		t.Fatalf("VIP 规则应覆盖域名折叠规则：%+v", meta)
	}
	if err := fx.svc.DeleteClassificationRule(vip.Rule.ID, nil); err != nil {
		t.Fatalf("删除高优规则失败：%v", err)
	}
	meta := mustRuleMeta(t, fx.store, msg.ID)
	if meta.DecisionSource != DecisionSourceRuleDomain || meta.MatchedRuleID != domainFold.Rule.ID ||
		meta.Category != "system" || meta.IntentLabel != "已折叠通知" {
		t.Fatalf("删除高优规则后应即时回落到次优先级域名折叠规则：%+v", meta)
	}
}

func TestUserRulesSkipSentByMeOutsideSentFolder(t *testing.T) {
	fx := newRuleFixture(t)
	// 收件箱中发件人等于本账号邮箱（自己发给自己的备份邮件）应视为 sent_by_me，跳过用户规则。
	msg := fx.addInboxMessage(t, "m-self-inbox", fx.acc.Email, "自己发出的备份邮件")
	res := fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: fx.acc.ID, MatchType: ClassificationMatchSenderEmail, MatchValue: fx.acc.Email,
		ActionCategory: ClassificationActionAction, IsVIP: true,
	})
	if res.AffectedCount != 0 {
		t.Fatalf("sent_by_me 邮件不应被发件人 VIP 规则命中：%+v", res)
	}
	domainRes := fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: "", MatchType: ClassificationMatchSenderDomain, MatchValue: "example.com",
		ActionCategory: ClassificationActionSystem,
	})
	if domainRes.AffectedCount != 0 {
		t.Fatalf("sent_by_me 邮件不应被域名规则命中：%+v", domainRes)
	}
	if meta, ok, _ := fx.store.GetMessageAIMeta(msg.ID); ok && meta.MatchedRuleID != "" {
		t.Fatalf("sent_by_me 邮件不应写入任何规则判定：%+v", meta)
	}
	count, err := fx.svc.ReapplyClassificationRules(fx.acc.ID)
	if err != nil || count != 0 {
		t.Fatalf("按规则重整同样应跳过 sent_by_me：count=%d err=%v", count, err)
	}
}

func TestSaveRuleIDKeyConflictRejected(t *testing.T) {
	fx := newRuleFixture(t)
	r1 := fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: fx.acc.ID, MatchType: ClassificationMatchSenderEmail, MatchValue: "boss@partner.example",
		ActionCategory: ClassificationActionAction,
	})
	r2 := fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: fx.acc.ID, MatchType: ClassificationMatchSenderEmail, MatchValue: "peer@partner.example",
		ActionCategory: ClassificationActionCC,
	})
	_, err := fx.store.SaveClassificationRuleRecord(SaveClassificationRuleInput{
		ID: r1.Rule.ID, AccountID: fx.acc.ID, MatchType: ClassificationMatchSenderEmail,
		MatchValue: "peer@partner.example", ActionCategory: ClassificationActionSystem,
	})
	if err == nil || !strings.Contains(err.Error(), "冲突") {
		t.Fatalf("传 id 改键撞上已有规则键时应返回冲突错误，实际：%v", err)
	}
	rules, listErr := fx.svc.ListClassificationRules(fx.acc.ID)
	if listErr != nil || len(rules) != 2 {
		t.Fatalf("冲突不得写入或产生孤儿规则：len=%d err=%v", len(rules), listErr)
	}
	byID := map[string]ClassificationRule{}
	for _, rule := range rules {
		byID[rule.ID] = rule
	}
	if byID[r1.Rule.ID].MatchValue != "boss@partner.example" || byID[r2.Rule.ID].MatchValue != "peer@partner.example" {
		t.Fatalf("冲突后原规则不得被改写：%+v", byID)
	}
}

func TestAnalyzeMessagesSystemOneForcePreservesRulesAndSkipsHTTP(t *testing.T) {
	var requests atomic.Int64
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"answers": {
				"needs_email_reply": {"type":"noul","noul":0.1},
				"needs_external_portal_action": {"type":"noul","noul":0.05},
				"is_automated_notice": {"type":"noul","noul":0.1},
				"cc_mentions_me": {"type":"noul","noul":0.05},
				"explicitly_asks_me": {"type":"noul","noul":0.1},
				"is_urgent": {"type":"noul","noul":0.1},
				"is_sensitive_hr": {"type":"noul","noul":0.05},
				"intent_kind": {"type":"choice","choice":"fyi","confidence":0.9}
			},
			"latency_ms": 5,
			"model": "decision-model"
		}`))
	}))
	defer stub.Close()

	fx := newRuleFixture(t)
	fx.svc.aiHTTPClient = stub.Client()
	if _, err := fx.svc.SaveAIConfig(SaveAIConfigInput{
		Enabled: true, DecisionEndpoint: stub.URL + "/v1/systemone", DecisionModel: "decision-model",
		LLMEndpoint: stub.URL + "/v1/chat/completions", LLMModel: "deepseek-chat",
		IntranetOnly: true, ReplyTone: "concise", FollowUpHours: 48, AutoAnalyzeOnSync: true,
	}); err != nil {
		t.Fatalf("保存 AI 配置失败：%v", err)
	}
	vipMsg := fx.addInboxMessage(t, "m-vip-http", "boss@partner.example", "VIP 需确认")
	normalMsg := fx.addInboxMessage(t, "m-normal-http", "peer@other.example", "普通知悉邮件")
	res := fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: fx.acc.ID, MatchType: ClassificationMatchSenderEmail, MatchValue: "boss@partner.example",
		ActionCategory: ClassificationActionAction, IsVIP: true,
	})

	got, err := fx.svc.AnalyzeMessagesSystemOne(context.Background(), fx.acc.ID, []string{vipMsg.ID, normalMsg.ID}, true)
	if err != nil {
		t.Fatalf("强制重算失败：%v", err)
	}
	if got[vipMsg.ID].DecisionSource != DecisionSourceRuleVIP || got[vipMsg.ID].MatchedRuleID != res.Rule.ID {
		t.Fatalf("force=true 不得覆盖 rule_*：%+v", got[vipMsg.ID])
	}
	storedVip := mustRuleMeta(t, fx.store, vipMsg.ID)
	if storedVip.DecisionSource != DecisionSourceRuleVIP || storedVip.Category != "action" {
		t.Fatalf("持久化后仍应保留 VIP 规则判定：%+v", storedVip)
	}
	if got[normalMsg.ID].DecisionSource != DecisionSourceAI {
		t.Fatalf("未命中规则的邮件应走 System 1：%+v", got[normalMsg.ID])
	}
	if requests.Load() != 1 {
		t.Fatalf("命中本地规则的邮件应完全跳过 HTTP，仅普通邮件发起 1 次请求，实际 %d 次", requests.Load())
	}

	// 再次 force 重算：规则邮件仍跳过 HTTP
	requests.Store(0)
	if _, err := fx.svc.AnalyzeMessagesSystemOne(context.Background(), fx.acc.ID, []string{vipMsg.ID}, true); err != nil {
		t.Fatalf("仅规则邮件强制重算失败：%v", err)
	}
	if requests.Load() != 0 {
		t.Fatalf("纯规则邮件重算不应发起任何 HTTP 请求，实际 %d 次", requests.Load())
	}

	// 熔断期：本地规则照常生效且零 HTTP
	cfg, _, _ := fx.svc.resolveDecisionAIConfig(true)
	breaker := fx.svc.decisionBreaker(cfg)
	breaker.RecordFailure(2)
	breaker.RecordFailure(2)
	if breaker.AllowAuto() {
		t.Fatal("测试前置：熔断器应处于打开状态")
	}
	breakerMsg := fx.addInboxMessage(t, "m-vip-breaker", "boss@partner.example", "熔断期 VIP")
	requests.Store(0)
	resMap, err := fx.svc.AnalyzeMessagesSystemOne(context.Background(), fx.acc.ID, []string{breakerMsg.ID}, false)
	if err != nil {
		t.Fatalf("熔断期本地规则应照常生效且不报错：%v", err)
	}
	if resMap[breakerMsg.ID].DecisionSource != DecisionSourceRuleVIP {
		t.Fatalf("熔断期规则判定结果异常：%+v", resMap)
	}
	if requests.Load() != 0 {
		t.Fatalf("熔断期规则生效不应发起 HTTP，实际 %d 次", requests.Load())
	}
}

func TestRulesApplyWhenAIDisabledAndAutoTriggerUsesZeroHTTP(t *testing.T) {
	var requests atomic.Int64
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer stub.Close()

	fx := newRuleFixture(t)
	fx.svc.aiHTTPClient = stub.Client()
	// AI 引擎保持关闭
	if _, err := fx.svc.SaveAIConfig(SaveAIConfigInput{
		Enabled: false, DecisionEndpoint: stub.URL + "/v1/systemone", DecisionModel: "decision-model",
		LLMEndpoint: stub.URL + "/v1/chat/completions", LLMModel: "deepseek-chat",
		IntranetOnly: true, ReplyTone: "concise", FollowUpHours: 48, AutoAnalyzeOnSync: false,
	}); err != nil {
		t.Fatalf("保存 AI 配置失败：%v", err)
	}
	fx.saveRule(t, SaveClassificationRuleInput{
		AccountID: fx.acc.ID, MatchType: ClassificationMatchSenderEmail, MatchValue: "boss@partner.example",
		ActionCategory: ClassificationActionAction, IsVIP: true,
	})
	// 模拟同步新到一封尚未分类的匹配邮件
	newMsg := fx.addInboxMessage(t, "m-new-vip", "boss@partner.example", "新到 VIP 邮件")
	fx.svc.triggerAutoDecisionAsync(fx.acc.ID)
	if !waitUntil(t, 3*time.Second, func() bool {
		meta, ok, err := fx.store.GetMessageAIMeta(newMsg.ID)
		return err == nil && ok && meta.DecisionSource == DecisionSourceRuleVIP && meta.DecidedAt > 0
	}) {
		t.Fatal("AI 关闭时同步触发仍应以 0ms 本地规则分类新邮件")
	}
	if requests.Load() != 0 {
		t.Fatalf("AI 关闭时本地规则不应发起任何 HTTP 请求，实际 %d 次", requests.Load())
	}

	// AI 关闭时手动 Analyze 也应返回本地规则结果
	fx.addInboxMessage(t, "m-new-unclassified", "other@elsewhere.example", "另一封")
	// 仅为验证本地规则结果：先套用规则
	second := fx.addInboxMessage(t, "m-new-vip2", "boss@partner.example", "第二封 VIP")
	applied, err := fx.svc.applyDeterministicRulesToRecentInbox(fx.acc.ID)
	if err != nil || applied == 0 {
		t.Fatalf("AI 关闭时本地规则批量套用失败：applied=%d err=%v", applied, err)
	}
	if meta := mustRuleMeta(t, fx.store, second.ID); meta.DecisionSource != DecisionSourceRuleVIP {
		t.Fatalf("本地套用结果异常：%+v", meta)
	}
}

func TestClassificationRuleMigrationIdempotentAndIndexes(t *testing.T) {
	dir := t.TempDir()
	store, err := openMailStore(dir)
	if err != nil {
		t.Fatalf("首次打开数据库失败：%v", err)
	}
	checkCols := func(s *MailStore) {
		t.Helper()
		rows, err := s.db.Query(`PRAGMA table_info(message_ai_meta)`)
		if err != nil {
			t.Fatalf("查询 message_ai_meta 列失败：%v", err)
		}
		cols := map[string]bool{}
		for rows.Next() {
			var cid, notNull, pk int
			var name, colType string
			var dflt any
			if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
				_ = rows.Close()
				t.Fatalf("读取列信息失败：%v", err)
			}
			cols[name] = true
		}
		_ = rows.Close()
		if !cols["decision_source"] || !cols["matched_rule_id"] {
			t.Fatalf("message_ai_meta 缺少增量列：%+v", cols)
		}
		var ruleTable int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='classification_rules'`).Scan(&ruleTable); err != nil || ruleTable != 1 {
			t.Fatalf("classification_rules 表缺失：count=%d err=%v", ruleTable, err)
		}
		var indexCount int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name IN ('idx_classification_rules_lookup','idx_message_ai_meta_decision_source')`).Scan(&indexCount); err != nil || indexCount != 2 {
			t.Fatalf("分类规则索引缺失：count=%d err=%v", indexCount, err)
		}
	}
	checkCols(store)
	if err := store.Close(); err != nil {
		t.Fatalf("关闭数据库失败：%v", err)
	}

	// 二次打开触发幂等迁移，不得重复建列/建索引失败
	store2, err := openMailStore(dir)
	if err != nil {
		t.Fatalf("二次打开数据库失败：%v", err)
	}
	defer store2.Close()
	checkCols(store2)
	if err := ensureTableColumn(store2.db, "message_ai_meta", "decision_source", "TEXT NOT NULL DEFAULT ''"); err != nil {
		t.Fatalf("ensureTableColumn 应幂等：%v", err)
	}
}

func TestVIPRuleDoesNotBypassMCPBlockSensitiveHR(t *testing.T) {
	svc, store := newTestMCPService(t)
	acc := Account{
		ID: "acc-vip-mcp", Label: "工作邮箱", Email: "me@example.com", DisplayName: "我",
		Provider: ProviderIMAP, Endpoint: "imaps://imap.example.com:993", AuthMode: "basic",
	}
	if err := store.UpsertAccount(acc); err != nil {
		t.Fatalf("写入账号失败：%v", err)
	}
	if _, err := store.SetAccountMCPAccessible(acc.ID, true); err != nil {
		t.Fatalf("授权 MCP 失败：%v", err)
	}
	inbox := Folder{ID: folderLocalID(acc.ID, "inbox"), AccountID: acc.ID, RemoteID: "inbox", DisplayName: "收件箱", FolderType: "inbox"}
	if err := store.UpsertFolders([]Folder{inbox}); err != nil {
		t.Fatalf("写入文件夹失败：%v", err)
	}
	msg := MessageSummary{
		ID: "m-vip-hr", AccountID: acc.ID, FolderID: inbox.ID, RemoteID: "m-vip-hr",
		Subject: "你的薪资调整通知", SenderName: "HR", SenderEmail: "boss@partner.example",
		To:          []EmailAddress{{Name: "我", Email: "me@example.com"}},
		BodyPreview: "请查看本月薪资明细。",
		ReceivedAt:  time.Now().UnixMilli(),
	}
	if err := store.UpsertMessageSummaries([]MessageSummary{msg}); err != nil {
		t.Fatalf("写入邮件失败：%v", err)
	}
	if err := store.UpsertMessageAIMeta(MessageAIMeta{
		MessageID: msg.ID, Category: "cc", IntentLabel: "仅知悉", Priority: "low",
		DecidedAt: time.Now().UnixMilli(), DecisionSource: DecisionSourceAI, SensitiveHR: true,
	}); err != nil {
		t.Fatalf("写入敏感元数据失败：%v", err)
	}
	if _, err := svc.SaveClassificationRule(SaveClassificationRuleInput{
		AccountID: acc.ID, MatchType: ClassificationMatchSenderEmail, MatchValue: "boss@partner.example",
		ActionCategory: ClassificationActionAction, IsVIP: true,
	}); err != nil {
		t.Fatalf("保存 VIP 规则失败：%v", err)
	}
	meta := mustRuleMeta(t, store, msg.ID)
	if meta.DecisionSource != DecisionSourceRuleVIP || !meta.SensitiveHR {
		t.Fatalf("VIP 规则应保留 sensitive_hr 不被改变：%+v", meta)
	}
	if !isSensitiveHRMessage(msg, "请查看本月薪资明细。") {
		t.Fatal("VIP 不应影响敏感人事识别")
	}

	ctx := context.Background()
	// get_today_briefing 必须继续过滤敏感邮件，即使它是 VIP
	res := svc.executeMCPTool(ctx, "test-agent", "get_today_briefing", nil, time.Now())
	txt := extractMCPToolText(t, res)
	if strings.Contains(txt, msg.ID) || strings.Contains(txt, "薪资调整") {
		t.Fatalf("VIP 敏感邮件不应出现在 MCP 简报中：%s", txt)
	}
	// read_message 必须继续拦截敏感邮件
	raw, _ := json.Marshal(map[string]string{"message_id": msg.ID})
	readRes := svc.executeMCPTool(ctx, "test-agent", "read_message", json.RawMessage(raw), time.Now())
	if !isMCPToolErr(readRes) {
		t.Fatalf("VIP 不应绕过 MCP BlockSensitiveHR 拦截：%+v", readRes)
	}
}
