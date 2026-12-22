package main

import (
	"database/sql"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"
)

const (
	defaultRetrievalLimit   = 40
	maxRetrievalLimit       = 200
	maxSeatsPerConversation = 3
	ftsCandidateLimitMin    = 40
	ftsMaxQueryTokens       = 16
)

// MailRetrievalCandidate 表示本地双路混合召回的一条候选邮件。
type MailRetrievalCandidate struct {
	Message      MessageSummary `json:"message"`
	Score        float64        `json:"score"`
	MatchSources []string       `json:"matchSources,omitempty"` // fts5 | metadata
}

// MailRetrievalResult 是纯本地双路混合召回的完整结果，供后续 ⌘K 与 RAG 问答复用。
type MailRetrievalResult struct {
	Query                  StructuredQuery          `json:"query"`
	Candidates             []MailRetrievalCandidate `json:"candidates"`
	FilteredSensitiveCount int                      `json:"filteredSensitiveCount"`
	Warnings               []string                 `json:"warnings,omitempty"`
}

type retrievalCandidate struct {
	msg           MessageSummary
	bodyText      string
	sensitiveFlag bool
	isVIP         bool
	matchFTS      bool
	matchMetadata bool
	ftsRank       float64
	score         float64
}

const retrievalMessageColumns = `
	m.id, m.account_id, m.folder_id, m.remote_id, m.eas_remote_id, m.conversation_id, m.conversation_guid, m.internet_message_id,
	m.subject, m.sender_name, m.sender_email, m.to_json, m.cc_json, m.received_at,
	m.body_preview, m.is_read, m.has_attachments, m.local_starred, m.flag_status, m.importance, m.last_verb, m.categories_json, m.meeting_json, m.local_archived,
	m.local_snoozed_until, m.body_cached, (m.eas_remote_id != '') AS has_eas_identity, m.read_state_revision, m.source,
	COALESCE(b.body_text, ''), COALESCE(am.sensitive_hr, 0), COALESCE(am.decision_source, '')`

// RetrieveLocalMailCandidates 执行纯本地双路混合召回：
//  1. 路径 1：FTS5 精确词元召回（仅 ASCII/数字、长度 ≥ 2 的安全词元，bm25 得分）；
//  2. 路径 2：中文短词/子串/结构化 LIKE（复用结构化搜索条件，排除 bcc_json）；
//  3. 融合重排：命中权重 + BM25 归一化 + 时效衰减 + 状态加分，同会话默认最多占 3 席；
//  4. 安全边界：绝不调用任何远端协议；默认排除敏感人事邮件并返回 filteredSensitiveCount。
func (s *MailStore) RetrieveLocalMailCandidates(accountID, rawQuery string, limit int) (MailRetrievalResult, error) {
	return s.retrieveLocalMailCandidatesAt(accountID, rawQuery, limit, time.Now())
}

func (s *MailStore) retrieveLocalMailCandidatesAt(accountID, rawQuery string, limit int, now time.Time) (MailRetrievalResult, error) {
	query := strings.TrimSpace(rawQuery)
	if limit <= 0 || limit > maxRetrievalLimit {
		limit = defaultRetrievalLimit
	}
	parsed := parseStructuredSearchQueryAt(query, now)
	result := MailRetrievalResult{
		Query:      parsed,
		Candidates: []MailRetrievalCandidate{},
		Warnings:   parsed.Warnings,
	}
	if query == "" {
		return result, nil
	}
	recallLimit := limit * 4
	if recallLimit < ftsCandidateLimitMin {
		recallLimit = ftsCandidateLimitMin
	}
	if recallLimit > maxRetrievalLimit {
		recallLimit = maxRetrievalLimit
	}

	ftsMatch := ""
	if tokens := extractFTSSearchTokens(parsed); len(tokens) > 0 {
		ftsMatch = buildFTSSearchMatchExpression(tokens)
	}
	basePredicate, baseArgs := buildStructuredSearchPredicate(parsed, structuredPredicateOptions{
		IncludeKeywords:    false,
		IncludeExcluded:    true,
		ExcludeDeletedJunk: true,
	})
	likePredicate, likeArgs := buildStructuredSearchPredicate(parsed, structuredPredicateOptions{
		IncludeKeywords:    true,
		IncludeExcluded:    true,
		ExcludeDeletedJunk: true,
	})

	s.mu.Lock()
	candidates := make(map[string]*retrievalCandidate)
	if err := s.queryRetrievalCandidates(accountID, likePredicate, likeArgs, recallLimit, "", false, candidates); err != nil {
		s.mu.Unlock()
		return MailRetrievalResult{}, err
	}
	if ftsMatch != "" {
		if err := s.queryRetrievalCandidates(accountID, basePredicate, baseArgs, recallLimit, ftsMatch, true, candidates); err != nil {
			s.mu.Unlock()
			return MailRetrievalResult{}, err
		}
	}
	s.mu.Unlock()

	ordered := scoreRetrievalCandidates(candidates, parsed, now)
	selected, filteredSensitive := finalizeRetrievalCandidates(ordered, limit)
	result.Candidates = selected
	result.FilteredSensitiveCount = filteredSensitive
	return result, nil
}

func (s *MailStore) queryRetrievalCandidates(accountID, predicate string, predicateArgs []any, limit int, ftsMatch string, withFTS bool, out map[string]*retrievalCandidate) error {
	selectClause := "SELECT " + retrievalMessageColumns
	fromClause := `
FROM messages m
JOIN folders f ON f.id = m.folder_id
LEFT JOIN message_bodies b ON b.message_id = m.id
LEFT JOIN message_ai_meta am ON am.message_id = m.id
JOIN accounts a ON a.id = m.account_id`
	orderClause := "ORDER BY m.received_at DESC"
	if withFTS {
		selectClause += ", bm25(messages_fts, 0.0, 0.0, 4.0, 2.0, 2.0, 1.0, 1.0) AS fts_rank"
		fromClause = `
FROM messages_fts
JOIN messages m ON m.id = messages_fts.message_id
JOIN folders f ON f.id = m.folder_id
LEFT JOIN message_bodies b ON b.message_id = m.id
LEFT JOIN message_ai_meta am ON am.message_id = m.id
JOIN accounts a ON a.id = m.account_id`
		orderClause = "ORDER BY fts_rank ASC"
	}
	whereParts := make([]string, 0, 3)
	args := make([]any, 0, len(predicateArgs)+4)
	if withFTS {
		whereParts = append(whereParts, "messages_fts MATCH ?")
		args = append(args, ftsMatch)
	}
	trimmedAccount := strings.TrimSpace(accountID)
	if trimmedAccount != "" && trimmedAccount != "all" {
		whereParts = append(whereParts, "m.account_id = ?")
		args = append(args, trimmedAccount)
	} else {
		whereParts = append(whereParts, "a.paused = 0")
	}
	whereParts = append(whereParts, "("+predicate+")")
	args = append(args, predicateArgs...)
	args = append(args, limit)

	query := selectClause + fromClause + "\nWHERE " + strings.Join(whereParts, " AND ") + "\n" + orderClause + "\nLIMIT ?"
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	return scanRetrievalRows(rows, withFTS, out)
}

func scanRetrievalRows(rows *sql.Rows, withFTS bool, out map[string]*retrievalCandidate) error {
	for rows.Next() {
		var c retrievalCandidate
		var toJSON, ccJSON, catsJSON, meetingJSON, source, decisionSource string
		var isRead, hasAtt, starred, archived, bodyCached, hasEASIdentity, sensitive int
		dest := []any{
			&c.msg.ID, &c.msg.AccountID, &c.msg.FolderID, &c.msg.RemoteID, &c.msg.EASRemoteID,
			&c.msg.ConversationID, &c.msg.ConversationGUID, &c.msg.InternetMessageID,
			&c.msg.Subject, &c.msg.SenderName, &c.msg.SenderEmail, &toJSON, &ccJSON, &c.msg.ReceivedAt,
			&c.msg.BodyPreview, &isRead, &hasAtt, &starred, &c.msg.FlagStatus, &c.msg.Importance, &c.msg.LastVerb,
			&catsJSON, &meetingJSON, &archived, &c.msg.LocalSnoozedUntil, &bodyCached, &hasEASIdentity,
			&c.msg.ReadStateRevision, &source, &c.bodyText, &sensitive, &decisionSource,
		}
		var rank float64
		if withFTS {
			dest = append(dest, &rank)
		}
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		c.sensitiveFlag = sensitive != 0
		c.isVIP = decisionSource == DecisionSourceRuleVIP
		_ = json.Unmarshal([]byte(toJSON), &c.msg.To)
		_ = json.Unmarshal([]byte(ccJSON), &c.msg.Cc)
		_ = json.Unmarshal([]byte(catsJSON), &c.msg.Categories)
		if strings.TrimSpace(meetingJSON) != "" {
			var mt MeetingInfo
			if json.Unmarshal([]byte(meetingJSON), &mt) == nil && mt.MessageType != "" {
				c.msg.Meeting = &mt
			}
		}
		c.msg.To = nonNilAddresses(c.msg.To)
		c.msg.IsRead = isRead != 0
		c.msg.HasAttachments = hasAtt != 0
		c.msg.LocalStarred = starred != 0
		c.msg.LocalArchived = archived != 0
		c.msg.BodyCached = bodyCached != 0
		c.msg.HasEASIdentity = hasEASIdentity != 0
		if strings.TrimSpace(source) == "" {
			source = "local"
		}
		c.msg.Source = source
		c.matchFTS = withFTS
		c.matchMetadata = !withFTS
		c.ftsRank = rank
		if existing, ok := out[c.msg.ID]; ok {
			existing.matchFTS = existing.matchFTS || c.matchFTS
			existing.matchMetadata = existing.matchMetadata || c.matchMetadata
			if withFTS {
				existing.ftsRank = rank
			}
			continue
		}
		copied := c
		out[c.msg.ID] = &copied
	}
	return rows.Err()
}

func scoreRetrievalCandidates(candidates map[string]*retrievalCandidate, parsed StructuredQuery, now time.Time) []*retrievalCandidate {
	ordered := make([]*retrievalCandidate, 0, len(candidates))
	for _, c := range candidates {
		c.score = retrievalCandidateScore(c, parsed, now)
		ordered = append(ordered, c)
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].score != ordered[j].score {
			return ordered[i].score > ordered[j].score
		}
		if ordered[i].msg.ReceivedAt != ordered[j].msg.ReceivedAt {
			return ordered[i].msg.ReceivedAt > ordered[j].msg.ReceivedAt
		}
		return ordered[i].msg.ID < ordered[j].msg.ID
	})
	return ordered
}

// retrievalCandidateScore 实现轻量确定性打分（无向量库）：
// 命中权重（标题 4 / 发件人 2 / 摘要与正文 1）+ FTS BM25 归一化加分
// + 时效衰减（近 7 天 +1.5 / 近 30 天 +0.8）+ 状态加分（星标/VIP +0.5）。
func retrievalCandidateScore(c *retrievalCandidate, parsed StructuredQuery, now time.Time) float64 {
	score := retrievalFieldScore(c.msg, c.bodyText, parsed)
	if c.matchFTS {
		// bm25 返回负值且越负越相关，用 1/(1+|bm25|) 归一化到 (0,1]。
		score += 1.0 / (1.0 + math.Abs(c.ftsRank))
	}
	if c.msg.ReceivedAt > 0 {
		age := now.Sub(time.UnixMilli(c.msg.ReceivedAt))
		switch {
		case age <= 7*24*time.Hour:
			score += 1.5
		case age <= 30*24*time.Hour:
			score += 0.8
		}
	}
	if c.msg.LocalStarred || c.isVIP {
		// 星标与本机 VIP 规则共用同一状态加分口径。
		score += 0.5
	}
	return score
}

func retrievalFieldScore(m MessageSummary, bodyText string, q StructuredQuery) float64 {
	score := 0.0
	for _, term := range q.Keywords {
		score += bestTermFieldWeight(m, bodyText, term)
	}
	for _, term := range q.Phrases {
		score += bestTermFieldWeight(m, bodyText, term)
	}
	for _, term := range q.Subject {
		if containsFold(m.Subject, term) {
			score += 4
		}
	}
	for _, term := range q.From {
		if containsFold(m.SenderName, term) || containsFold(m.SenderEmail, term) {
			score += 2
		}
	}
	for _, term := range q.To {
		if recipientContainsFold(m, term) {
			score += 1
		}
	}
	return score
}

func bestTermFieldWeight(m MessageSummary, bodyText, term string) float64 {
	if containsFold(m.Subject, term) {
		return 4
	}
	if containsFold(m.SenderName, term) || containsFold(m.SenderEmail, term) {
		return 2
	}
	if containsFold(m.BodyPreview, term) || containsFold(bodyText, term) {
		return 1
	}
	if recipientContainsFold(m, term) {
		return 1
	}
	return 0
}

func recipientContainsFold(m MessageSummary, term string) bool {
	for _, addr := range m.To {
		if containsFold(addr.Name, term) || containsFold(addr.Email, term) {
			return true
		}
	}
	for _, addr := range m.Cc {
		if containsFold(addr.Name, term) || containsFold(addr.Email, term) {
			return true
		}
	}
	return false
}

func containsFold(haystack, needle string) bool {
	needle = strings.TrimSpace(needle)
	if needle == "" {
		return false
	}
	return strings.Contains(strings.ToLower(haystack), strings.ToLower(needle))
}

// finalizeRetrievalCandidates 先统计并剔除敏感人事邮件，再按同会话席位上限截取最终候选。
func finalizeRetrievalCandidates(ordered []*retrievalCandidate, limit int) ([]MailRetrievalCandidate, int) {
	selected := make([]MailRetrievalCandidate, 0, limit)
	filteredSensitive := 0
	sensitive := make([]bool, len(ordered))
	for i, c := range ordered {
		if c.sensitiveFlag || isSensitiveHRMessage(c.msg, c.bodyText) {
			sensitive[i] = true
			filteredSensitive++
		}
	}
	seats := make(map[string]int, len(ordered))
	for i, c := range ordered {
		if sensitive[i] {
			continue
		}
		key := conversationSeatKey(c.msg)
		if seats[key] >= maxSeatsPerConversation {
			continue
		}
		seats[key]++
		sources := make([]string, 0, 2)
		if c.matchFTS {
			sources = append(sources, "fts5")
		}
		if c.matchMetadata {
			sources = append(sources, "metadata")
		}
		selected = append(selected, MailRetrievalCandidate{
			Message:      c.msg,
			Score:        c.score,
			MatchSources: sources,
		})
		if len(selected) >= limit {
			break
		}
	}
	return selected, filteredSensitive
}

func conversationSeatKey(m MessageSummary) string {
	if guid := strings.TrimSpace(m.ConversationGUID); guid != "" {
		return "guid:" + strings.ToLower(guid)
	}
	if cid := strings.TrimSpace(m.ConversationID); cid != "" {
		return "cid:" + strings.ToLower(cid)
	}
	return "msg:" + m.ID
}

// extractFTSSearchTokens 只保留 ASCII 字母/数字且长度 ≥ 2 的词元，
// 天然剥离 FTS5 语法元字符 `" * ^ ( ) : -`，避免构造出非法 MATCH 表达式。
func extractFTSSearchTokens(q StructuredQuery) []string {
	terms := make([]string, 0, len(q.Keywords)+len(q.Phrases))
	terms = append(terms, q.Keywords...)
	terms = append(terms, q.Phrases...)
	seen := make(map[string]struct{})
	tokens := make([]string, 0, 4)
	for _, term := range terms {
		// 邮箱/邮箱前缀由元数据地址边界 LIKE 精确处理，不拆成 example/com 等泛词进入 FTS 误命中。
		if emailLikeSearchQuery(term) {
			continue
		}
		term = strings.ToLower(term)
		var b strings.Builder
		flush := func() {
			if b.Len() < 2 {
				b.Reset()
				return
			}
			token := b.String()
			b.Reset()
			if _, ok := seen[token]; ok {
				return
			}
			seen[token] = struct{}{}
			tokens = append(tokens, token)
		}
		for i := 0; i < len(term); i++ {
			c := term[i]
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
				b.WriteByte(c)
			} else {
				flush()
			}
		}
		flush()
		if len(tokens) >= ftsMaxQueryTokens {
			break
		}
	}
	if len(tokens) > ftsMaxQueryTokens {
		tokens = tokens[:ftsMaxQueryTokens]
	}
	return tokens
}

func buildFTSSearchMatchExpression(tokens []string) string {
	quoted := make([]string, 0, len(tokens))
	for _, token := range tokens {
		if token == "" {
			continue
		}
		quoted = append(quoted, `"`+token+`"`)
	}
	return strings.Join(quoted, " OR ")
}
