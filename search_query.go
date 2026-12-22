package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// structuredDateRelativeRe 匹配 after:7d / before:30d 这样的相对时间语法。
var structuredDateRelativeRe = regexp.MustCompile(`^(\d{1,4})([dwh])$`)

// StructuredQuery 是单源结构化搜索语法的解析结果：前端只负责提示与快捷芯片，
// 真正的语义与 SQL 映射统一由 Go 后端生成，避免前后端规则漂移。
type StructuredQuery struct {
	Raw           string   `json:"raw"`
	Keywords      []string `json:"keywords,omitempty"`
	Phrases       []string `json:"phrases,omitempty"`
	Excluded      []string `json:"excluded,omitempty"`
	From          []string `json:"from,omitempty"`
	To            []string `json:"to,omitempty"`
	Subject       []string `json:"subject,omitempty"`
	HasAttachment bool     `json:"hasAttachment,omitempty"`
	IsUnread      *bool    `json:"isUnread,omitempty"`
	IsStarred     bool     `json:"isStarred,omitempty"`
	IsArchived    bool     `json:"isArchived,omitempty"`
	IsSnoozed     bool     `json:"isSnoozed,omitempty"`
	IsVIP         bool     `json:"isVip,omitempty"`
	Folders       []string `json:"folders,omitempty"`
	After         int64    `json:"after,omitempty"`
	Before        int64    `json:"before,omitempty"`
	Warnings      []string `json:"warnings,omitempty"`
}

// FreeText 返回可交给远端检索/IMAP 的纯关键词文本（不含语法修饰符与过滤条件）。
func (q StructuredQuery) FreeText() string {
	parts := make([]string, 0, len(q.Keywords)+len(q.Phrases))
	for _, kw := range q.Keywords {
		if kw = strings.TrimSpace(kw); kw != "" {
			parts = append(parts, kw)
		}
	}
	for _, phrase := range q.Phrases {
		phrase = strings.TrimSpace(phrase)
		if phrase == "" {
			continue
		}
		if strings.ContainsAny(phrase, " \t\r\n") {
			parts = append(parts, `"`+phrase+`"`)
		} else {
			parts = append(parts, phrase)
		}
	}
	return strings.Join(parts, " ")
}

// HasStructuredFilters 判断查询是否包含任意结构化过滤条件。
func (q StructuredQuery) HasStructuredFilters() bool {
	return len(q.From) > 0 || len(q.To) > 0 || len(q.Subject) > 0 ||
		q.HasAttachment || q.IsUnread != nil || q.IsStarred || q.IsArchived || q.IsSnoozed || q.IsVIP ||
		len(q.Folders) > 0 || q.After > 0 || q.Before > 0
}

func (q *StructuredQuery) addWarning(message string) {
	message = strings.TrimSpace(message)
	if message == "" {
		return
	}
	for _, existing := range q.Warnings {
		if existing == message {
			return
		}
	}
	q.Warnings = append(q.Warnings, message)
}

type searchQueryToken struct {
	text         string
	startsQuoted bool
	quoted       bool
	excluded     bool
}

// tokenizeSearchQuery 按空白切分查询，同时保留双引号/中文引号内的短语与前置 - 排除标记。
func tokenizeSearchQuery(raw string) []searchQueryToken {
	runes := []rune(raw)
	var tokens []searchQueryToken
	i := 0
	for i < len(runes) {
		for i < len(runes) && unicode.IsSpace(runes[i]) {
			i++
		}
		if i >= len(runes) {
			break
		}
		tok := searchQueryToken{}
		if runes[i] == '-' && i+1 < len(runes) && !unicode.IsSpace(runes[i+1]) {
			tok.excluded = true
			i++
		}
		var b strings.Builder
		first := true
		quoteEnd := rune(0)
		for i < len(runes) {
			r := runes[i]
			if quoteEnd != 0 {
				if r == quoteEnd {
					quoteEnd = 0
					i++
					continue
				}
				b.WriteRune(r)
				i++
				continue
			}
			if unicode.IsSpace(r) {
				break
			}
			if r == '"' || r == '“' || r == '”' {
				if first {
					tok.startsQuoted = true
				}
				tok.quoted = true
				quoteEnd = '"'
				if r == '“' {
					quoteEnd = '”'
				}
				i++
				first = false
				continue
			}
			b.WriteRune(r)
			i++
			first = false
		}
		if text := strings.TrimSpace(b.String()); text != "" {
			tok.text = text
			tokens = append(tokens, tok)
		}
	}
	return tokens
}

func isSearchPrefixName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')) {
			return false
		}
	}
	return true
}

func isKnownSearchPrefix(prefix string) bool {
	switch prefix {
	case "from", "to", "subject", "has", "is", "in", "after", "before":
		return true
	default:
		return false
	}
}

func splitSearchPrefix(text string) (prefix, value string, ok bool) {
	idx := strings.IndexByte(text, ':')
	if idx <= 0 {
		return "", "", false
	}
	prefix = text[:idx]
	if !isSearchPrefixName(prefix) {
		return "", "", false
	}
	return strings.ToLower(prefix), text[idx+1:], true
}

func canonicalSearchFolder(value string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "inbox":
		return "inbox", true
	case "sent":
		return "sent", true
	case "draft", "drafts":
		return "drafts", true
	case "archive", "archived":
		return "archive", true
	case "junk", "spam":
		return "junk", true
	case "deleted", "trash":
		return "deleted", true
	case "custom":
		return "custom", true
	default:
		return "", false
	}
}

// parseStructuredDateValue 把相对时间（7d/24h/2w）或本地时区零点日期换算为 Unix 毫秒。
func parseStructuredDateValue(value string, now time.Time) (int64, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	if m := structuredDateRelativeRe.FindStringSubmatch(strings.ToLower(value)); m != nil {
		n, err := strconv.Atoi(m[1])
		if err != nil || n <= 0 {
			return 0, false
		}
		switch m[2] {
		case "d":
			return now.Add(-time.Duration(n) * 24 * time.Hour).UnixMilli(), true
		case "w":
			return now.Add(-time.Duration(n) * 7 * 24 * time.Hour).UnixMilli(), true
		case "h":
			return now.Add(-time.Duration(n) * time.Hour).UnixMilli(), true
		}
	}
	for _, layout := range []string{"2006-01-02", "2006/01/02"} {
		if t, err := time.ParseInLocation(layout, value, time.Local); err == nil {
			return t.UnixMilli(), true
		}
	}
	return 0, false
}

func boolPointer(v bool) *bool { return &v }

func appendUniqueString(list []string, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return list
	}
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}

func parseStructuredSearchQuery(raw string) StructuredQuery {
	return parseStructuredSearchQueryAt(raw, time.Now())
}

func parseStructuredSearchQueryAt(raw string, now time.Time) StructuredQuery {
	q := StructuredQuery{Raw: strings.TrimSpace(raw)}
	if q.Raw == "" {
		return q
	}
	tokens := tokenizeSearchQuery(q.Raw)
	for _, tok := range tokens {
		prefix, value, hasPrefix := splitSearchPrefix(tok.text)
		if hasPrefix && !tok.startsQuoted {
			if tok.excluded {
				if isKnownSearchPrefix(prefix) {
					q.addWarning(fmt.Sprintf("暂不支持排除过滤条件 -%s:，已忽略", prefix))
					continue
				}
				q.Excluded = appendUniqueString(q.Excluded, tok.text)
				continue
			}
			if isKnownSearchPrefix(prefix) {
				parseStructuredSearchToken(&q, prefix, strings.TrimSpace(value), tok.text, now)
				continue
			}
			// URL 等带冒号的普通文本不报未知语法警示，但同样按普通关键词处理。
			if !strings.HasPrefix(value, "//") {
				q.addWarning(fmt.Sprintf("未识别的搜索语法 %s:，已作为普通关键词处理", prefix))
			}
			q.Keywords = appendUniqueString(q.Keywords, tok.text)
			continue
		}
		if tok.excluded {
			q.Excluded = appendUniqueString(q.Excluded, tok.text)
			continue
		}
		if tok.quoted || tok.startsQuoted {
			q.Phrases = appendUniqueString(q.Phrases, tok.text)
			continue
		}
		q.Keywords = appendUniqueString(q.Keywords, tok.text)
	}
	return q
}

func parseStructuredSearchToken(q *StructuredQuery, prefix, value, rawToken string, now time.Time) {
	if value == "" {
		q.addWarning(fmt.Sprintf("%s: 缺少匹配内容，已忽略", prefix))
		return
	}
	switch prefix {
	case "from":
		q.From = appendUniqueString(q.From, value)
	case "to":
		q.To = appendUniqueString(q.To, value)
	case "subject":
		q.Subject = appendUniqueString(q.Subject, value)
	case "has":
		if strings.EqualFold(value, "attachment") || strings.EqualFold(value, "attachments") || value == "附件" {
			q.HasAttachment = true
			return
		}
		q.addWarning(fmt.Sprintf("未识别的 has: 取值 %q，已作为普通关键词处理", value))
		q.Keywords = appendUniqueString(q.Keywords, rawToken)
	case "is":
		switch strings.ToLower(value) {
		case "unread":
			q.setUnreadFilter(true)
		case "read":
			q.setUnreadFilter(false)
		case "starred":
			q.IsStarred = true
		case "archived":
			q.IsArchived = true
		case "snoozed":
			q.IsSnoozed = true
		case "vip":
			// 兼容占位：PR-S3-1 的 VIP 规则尚未合入时先保留语法解析，
			// 不创建 VIP 相关表或列；SQL 层以 1 = 0 占位，避免误把全部邮件当 VIP。
			q.IsVIP = true
			q.addWarning("is:vip 依赖 VIP 规则（PR-S3-1），当前版本尚未启用，暂无匹配结果")
		default:
			q.addWarning(fmt.Sprintf("未识别的 is: 取值 %q，已作为普通关键词处理", value))
			q.Keywords = appendUniqueString(q.Keywords, rawToken)
		}
	case "in":
		folder, ok := canonicalSearchFolder(value)
		if !ok {
			q.addWarning(fmt.Sprintf("未识别的 in: 目录 %q，已作为普通关键词处理", value))
			q.Keywords = appendUniqueString(q.Keywords, rawToken)
			return
		}
		q.Folders = appendUniqueString(q.Folders, folder)
	case "after", "before":
		ts, ok := parseStructuredDateValue(value, now)
		if !ok {
			q.addWarning(fmt.Sprintf("无法解析 %s:%s 的时间，已作为普通关键词处理", prefix, value))
			q.Keywords = appendUniqueString(q.Keywords, rawToken)
			return
		}
		if prefix == "after" {
			if q.After == 0 || ts > q.After {
				q.After = ts
			}
		} else if q.Before == 0 || ts < q.Before {
			q.Before = ts
		}
	}
}

func (q *StructuredQuery) setUnreadFilter(unread bool) {
	if q.IsUnread != nil && *q.IsUnread != unread {
		q.addWarning("is:unread 与 is:read 冲突，已以后出现的条件为准")
	}
	q.IsUnread = boolPointer(unread)
}

// ---- 结构化搜索到 SQLite 条件的单源映射 ----

// emailLikeSearchQuery 判断查询词是不是邮箱或邮箱前缀。这类词按地址边界匹配，避免 li@ 命中 ali@。
func emailLikeSearchQuery(q string) bool {
	if strings.ContainsAny(q, " \t\r\n") {
		return false
	}
	return strings.IndexByte(q, '@') > 0
}

func escapeLikePattern(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\\' || r == '%' || r == '_' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func likeSubstringPattern(s string) string {
	return "%" + escapeLikePattern(s) + "%"
}

// emailBoundaryPatterns 构造邮箱地址边界 LIKE：字段开头，或引号、尖括号、空白和分隔符之后。
func emailBoundaryPatterns(query string) []string {
	escaped := escapeLikePattern(query)
	return []string{
		escaped + "%",
		"%\"" + escaped + "%",
		"%<" + escaped + "%",
		"% " + escaped + "%",
		"%," + escaped + "%",
		"%;" + escaped + "%",
		"%(" + escaped + "%",
		"%:" + escaped + "%",
		"%\n" + escaped + "%",
		"%\t" + escaped + "%",
	}
}

// keywordSearchColumns 刻意不包含 b.bcc_json：密送人不得成为关键词枚举侧信道。
var keywordSearchColumns = []string{
	"m.subject",
	"m.sender_name",
	"m.sender_email",
	"m.to_json",
	"m.cc_json",
	"m.body_preview",
	"COALESCE(b.body_text, '')",
}

func matchColumnsCondition(cols []string, value string) (string, []any) {
	var parts []string
	var args []any
	if emailLikeSearchQuery(value) {
		patterns := emailBoundaryPatterns(value)
		for _, col := range cols {
			for _, pattern := range patterns {
				parts = append(parts, col+` LIKE ? ESCAPE '\'`)
				args = append(args, pattern)
			}
		}
	} else {
		pattern := likeSubstringPattern(value)
		for _, col := range cols {
			parts = append(parts, col+` LIKE ? ESCAPE '\'`)
			args = append(args, pattern)
		}
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

func keywordSearchCondition(term string) (string, []any) {
	return matchColumnsCondition(keywordSearchColumns, term)
}

func fromSearchCondition(value string) (string, []any) {
	return matchColumnsCondition([]string{"m.sender_name", "m.sender_email"}, value)
}

// toSearchCondition 只匹配收件人与抄送，刻意排除 bcc_json。
func toSearchCondition(value string) (string, []any) {
	return matchColumnsCondition([]string{"m.to_json", "m.cc_json"}, value)
}

type structuredPredicateOptions struct {
	// IncludeKeywords 控制是否把关键词与引号短语编译为子串匹配条件。
	IncludeKeywords bool
	// IncludeExcluded 控制是否把 -排除词 编译为 NOT 条件。
	IncludeExcluded bool
	// ExcludeDeletedJunk 默认排除废纸篓与垃圾邮件目录，除非显式 in:deleted / in:junk。
	ExcludeDeletedJunk bool
}

func queryExplicitlyIncludesFolder(q StructuredQuery, folder string) bool {
	for _, existing := range q.Folders {
		if existing == folder {
			return true
		}
	}
	return false
}

// buildStructuredSearchPredicate 将 StructuredQuery 编译为参数化 WHERE 条件（所有用户输入均为 ? 绑定）。
// 调用方查询需提供 m（messages）、f（folders）、b（LEFT JOIN message_bodies）三个别名。
func buildStructuredSearchPredicate(q StructuredQuery, opts structuredPredicateOptions) (string, []any) {
	var conditions []string
	var args []any
	add := func(cond string, condArgs ...any) {
		conditions = append(conditions, cond)
		args = append(args, condArgs...)
	}
	if opts.IncludeKeywords {
		for _, kw := range q.Keywords {
			c, a := keywordSearchCondition(kw)
			add(c, a...)
		}
		for _, phrase := range q.Phrases {
			c, a := keywordSearchCondition(phrase)
			add(c, a...)
		}
	}
	if opts.IncludeExcluded {
		for _, excluded := range q.Excluded {
			c, a := keywordSearchCondition(excluded)
			add("NOT "+c, a...)
		}
	}
	for _, value := range q.From {
		c, a := fromSearchCondition(value)
		add(c, a...)
	}
	for _, value := range q.To {
		c, a := toSearchCondition(value)
		add(c, a...)
	}
	for _, value := range q.Subject {
		add(`m.subject LIKE ? ESCAPE '\'`, likeSubstringPattern(value))
	}
	if q.HasAttachment {
		add("m.has_attachments = 1")
	}
	if q.IsUnread != nil {
		if *q.IsUnread {
			add("m.is_read = 0")
		} else {
			add("m.is_read = 1")
		}
	}
	if q.IsStarred {
		add("m.local_starred = 1")
	}
	if q.IsArchived {
		add("m.local_archived = 1")
	}
	if q.IsSnoozed {
		add("m.local_snoozed_until != ''")
	}
	if q.IsVIP {
		// 兼容占位：等 PR-S3-1 落地后改为关联 message_ai_meta.decision_source = 'rule_vip'。
		add("1 = 0")
	}
	for _, folder := range q.Folders {
		add("f.folder_type = ?", folder)
	}
	if q.After > 0 {
		add("m.received_at >= ?", q.After)
	}
	if q.Before > 0 {
		add("m.received_at <= ?", q.Before)
	}
	if len(conditions) == 0 {
		// 关键词模式关闭时（如 FTS 路径只负责结构化约束），关键词已由 MATCH 处理，这里应放行而不是整库短路。
		if len(q.Keywords) > 0 || len(q.Phrases) > 0 || len(q.Excluded) > 0 || q.HasStructuredFilters() {
			return "1 = 1", nil
		}
		// 查询被解析后没有任何可用条件（例如只写了 from:），不应退化成整库匹配。
		return "1 = 0", nil
	}
	if opts.ExcludeDeletedJunk && !queryExplicitlyIncludesFolder(q, "deleted") && !queryExplicitlyIncludesFolder(q, "junk") {
		add("f.folder_type NOT IN ('deleted', 'junk')")
	}
	return strings.Join(conditions, " AND "), args
}
