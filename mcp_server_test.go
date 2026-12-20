package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func newTestMCPService(t *testing.T) (*MailService, *MailStore) {
	t.Helper()
	store, err := openMailStore(filepath.Join(t.TempDir(), "maildata"))
	if err != nil {
		t.Fatalf("打开测试数据库失败：%v", err)
	}
	svc := &MailService{
		store: store,
		creds: newCredentialStoreWithBackend(newMemorySecretBackend()),
	}
	t.Cleanup(func() {
		_ = svc.Close()
	})
	return svc, store
}

func startTestMCPHTTP(t *testing.T, svc *MailService) (endpoint, token string) {
	t.Helper()
	cfg := defaultMCPConfig()
	cfg.Enabled = true
	// 使用高位随机测试端口（如遇偶发冲突则顺延一次）
	for _, port := range []int{45327, 45328, 45329} {
		cfg.Port = port
		if _, err := svc.SaveMCPConfig(cfg); err == nil {
			tok, err := svc.creds.LoadMCPToken()
			if err != nil || tok == "" {
				t.Fatalf("获取测试 MCP Token 失败：%v", err)
			}
			_, listenAddr, _ := svc.mcpState().snapshot()
			return "http://" + listenAddr + "/mcp", tok
		}
	}
	t.Fatal("无法启动测试 Local MCP Server")
	return "", ""
}

func postMCPRequest(t *testing.T, endpoint, hostOverride, origin, authHeader string, body any) *http.Response {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("序列化请求失败：%v", err)
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("构造请求失败：%v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if hostOverride != "" {
		req.Host = hostOverride
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("发送请求失败：%v", err)
	}
	return resp
}

func TestMCPServerSecurityGuardrailsAndTokenRotation(t *testing.T) {
	svc, store := newTestMCPService(t)
	endpoint, token := startTestMCPHTTP(t, svc)

	if !strings.HasPrefix(endpoint, "http://127.0.0.1:") {
		t.Fatalf("必须仅监听 127.0.0.1，实际为：%s", endpoint)
	}

	initReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": "2025-03-26",
			"clientInfo":      map[string]any{"name": "unit-test-agent"},
		},
	}

	// 1. 非回环 Host 必须 403 拦截
	resp := postMCPRequest(t, endpoint, "evil.example.com", "", "Bearer "+token, initReq)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("非法 Host 应返回 403，实际 %d", resp.StatusCode)
	}

	// 2. 携带浏览器 Origin 头必须 403 拦截
	resp = postMCPRequest(t, endpoint, "", "https://attacker.example.com", "Bearer "+token, initReq)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("携带 Origin 头应返回 403，实际 %d", resp.StatusCode)
	}

	// 3. 错误或缺失 Token 必须 401 拦截
	resp = postMCPRequest(t, endpoint, "", "", "Bearer wrong-token", initReq)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("错误 Token 应返回 401，实际 %d", resp.StatusCode)
	}

	// 4. 合法请求应成功 initialize、tools/list、resources/list 并返回会话 ID
	resp = postMCPRequest(t, endpoint, "", "", "Bearer "+token, initReq)
	sid := resp.Header.Get("Mcp-Session-Id")
	var initResp jsonRPCResponse
	_ = json.NewDecoder(resp.Body).Decode(&initResp)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || sid == "" || initResp.Error != nil {
		t.Fatalf("合法 initialize 失败：status=%d sid=%q err=%+v", resp.StatusCode, sid, initResp.Error)
	}

	resp = postMCPRequest(t, endpoint, "", "", "Bearer "+token, map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/list",
	})
	var listResp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&listResp)
	_ = resp.Body.Close()
	if len(listResp.Result.Tools) != 6 {
		t.Fatalf("应仅暴露 6 个受控工具，实际 %d", len(listResp.Result.Tools))
	}
	for _, tool := range listResp.Result.Tools {
		low := strings.ToLower(tool.Name)
		if strings.Contains(low, "send") || strings.Contains(low, "delete") || strings.Contains(low, "move") {
			t.Fatalf("严禁暴露高风险工具：%s", tool.Name)
		}
	}

	// 5. 轮换密钥后，旧 Token 必须立即失效
	rotatedCfg, err := svc.RotateMCPToken()
	if err != nil {
		t.Fatalf("轮换密钥失败：%v", err)
	}
	if !rotatedCfg.HasToken || !strings.HasPrefix(rotatedCfg.TokenHint, "aura_mcp_••••") {
		t.Fatalf("脱敏 Token 提示异常：%+v", rotatedCfg)
	}
	resp = postMCPRequest(t, endpoint, "", "", "Bearer "+token, map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "ping",
	})
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("轮换后旧 Token 应立即返回 401，实际 %d", resp.StatusCode)
	}

	// 6. 审计日志应记录上述放行与拦截，且绝不含明文 Token
	logs, err := store.ListMCPAuditLogs(50)
	if err != nil || len(logs) < 4 {
		t.Fatalf("审计日志数量不符合预期：len=%d err=%v", len(logs), err)
	}
	for _, l := range logs {
		if strings.Contains(l.TargetSummary, token) || strings.Contains(l.Reason, token) {
			t.Fatalf("审计日志泄漏了明文 Token：%+v", l)
		}
	}
}
