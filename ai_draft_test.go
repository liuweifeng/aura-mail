package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// newDraftLLMServer 返回一个可定制回复内容的 Chat Completions 桩，并把最近一次请求的超长提示词留给测试断言。
func newDraftLLMServer(t *testing.T, content string) (*httptest.Server, func() string) {
	t.Helper()
	var mu sync.Mutex
	lastPrompt := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		lastPrompt = string(raw)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "deepseek-chat",
			"choices": []map[string]any{{
				"message": map[string]string{"role": "assistant", "content": content},
			}},
		})
	}))
	t.Cleanup(server.Close)
	return server, func() string {
		mu.Lock()
		defer mu.Unlock()
		return lastPrompt
	}
}

func newDraftFixture(t *testing.T, content string) (*aiFixture, func() string) {
	t.Helper()
	fx := newAIFixture(t, 0)
	server, prompt := newDraftLLMServer(t, content)
	cfg, err := fx.svc.GetAIConfig()
	if err != nil {
		t.Fatalf("读取 AI 配置失败：%v", err)
	}
	if _, err := fx.svc.SaveAIConfig(SaveAIConfigInput{
		Enabled:           true,
		DecisionEndpoint:  cfg.DecisionEndpoint,
		DecisionModel:     cfg.DecisionModel,
		LLMEndpoint:       server.URL + "/v1/chat/completions",
		LLMModel:          "deepseek-chat",
		IntranetOnly:      true,
		ReplyTone:         "concise",
		FollowUpHours:     48,
		AutoAnalyzeOnSync: true,
	}); err != nil {
		t.Fatalf("保存 AI 配置失败：%v", err)
	}
	return fx, prompt
}

func TestDraftWithAIExpandReturnsSubjectAndBody(t *testing.T) {
	fx, _ := newDraftFixture(t, `{"subject":"  主题： \"周五上线排期确认\" \n","body":"你好，\n\n确认周五 18:00 上线。"}`)
	result, err := fx.svc.DraftWithAI(context.Background(), AIDraftInput{
		Mode:        "expand",
		Instruction: "确认周五上线",
		Tone:        "concise",
	})
	if err != nil {
		t.Fatalf("expand 应成功：%v", err)
	}
	if result.Subject != "周五上线排期确认" {
		t.Fatalf("标题清洗结果异常：%q", result.Subject)
	}
	if result.Body != "你好，\n\n确认周五 18:00 上线。" {
		t.Fatalf("正文应按原样返回：%q", result.Body)
	}
}

func TestDraftWithAIExpandAcceptsFencedJSON(t *testing.T) {
	fx, _ := newDraftFixture(t, "```json\n{\"subject\":\"上线确认\",\"body\":\"可以按时上线。\"}\n```")
	result, err := fx.svc.DraftWithAI(context.Background(), AIDraftInput{
		Mode:        "expand",
		Instruction: "确认上线",
	})
	if err != nil {
		t.Fatalf("围栏 JSON 应可解析：%v", err)
	}
	if result.Subject != "上线确认" || result.Body != "可以按时上线。" {
		t.Fatalf("解析结果异常：%+v", result)
	}
}

func TestDraftWithAIPolishSubjectRules(t *testing.T) {
	t.Run("已有标题时要求模型返回空标题", func(t *testing.T) {
		fx, prompt := newDraftFixture(t, `{"subject":"","body":"润色后的正文。"}`)
		result, err := fx.svc.DraftWithAI(context.Background(), AIDraftInput{
			Mode:        "polish",
			CurrentBody: "润色前的正文。",
			Subject:     "已有标题",
		})
		if err != nil {
			t.Fatalf("polish 应成功：%v", err)
		}
		if result.Subject != "" || result.Body != "润色后的正文。" {
			t.Fatalf("已有标题时不应返回新标题：%+v", result)
		}
		if req := prompt(); !strings.Contains(req, "用户已有邮件标题") || !strings.Contains(req, "subject 必须为空字符串") {
			t.Fatalf("polish 提示词应要求保留已有标题：%s", req)
		}
	})

	t.Run("空标题时可获得建议标题", func(t *testing.T) {
		fx, prompt := newDraftFixture(t, `{"subject":"主题：「项目排期确认」","body":"润色后的正文。"}`)
		result, err := fx.svc.DraftWithAI(context.Background(), AIDraftInput{
			Mode:        "polish",
			CurrentBody: "润色前的正文。",
		})
		if err != nil {
			t.Fatalf("polish 应成功：%v", err)
		}
		if result.Subject != "项目排期确认" {
			t.Fatalf("空标题时应返回清洗后的建议标题：%q", result.Subject)
		}
		if req := prompt(); strings.Contains(req, "用户已有邮件标题") {
			t.Fatalf("空标题时不应要求固定空标题：%s", req)
		}
	})
}

func TestDraftWithAIInvalidJSONReturnsErrorWithoutBody(t *testing.T) {
	fx, _ := newDraftFixture(t, `{"subject":"标题","body":"半截正文"`)
	result, err := fx.svc.DraftWithAI(context.Background(), AIDraftInput{
		Mode:        "expand",
		Instruction: "确认上线",
	})
	if err == nil {
		t.Fatalf("非法 JSON 应返回错误")
	}
	if !strings.Contains(err.Error(), "无法解析") {
		t.Fatalf("错误提示应明确指向解析失败：%v", err)
	}
	if result.Body != "" || result.Subject != "" {
		t.Fatalf("解析失败不应返回半截内容：%+v", result)
	}
}

func TestDraftWithAIPlainTextFallsBackToBody(t *testing.T) {
	fx, _ := newDraftFixture(t, `已确认排期，周五 18:00 可以上线。`)
	result, err := fx.svc.DraftWithAI(context.Background(), AIDraftInput{
		Mode:        "expand",
		Instruction: "确认上线",
	})
	if err != nil {
		t.Fatalf("纯文本回复应兼容：%v", err)
	}
	if result.Body != "已确认排期，周五 18:00 可以上线。" || result.Subject != "" {
		t.Fatalf("纯文本应回退为正文且标题为空：%+v", result)
	}
}

func TestDraftWithAITransportFailureReturnsEmptyResult(t *testing.T) {
	fx := newAIFixture(t, 0)
	closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	cfg, _ := fx.svc.GetAIConfig()
	if _, err := fx.svc.SaveAIConfig(SaveAIConfigInput{
		Enabled:           true,
		DecisionEndpoint:  cfg.DecisionEndpoint,
		DecisionModel:     cfg.DecisionModel,
		LLMEndpoint:       closedURL + "/v1/chat/completions",
		LLMModel:          "deepseek-chat",
		IntranetOnly:      true,
		ReplyTone:         "concise",
		FollowUpHours:     48,
		AutoAnalyzeOnSync: true,
	}); err != nil {
		t.Fatalf("保存 AI 配置失败：%v", err)
	}
	result, err := fx.svc.DraftWithAI(context.Background(), AIDraftInput{Mode: "expand", Instruction: "确认排期"})
	if err == nil {
		t.Fatalf("服务不可达时应返回错误")
	}
	if result.Subject != "" || result.Body != "" {
		t.Fatalf("失败时不应返回任何内容：%+v", result)
	}
}

func TestSanitizeAIDraftSubject(t *testing.T) {
	long := strings.Repeat("长", 100)
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"去首尾空白", "  项目排期确认  ", "项目排期确认"},
		{"去换行", "项目排期\n确认", "项目排期 确认"},
		{"去主题前缀", "主题：项目排期确认", "项目排期确认"},
		{"去英文前缀", "Subject: Project schedule", "Project schedule"},
		{"去包裹引号", "「项目排期确认」", "项目排期确认"},
		{"先引号后前缀", "“主题：项目排期确认”", "项目排期确认"},
		{"按 rune 截断到 80", long, strings.Repeat("长", 80)},
		{"空标题", "   ", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sanitizeAIDraftSubject(tc.in); got != tc.want {
				t.Fatalf("sanitizeAIDraftSubject(%q) = %q，期望 %q", tc.in, got, tc.want)
			}
		})
	}
}
