package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// 本地确定性分类规则（0ms、零 Token，仅存本地 SQLite）。
const (
	ClassificationMatchMessageOverride = "message_override"
	ClassificationMatchSenderEmail     = "sender_email"
	ClassificationMatchSenderDomain    = "sender_domain"

	ClassificationActionAction = "action"
	ClassificationActionCC     = "cc"
	ClassificationActionSystem = "system"

	DecisionSourceRuleOverride   = "rule_override"
	DecisionSourceRuleVIP        = "rule_vip"
	DecisionSourceRuleSender     = "rule_sender"
	DecisionSourceRuleDomain     = "rule_domain"
	DecisionSourceBuiltinRule    = "builtin_rule"
	DecisionSourceAI             = "ai"
	decisionSourceRuleLike       = "rule_%"
	classificationRuleIDPrefix   = "rule-"
	classificationRuleIDFallback = "rule-%d"
)

// ClassificationRule 表示一条本地确定性分类规则（VIP / 始终折叠 / 单封纠正）。
type ClassificationRule struct {
	ID               string `json:"id"`
	AccountID        string `json:"accountId"`
	MatchType        string `json:"matchType"` // message_override | sender_email | sender_domain
	MatchValue       string `json:"matchValue"`
	ActionCategory   string `json:"actionCategory"` // action | cc | system
	IsVIP            bool   `json:"isVip"`
	PriorityOverride string `json:"priorityOverride"` // high | medium | low | ""
	Enabled          bool   `json:"enabled"`
	Note             string `json:"note"`
	CreatedAt        int64  `json:"createdAt"`
	UpdatedAt        int64  `json:"updatedAt"`
}

// SaveClassificationRuleInput 用于新增或覆盖同键规则（同发件人/域名只保留一条有效规则）。
type SaveClassificationRuleInput struct {
	ID               string `json:"id,omitempty"`
	AccountID        string `json:"accountId"`
	MatchType        string `json:"matchType"`
	MatchValue       string `json:"matchValue"`
	ActionCategory   string `json:"actionCategory"`
	IsVIP            bool   `json:"isVip"`
	PriorityOverride string `json:"priorityOverride"`
	Enabled          *bool  `json:"enabled,omitempty"`
	Note             string `json:"note"`
}

// SaveRuleResult 返回规则与即时套用结果，供前端 Toast 展示受影响数量与撤销快照。
type SaveRuleResult struct {
	Rule          ClassificationRule  `json:"rule"`
	PreviousRule  *ClassificationRule `json:"previousRule,omitempty"`
	AffectedCount int                 `json:"affectedCount"`
	PreviousMetas []MessageAIMeta     `json:"previousMetas,omitempty"`
}

// ---- 规范化与安全匹配 ----

func normalizeClassificationRuleInput(input SaveClassificationRuleInput) (ClassificationRule, error) {
	rule := ClassificationRule{
		ID:               strings.TrimSpace(input.ID),
		AccountID:        strings.TrimSpace(input.AccountID),
		MatchType:        strings.ToLower(strings.TrimSpace(input.MatchType)),
		ActionCategory:   strings.ToLower(strings.TrimSpace(input.ActionCategory)),
		IsVIP:            input.IsVIP,
		PriorityOverride: strings.ToLower(strings.TrimSpace(input.PriorityOverride)),
		Enabled:          true,
		Note:             strings.TrimSpace(input.Note),
	}
	if rule.AccountID == "all" {
		rule.AccountID = ""
	}
	if input.Enabled != nil {
		rule.Enabled = *input.Enabled
	}
	switch rule.MatchType {
	case ClassificationMatchMessageOverride:
		rule.MatchValue = strings.TrimSpace(input.MatchValue)
		if rule.MatchValue == "" {
			return ClassificationRule{}, errors.New("单封纠偏缺少邮件 ID")
		}
	case ClassificationMatchSenderEmail:
		email := cleanSenderEmail(input.MatchValue)
		if email == "" {
			return ClassificationRule{}, errors.New("发件人邮箱格式无效，无法创建规则")
		}
		rule.MatchValue = email
	case ClassificationMatchSenderDomain:
		domain, err := normalizeRuleDomain(input.MatchValue)
		if err != nil {
			return ClassificationRule{}, err
		}
		rule.MatchValue = domain
	default:
		return ClassificationRule{}, fmt.Errorf("不支持的规则匹配类型：%s", rule.MatchType)
	}
	if rule.IsVIP {
		// VIP 固定强制为待你行动 + 高优 + VIP 必看，避免前端传入矛盾组合。
		rule.ActionCategory = ClassificationActionAction
		rule.PriorityOverride = "high"
	} else {
		switch rule.ActionCategory {
		case ClassificationActionAction, ClassificationActionCC, ClassificationActionSystem:
		default:
			return ClassificationRule{}, fmt.Errorf("不支持的分类动作：%s", rule.ActionCategory)
		}
		switch rule.PriorityOverride {
		case "", "high", "medium", "low":
		default:
			return ClassificationRule{}, fmt.Errorf("不支持的优先级：%s", rule.PriorityOverride)
		}
	}
	return rule, nil
}

// cleanSenderEmail 提取并规范化真实发件邮箱：去显示名、小写、去首尾空白，非法邮箱返回空串。
func cleanSenderEmail(raw string) string {
	s := strings.TrimSpace(raw)
	if i := strings.Index(s, "<"); i >= 0 {
		if j := strings.Index(s[i+1:], ">"); j >= 0 {
			s = s[i+1 : i+1+j]
		}
	}
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || strings.Count(s, "@") != 1 || strings.ContainsAny(s, " \t\r\n") {
		return ""
	}
	parts := strings.SplitN(s, "@", 2)
	if parts[0] == "" || parts[1] == "" {
		return ""
	}
	return s
}

func emailDomainOf(raw string) string {
	email := cleanSenderEmail(raw)
	if email == "" {
		return ""
	}
	idx := strings.LastIndex(email, "@")
	if idx < 0 || idx == len(email)-1 {
		return ""
	}
	return email[idx+1:]
}

// normalizeRuleDomain 规范化域名规则：去空白、小写、剥离可选前导 @ 与 .，拒绝非法输入。
func normalizeRuleDomain(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	for strings.HasPrefix(s, "@") {
		s = s[1:]
	}
	for strings.HasPrefix(s, ".") {
		s = s[1:]
	}
	s = strings.TrimSuffix(s, ".")
	if s == "" || strings.ContainsAny(s, " \t\r\n@/\\<>") || strings.Contains(s, "..") {
		return "", errors.New("发件人域名格式无效，无法创建规则")
	}
	labels := strings.Split(s, ".")
	for _, label := range labels {
		if label == "" || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", errors.New("发件人域名格式无效，无法创建规则")
		}
		for _, r := range label {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
				continue
			}
			return "", errors.New("发件人域名格式无效，无法创建规则")
		}
	}
	return s, nil
}

// domainMatchesRule 仅允许完全相等或子域名（带点边界）命中，严禁裸 HasSuffix 防伪造后缀域名。
func domainMatchesRule(mailDomain, ruleDomain string) bool {
	mailDomain = strings.ToLower(strings.TrimSpace(mailDomain))
	ruleDomain = strings.ToLower(strings.TrimSpace(ruleDomain))
	if mailDomain == "" || ruleDomain == "" {
		return false
	}
	return mailDomain == ruleDomain || strings.HasSuffix(mailDomain, "."+ruleDomain)
}

func classificationRulePriorityRank(rule ClassificationRule) int {
	global := strings.TrimSpace(rule.AccountID) == ""
	switch rule.MatchType {
	case ClassificationMatchMessageOverride:
		if global {
			return 1
		}
		return 0
	case ClassificationMatchSenderEmail:
		if global {
			return 3
		}
		return 2
	case ClassificationMatchSenderDomain:
		if global {
			return 5
		}
		return 4
	default:
		return 99
	}
}

func classificationRuleMatchesMessage(rule ClassificationRule, msg MessageSummary) bool {
	if !rule.Enabled {
		return false
	}
	if rule.AccountID != "" && rule.AccountID != msg.AccountID {
		return false
	}
	switch rule.MatchType {
	case ClassificationMatchMessageOverride:
		return rule.MatchValue != "" && strings.TrimSpace(rule.MatchValue) == strings.TrimSpace(msg.ID)
	case ClassificationMatchSenderEmail:
		email := cleanSenderEmail(msg.SenderEmail)
		return email != "" && email == rule.MatchValue
	case ClassificationMatchSenderDomain:
		return domainMatchesRule(emailDomainOf(msg.SenderEmail), rule.MatchValue)
	default:
		return false
	}
}

// matchClassificationRule 按方案优先级（单封 > 账号发件人 > 全局发件人 > 账号域名 > 全局域名）选出唯一命中规则。
func matchClassificationRule(rules []ClassificationRule, msg MessageSummary) (ClassificationRule, bool) {
	var best ClassificationRule
	bestRank := 100
	found := false
	for _, rule := range rules {
		if !classificationRuleMatchesMessage(rule, msg) {
			continue
		}
		rank := classificationRulePriorityRank(rule)
		if !found || rank < bestRank ||
			(rank == bestRank && (rule.UpdatedAt > best.UpdatedAt ||
				(rule.UpdatedAt == best.UpdatedAt && rule.ID < best.ID))) {
			best = rule
			bestRank = rank
			found = true
		}
	}
	return best, found
}

func ruleDecisionSource(rule ClassificationRule) string {
	if rule.IsVIP {
		return DecisionSourceRuleVIP
	}
	switch rule.MatchType {
	case ClassificationMatchMessageOverride:
		return DecisionSourceRuleOverride
	case ClassificationMatchSenderEmail:
		return DecisionSourceRuleSender
	case ClassificationMatchSenderDomain:
		return DecisionSourceRuleDomain
	default:
		return DecisionSourceRuleOverride
	}
}

func ruleTargetDescriptor(rule ClassificationRule) string {
	switch rule.MatchType {
	case ClassificationMatchSenderEmail:
		return "发件人 " + rule.MatchValue
	case ClassificationMatchSenderDomain:
		return "域名 " + rule.MatchValue
	default:
		return "仅此封"
	}
}

func buildRuleAIMeta(msg MessageSummary, rule ClassificationRule, now int64) MessageAIMeta {
	category := rule.ActionCategory
	priority := rule.PriorityOverride
	intentLabel := "仅知悉"
	if rule.IsVIP {
		category = ClassificationActionAction
		priority = "high"
		intentLabel = "VIP 必看"
	} else {
		switch category {
		case ClassificationActionAction:
			intentLabel = "待你行动"
		case ClassificationActionSystem:
			intentLabel = "已折叠通知"
		default:
			intentLabel = "仅知悉"
		}
	}
	if priority == "" {
		if category == ClassificationActionAction {
			priority = "high"
		} else {
			priority = "low"
		}
	}
	return MessageAIMeta{
		MessageID:      msg.ID,
		Category:       category,
		IntentLabel:    intentLabel,
		Priority:       priority,
		Confidence:     100,
		Reason:         fmt.Sprintf("本地规则 · %s（%s）", intentLabel, ruleTargetDescriptor(rule)),
		DecisionModel:  "rule",
		DecidedAt:      now,
		DecisionSource: ruleDecisionSource(rule),
		MatchedRuleID:  rule.ID,
	}
}

// evaluateBuiltinDeterministicRule 是 System 1 之前的内置本地兜底规则（sent_by_me / 周期汇报标题）。
func evaluateBuiltinDeterministicRule(msg MessageSummary, acc Account, existing MessageAIMeta, now int64) (MessageAIMeta, bool) {
	role := detectRecipientRole(acc.Email, acc.DisplayName, msg)
	if role != "sent_by_me" {
		return MessageAIMeta{}, false
	}
	// 已由跟进雷达写入的 waiting（等回复）是更高价值的本地状态，强制重算也不降级为 fyi_sent。
	if existing.DecidedAt > 0 && existing.Category == "waiting" &&
		!strings.HasPrefix(existing.DecisionSource, "rule_") {
		return existing, true
	}
	intentLabel := "已发出"
	reason := "本地规则 · 由你发出的邮件"
	confidence := 90
	if isPeriodicReportSubject(msg.Subject) {
		intentLabel = "周期汇报"
		reason = "本地规则 · 周期汇报标题，通常无需对方回复"
		confidence = 95
	}
	return MessageAIMeta{
		MessageID:      msg.ID,
		Category:       "fyi_sent",
		IntentLabel:    intentLabel,
		Priority:       "low",
		Confidence:     confidence,
		Reason:         reason,
		SensitiveHR:    existing.SensitiveHR,
		DecisionModel:  "rule",
		DecidedAt:      now,
		DecisionSource: DecisionSourceBuiltinRule,
	}, true
}

// ---- 持久化辅助 ----

type sqlQuerier interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

func generateClassificationRuleID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err == nil {
		return classificationRuleIDPrefix + hex.EncodeToString(b[:])
	}
	return fmt.Sprintf(classificationRuleIDFallback, time.Now().UnixNano())
}

func scanClassificationRule(r rowScanner) (ClassificationRule, error) {
	var rule ClassificationRule
	var isVIP, enabled int
	if err := r.Scan(
		&rule.ID, &rule.AccountID, &rule.MatchType, &rule.MatchValue, &rule.ActionCategory,
		&isVIP, &rule.PriorityOverride, &enabled, &rule.Note, &rule.CreatedAt, &rule.UpdatedAt,
	); err != nil {
		return ClassificationRule{}, err
	}
	rule.IsVIP = isVIP != 0
	rule.Enabled = enabled != 0
	return rule, nil
}

const classificationRuleColumns = `id, account_id, match_type, match_value, action_category,
	is_vip, priority_override, enabled, note, created_at, updated_at`

func listClassificationRulesQuery(q sqlQuerier, accountID string) ([]ClassificationRule, error) {
	accountID = strings.TrimSpace(accountID)
	query := `SELECT ` + classificationRuleColumns + ` FROM classification_rules`
	var args []any
	if accountID != "" && accountID != "all" {
		query += ` WHERE account_id = ? OR account_id = ''`
		args = append(args, accountID)
	}
	query += ` ORDER BY updated_at DESC, created_at DESC, id ASC`
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ClassificationRule, 0)
	for rows.Next() {
		rule, err := scanClassificationRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rule)
	}
	return out, rows.Err()
}

func getClassificationRuleByIDQuery(q sqlQuerier, id string) (*ClassificationRule, error) {
	row := q.QueryRow(`SELECT `+classificationRuleColumns+` FROM classification_rules WHERE id = ?`, id)
	rule, err := scanClassificationRule(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rule, nil
}

func getClassificationRuleByKeyQuery(q sqlQuerier, accountID, matchType, matchValue string) (*ClassificationRule, error) {
	row := q.QueryRow(
		`SELECT `+classificationRuleColumns+` FROM classification_rules
WHERE account_id = ? AND match_type = ? AND match_value = ?`,
		accountID, matchType, matchValue,
	)
	rule, err := scanClassificationRule(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rule, nil
}

func getMessageAIMetaQuery(q sqlQuerier, messageID string) (MessageAIMeta, bool, error) {
	row := q.QueryRow(`
SELECT message_id, category, intent_label, priority, confidence, reason, sensitive_hr,
	one_line_ask, summary_points_json, deadline, extracted_action_json, intent_replies_json,
	decision_model, summary_model, decided_at, summarized_at, decision_source, matched_rule_id
FROM message_ai_meta WHERE message_id = ?`, messageID)
	meta, err := scanMessageAIMeta(row)
	if errors.Is(err, sql.ErrNoRows) {
		return MessageAIMeta{}, false, nil
	}
	if err != nil {
		return MessageAIMeta{}, false, err
	}
	return meta, true, nil
}

func ruleCandidateSummaryQuery(q sqlQuerier, rule ClassificationRule) ([]MessageSummary, error) {
	conditions := []string{
		"m.source != 'remote-search'",
		"m.local_archived = 0",
		"f.folder_type NOT IN ('sent', 'drafts', 'deleted', 'junk')",
	}
	args := make([]any, 0, 3)
	if rule.AccountID != "" {
		conditions = append(conditions, "m.account_id = ?")
		args = append(args, rule.AccountID)
	}
	if rule.MatchType == ClassificationMatchMessageOverride {
		conditions = append(conditions, "m.id = ?")
		args = append(args, rule.MatchValue)
	}
	query := `
SELECT m.id, m.account_id, m.sender_email, a.email, a.display_name
FROM messages m
JOIN folders f ON f.id = m.folder_id
JOIN accounts a ON a.id = m.account_id
WHERE ` + strings.Join(conditions, " AND ")
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MessageSummary, 0)
	for rows.Next() {
		var msg MessageSummary
		var accountEmail, accountName string
		if err := rows.Scan(&msg.ID, &msg.AccountID, &msg.SenderEmail, &accountEmail, &accountName); err != nil {
			return nil, err
		}
		if detectRecipientRole(accountEmail, accountName, msg) == "sent_by_me" {
			continue
		}
		if classificationRuleMatchesMessage(rule, msg) {
			out = append(out, msg)
		}
	}
	return out, rows.Err()
}

func allReapplyCandidateSummariesQuery(q sqlQuerier, accountID string) ([]MessageSummary, error) {
	conditions := []string{
		"m.source != 'remote-search'",
		"m.local_archived = 0",
		"f.folder_type NOT IN ('sent', 'drafts', 'deleted', 'junk')",
	}
	args := make([]any, 0, 1)
	accountID = strings.TrimSpace(accountID)
	if accountID != "" && accountID != "all" {
		conditions = append(conditions, "m.account_id = ?")
		args = append(args, accountID)
	}
	rows, err := q.Query(`
SELECT m.id, m.account_id, m.sender_email, a.email, a.display_name
FROM messages m
JOIN folders f ON f.id = m.folder_id
JOIN accounts a ON a.id = m.account_id
WHERE `+strings.Join(conditions, " AND "), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]MessageSummary, 0)
	for rows.Next() {
		var msg MessageSummary
		var accountEmail, accountName string
		if err := rows.Scan(&msg.ID, &msg.AccountID, &msg.SenderEmail, &accountEmail, &accountName); err != nil {
			return nil, err
		}
		if detectRecipientRole(accountEmail, accountName, msg) == "sent_by_me" {
			continue
		}
		out = append(out, msg)
	}
	return out, rows.Err()
}

func loadRuleMessageByIDQuery(q sqlQuerier, id string) (MessageSummary, string, string, bool, error) {
	row := q.QueryRow(`
SELECT m.id, m.account_id, m.sender_email, a.email, a.display_name
FROM messages m
JOIN accounts a ON a.id = m.account_id
WHERE m.id = ?`, id)
	var msg MessageSummary
	var accountEmail, accountName string
	if err := row.Scan(&msg.ID, &msg.AccountID, &msg.SenderEmail, &accountEmail, &accountName); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return MessageSummary{}, "", "", false, nil
		}
		return MessageSummary{}, "", "", false, err
	}
	return msg, accountEmail, accountName, true, nil
}

func applyFallbackRulesForMessageIDsTx(tx *sql.Tx, ids []string, now int64) error {
	if len(ids) == 0 {
		return nil
	}
	allRules, err := listClassificationRulesQuery(tx, "")
	if err != nil {
		return err
	}
	for _, id := range ids {
		msg, accountEmail, accountName, ok, err := loadRuleMessageByIDQuery(tx, id)
		if err != nil {
			return err
		}
		if !ok || detectRecipientRole(accountEmail, accountName, msg) == "sent_by_me" {
			continue
		}
		if winner, ok := matchClassificationRule(allRules, msg); ok {
			if err := upsertMessageAIMetaExec(tx, buildRuleAIMeta(msg, winner, now)); err != nil {
				return err
			}
		}
	}
	return nil
}

func metaMessageIDsByMatchedRuleQuery(q sqlQuerier, ruleID string) ([]string, error) {
	rows, err := q.Query(`SELECT message_id FROM message_ai_meta WHERE matched_rule_id = ?`, ruleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// clearRuleDecisionMetaExec 清除规则判定字段（保留单封摘要与 sensitive_hr）。
func clearRuleDecisionMetaExec(exec sqlExecer, where string, args ...any) error {
	_, err := exec.Exec(`
UPDATE message_ai_meta SET
	category = '',
	intent_label = '',
	priority = 'medium',
	confidence = 0,
	reason = '',
	decision_model = '',
	decision_source = '',
	matched_rule_id = '',
	decided_at = 0
WHERE `+where, args...)
	return err
}

func restoreMessageAIMetaExec(exec sqlExecer, meta MessageAIMeta) error {
	if strings.TrimSpace(meta.MessageID) == "" {
		return nil
	}
	if messageAIMetaIsBlank(meta) {
		_, err := exec.Exec(`DELETE FROM message_ai_meta WHERE message_id = ?`, meta.MessageID)
		return err
	}
	pointsJSON, _ := json.Marshal(nonNilStrings(meta.SummaryPoints))
	actionJSON := ""
	if meta.ExtractedAction != nil && strings.TrimSpace(meta.ExtractedAction.Label) != "" {
		if b, err := json.Marshal(meta.ExtractedAction); err == nil {
			actionJSON = string(b)
		}
	}
	replies := meta.IntentReplies
	if replies == nil {
		replies = []AIIntentReply{}
	}
	repliesJSON, _ := json.Marshal(replies)
	_, err := exec.Exec(`
INSERT INTO message_ai_meta (
	message_id, category, intent_label, priority, confidence, reason, sensitive_hr,
	one_line_ask, summary_points_json, deadline, extracted_action_json, intent_replies_json,
	decision_model, summary_model, decided_at, summarized_at, decision_source, matched_rule_id
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(message_id) DO UPDATE SET
	category = excluded.category,
	intent_label = excluded.intent_label,
	priority = excluded.priority,
	confidence = excluded.confidence,
	reason = excluded.reason,
	sensitive_hr = excluded.sensitive_hr,
	one_line_ask = excluded.one_line_ask,
	summary_points_json = excluded.summary_points_json,
	deadline = excluded.deadline,
	extracted_action_json = excluded.extracted_action_json,
	intent_replies_json = excluded.intent_replies_json,
	decision_model = excluded.decision_model,
	summary_model = excluded.summary_model,
	decided_at = excluded.decided_at,
	summarized_at = excluded.summarized_at,
	decision_source = excluded.decision_source,
	matched_rule_id = excluded.matched_rule_id
`, meta.MessageID, meta.Category, meta.IntentLabel, meta.Priority, meta.Confidence, meta.Reason, boolToInt(meta.SensitiveHR),
		meta.OneLineAsk, string(pointsJSON), meta.Deadline, actionJSON, string(repliesJSON),
		meta.DecisionModel, meta.SummaryModel, meta.DecidedAt, meta.SummarizedAt, meta.DecisionSource, meta.MatchedRuleID)
	return err
}

func messageAIMetaIsBlank(meta MessageAIMeta) bool {
	return meta.Category == "" && meta.IntentLabel == "" && meta.Reason == "" &&
		!meta.SensitiveHR && meta.OneLineAsk == "" && len(meta.SummaryPoints) == 0 &&
		meta.Deadline == "" && meta.ExtractedAction == nil && len(meta.IntentReplies) == 0 &&
		meta.DecisionModel == "" && meta.SummaryModel == "" && meta.DecidedAt == 0 &&
		meta.SummarizedAt == 0 && meta.DecisionSource == "" && meta.MatchedRuleID == ""
}

// ---- MailStore 持久化入口 ----

func (s *MailStore) ListClassificationRules(accountID string) ([]ClassificationRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return listClassificationRulesQuery(s.db, accountID)
}

func (s *MailStore) SaveClassificationRuleRecord(input SaveClassificationRuleInput) (SaveRuleResult, error) {
	normalized, err := normalizeClassificationRuleInput(input)
	if err != nil {
		return SaveRuleResult{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return SaveRuleResult{}, err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UnixMilli()
	byKey, err := getClassificationRuleByKeyQuery(tx, normalized.AccountID, normalized.MatchType, normalized.MatchValue)
	if err != nil {
		return SaveRuleResult{}, err
	}
	var byID *ClassificationRule
	if normalized.ID != "" {
		byID, err = getClassificationRuleByIDQuery(tx, normalized.ID)
		if err != nil {
			return SaveRuleResult{}, err
		}
	}
	if byKey != nil && byID != nil && byKey.ID != byID.ID {
		return SaveRuleResult{}, fmt.Errorf("规则键冲突：已存在同作用域同匹配条件的规则 %s", byKey.ID)
	}
	previous := byKey
	if previous == nil {
		previous = byID
	}
	saved := normalized
	if previous != nil {
		saved.ID = previous.ID
		saved.CreatedAt = previous.CreatedAt
		if saved.CreatedAt == 0 {
			saved.CreatedAt = now
		}
		saved.UpdatedAt = now
		if _, err := tx.Exec(`
UPDATE classification_rules SET account_id = ?, match_type = ?, match_value = ?, action_category = ?,
	is_vip = ?, priority_override = ?, enabled = ?, note = ?, updated_at = ? WHERE id = ?`,
			saved.AccountID, saved.MatchType, saved.MatchValue, saved.ActionCategory,
			boolToInt(saved.IsVIP), saved.PriorityOverride, boolToInt(saved.Enabled), saved.Note, now, saved.ID,
		); err != nil {
			return SaveRuleResult{}, err
		}
	} else {
		if saved.ID == "" {
			saved.ID = generateClassificationRuleID()
		}
		saved.CreatedAt = now
		saved.UpdatedAt = now
		if _, err := tx.Exec(`
INSERT INTO classification_rules (
	id, account_id, match_type, match_value, action_category, is_vip,
	priority_override, enabled, note, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			saved.ID, saved.AccountID, saved.MatchType, saved.MatchValue, saved.ActionCategory,
			boolToInt(saved.IsVIP), saved.PriorityOverride, boolToInt(saved.Enabled), saved.Note, saved.CreatedAt, saved.UpdatedAt,
		); err != nil {
			return SaveRuleResult{}, err
		}
	}

	result := SaveRuleResult{Rule: saved}
	if previous != nil {
		cp := *previous
		result.PreviousRule = &cp
	}

	if !saved.Enabled {
		if err := clearRuleDecisionMetaExec(tx, "matched_rule_id = ?", saved.ID); err != nil {
			return SaveRuleResult{}, err
		}
	} else {
		allRules, err := listClassificationRulesQuery(tx, "")
		if err != nil {
			return SaveRuleResult{}, err
		}
		candidates, err := ruleCandidateSummaryQuery(tx, saved)
		if err != nil {
			return SaveRuleResult{}, err
		}
		affected := make(map[string]struct{}, len(candidates))
		for _, msg := range candidates {
			winner, ok := matchClassificationRule(allRules, msg)
			if !ok || winner.ID != saved.ID {
				continue
			}
			prevMeta, hadPrev, err := getMessageAIMetaQuery(tx, msg.ID)
			if err != nil {
				return SaveRuleResult{}, err
			}
			meta := buildRuleAIMeta(msg, winner, now)
			if err := upsertMessageAIMetaExec(tx, meta); err != nil {
				return SaveRuleResult{}, err
			}
			affected[msg.ID] = struct{}{}
			if hadPrev {
				result.PreviousMetas = append(result.PreviousMetas, prevMeta)
			} else {
				result.PreviousMetas = append(result.PreviousMetas, MessageAIMeta{MessageID: msg.ID})
			}
		}
		result.AffectedCount = len(affected)

		// 更新规则键/作用域时，清理旧键下不再命中该规则的残留判定。
		if previous != nil && (previous.AccountID != saved.AccountID ||
			previous.MatchType != saved.MatchType || previous.MatchValue != saved.MatchValue) {
			rows, err := tx.Query(`SELECT message_id FROM message_ai_meta WHERE matched_rule_id = ?`, saved.ID)
			if err != nil {
				return SaveRuleResult{}, err
			}
			var staleIDs []string
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					_ = rows.Close()
					return SaveRuleResult{}, err
				}
				if _, ok := affected[id]; !ok {
					staleIDs = append(staleIDs, id)
				}
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return SaveRuleResult{}, err
			}
			_ = rows.Close()
			for _, id := range staleIDs {
				if err := clearRuleDecisionMetaExec(tx, "message_id = ? AND matched_rule_id = ?", id, saved.ID); err != nil {
					return SaveRuleResult{}, err
				}
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return SaveRuleResult{}, err
	}
	return result, nil
}

func (s *MailStore) DeleteClassificationRuleRecord(ruleID string, restoreMetas []MessageAIMeta) error {
	ruleID = strings.TrimSpace(ruleID)
	if ruleID == "" {
		return errors.New("缺少规则 ID")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	existing, err := getClassificationRuleByIDQuery(tx, ruleID)
	if err != nil {
		return err
	}
	if existing == nil {
		return errors.New("规则不存在或已被删除")
	}
	if _, err := tx.Exec(`DELETE FROM classification_rules WHERE id = ?`, ruleID); err != nil {
		return err
	}
	if len(restoreMetas) > 0 {
		for _, meta := range restoreMetas {
			if err := restoreMessageAIMetaExec(tx, meta); err != nil {
				return err
			}
		}
	} else {
		affected, err := metaMessageIDsByMatchedRuleQuery(tx, ruleID)
		if err != nil {
			return err
		}
		if err := clearRuleDecisionMetaExec(tx, "matched_rule_id = ?", ruleID); err != nil {
			return err
		}
		// 删除高优先级规则后即时回落到仍启用的次优先级规则（如域名折叠），避免邮件暂时变回未分类。
		if err := applyFallbackRulesForMessageIDsTx(tx, affected, time.Now().UnixMilli()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *MailStore) ToggleClassificationRuleRecord(ruleID string, enabled bool) error {
	ruleID = strings.TrimSpace(ruleID)
	if ruleID == "" {
		return errors.New("缺少规则 ID")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	existing, err := getClassificationRuleByIDQuery(tx, ruleID)
	if err != nil {
		return err
	}
	if existing == nil {
		return errors.New("规则不存在或已被删除")
	}
	now := time.Now().UnixMilli()
	if _, err := tx.Exec(`UPDATE classification_rules SET enabled = ?, updated_at = ? WHERE id = ?`,
		boolToInt(enabled), now, ruleID); err != nil {
		return err
	}
	existing.Enabled = enabled
	existing.UpdatedAt = now

	if !enabled {
		affected, err := metaMessageIDsByMatchedRuleQuery(tx, ruleID)
		if err != nil {
			return err
		}
		if err := clearRuleDecisionMetaExec(tx, "matched_rule_id = ?", ruleID); err != nil {
			return err
		}
		if err := applyFallbackRulesForMessageIDsTx(tx, affected, now); err != nil {
			return err
		}
	} else {
		allRules, err := listClassificationRulesQuery(tx, "")
		if err != nil {
			return err
		}
		candidates, err := ruleCandidateSummaryQuery(tx, *existing)
		if err != nil {
			return err
		}
		for _, msg := range candidates {
			if winner, ok := matchClassificationRule(allRules, msg); ok && winner.ID == ruleID {
				if err := upsertMessageAIMetaExec(tx, buildRuleAIMeta(msg, winner, now)); err != nil {
					return err
				}
			}
		}
	}
	return tx.Commit()
}

func (s *MailStore) ReapplyClassificationRulesRecord(accountID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	allRules, err := listClassificationRulesQuery(tx, "")
	if err != nil {
		return 0, err
	}
	candidates, err := allReapplyCandidateSummariesQuery(tx, accountID)
	if err != nil {
		return 0, err
	}
	now := time.Now().UnixMilli()
	matchedIDs := make(map[string]struct{})
	for _, msg := range candidates {
		winner, ok := matchClassificationRule(allRules, msg)
		if !ok {
			continue
		}
		if err := upsertMessageAIMetaExec(tx, buildRuleAIMeta(msg, winner, now)); err != nil {
			return 0, err
		}
		matchedIDs[msg.ID] = struct{}{}
	}

	// 清理不再命中任何启用规则的旧 rule_* 判定（保留摘要字段）。
	scopeAccount := strings.TrimSpace(accountID)
	rows, err := tx.Query(`
SELECT meta.message_id, m.account_id FROM message_ai_meta meta
JOIN messages m ON m.id = meta.message_id
JOIN folders f ON f.id = m.folder_id
WHERE meta.decision_source LIKE 'rule_%'
	AND m.source != 'remote-search'
	AND m.local_archived = 0
	AND f.folder_type NOT IN ('sent', 'drafts', 'deleted', 'junk')`)
	if err != nil {
		return 0, err
	}
	var stale []string
	for rows.Next() {
		var id, msgAccountID string
		if err := rows.Scan(&id, &msgAccountID); err != nil {
			_ = rows.Close()
			return 0, err
		}
		if scopeAccount != "" && scopeAccount != "all" && msgAccountID != scopeAccount {
			continue
		}
		if _, ok := matchedIDs[id]; !ok {
			stale = append(stale, id)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	_ = rows.Close()
	for _, id := range stale {
		if err := clearRuleDecisionMetaExec(tx, "message_id = ? AND decision_source LIKE 'rule_%'", id); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(matchedIDs), nil
}

// ---- MailService IPC 入口 ----

// ListClassificationRules 返回本地确定性分类规则（accountID 为空或 all 时返回全部；否则含全局规则）。
func (s *MailService) ListClassificationRules(accountID string) ([]ClassificationRule, error) {
	store, err := s.ensureStore()
	if err != nil {
		return nil, err
	}
	return store.ListClassificationRules(accountID)
}

// SaveClassificationRule 新增/覆盖规则并在同一事务内即时套用到本地匹配邮件（0ms、零 Token）。
func (s *MailService) SaveClassificationRule(input SaveClassificationRuleInput) (SaveRuleResult, error) {
	store, err := s.ensureStore()
	if err != nil {
		return SaveRuleResult{}, err
	}
	result, err := store.SaveClassificationRuleRecord(input)
	if err != nil {
		return SaveRuleResult{}, err
	}
	s.emitMailUpdated("ai-rules")
	s.notifyMenuBarSync()
	return result, nil
}

// DeleteClassificationRule 删除规则并清除其分类判定（保留单封摘要）；撤销时按 restoreMetas 还原快照。
func (s *MailService) DeleteClassificationRule(ruleID string, restoreMetas []MessageAIMeta) error {
	store, err := s.ensureStore()
	if err != nil {
		return err
	}
	if err := store.DeleteClassificationRuleRecord(ruleID, restoreMetas); err != nil {
		return err
	}
	s.emitMailUpdated("ai-rules")
	s.notifyMenuBarSync()
	return nil
}

// ToggleClassificationRule 启用/停用规则，并即时清理或重新套用匹配邮件的分类判定。
func (s *MailService) ToggleClassificationRule(ruleID string, enabled bool) error {
	store, err := s.ensureStore()
	if err != nil {
		return err
	}
	if err := store.ToggleClassificationRuleRecord(ruleID, enabled); err != nil {
		return err
	}
	s.emitMailUpdated("ai-rules")
	s.notifyMenuBarSync()
	return nil
}

// ReapplyClassificationRules 纯本地 0ms 重套全部启用规则，返回命中邮件数量。
func (s *MailService) ReapplyClassificationRules(accountID string) (int, error) {
	store, err := s.ensureStore()
	if err != nil {
		return 0, err
	}
	count, err := store.ReapplyClassificationRulesRecord(accountID)
	if err != nil {
		return 0, err
	}
	s.emitMailUpdated("ai-rules")
	s.notifyMenuBarSync()
	return count, nil
}
