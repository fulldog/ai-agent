package letui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Timeout 三方充值接口最长等待时间。
const Timeout = 5 * time.Minute

const (
	// GroupUnconfiguredText 群未开启充值或缺少地址/Token 时的第二段回复。
	GroupUnconfiguredText = "本群未开启充值服务，请联系管理员。"
	// ConsoleUnboundText 控制台会话没有钉钉群充值配置时的第二段回复。
	ConsoleUnboundText = "当前会话未绑定钉钉群充值配置，仅完成意图解析。"
)

// Endpoint 来自钉钉群档案的充值接口。
type Endpoint struct {
	Enabled          bool
	API              string
	Token            string
	UnconfiguredText string
}

// Ready 表示可以发起 HTTP 调用。
func (e Endpoint) Ready() bool {
	return e.Enabled && strings.TrimSpace(e.API) != "" && strings.TrimSpace(e.Token) != ""
}

// Call 向群配置的充值地址 POST JSON。Authorization 使用 Bearer token。
func Call(ctx context.Context, ep Endpoint, payload []byte) (string, error) {
	if !ep.Ready() {
		return "", fmt.Errorf("充值接口未配置")
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSpace(ep.API), bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(ep.Token))
	client := &http.Client{Timeout: Timeout}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
	if err != nil {
		return "", err
	}
	body := strings.TrimSpace(string(raw))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if body == "" {
			body = resp.Status
		}
		return "", fmt.Errorf("充值接口返回 %d：%s", resp.StatusCode, body)
	}
	if body == "" {
		return "", fmt.Errorf("充值接口返回空内容")
	}
	return body, nil
}
