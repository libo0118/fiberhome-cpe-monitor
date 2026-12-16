package notify

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"strings"
	"time"
)

type PushPlus struct {
	token string
	http  *http.Client
}

func NewPushPlus(token string) *PushPlus {
	return &PushPlus{
		token: strings.TrimSpace(token),
		http:  &http.Client{Timeout: 10 * time.Second},
	}
}

func (p *PushPlus) Enabled() bool {
	return p != nil && p.token != ""
}

func (p *PushPlus) SendSMS(title, sender, phone, otpCode, content, smsTime string) error {
	if !p.Enabled() {
		return errors.New("pushplus token not configured")
	}
	var b strings.Builder
	b.WriteString(`<div style="font-family:system-ui,-apple-system,sans-serif;font-size:14px;line-height:1.6;color:#1f2328;">`)
	if otpCode != "" {
		b.WriteString(fmt.Sprintf(
			`<div style="margin-bottom:10px;padding:10px 14px;background:#e6f6fa;border-radius:8px;font-size:22px;font-weight:700;letter-spacing:2px;color:#117a8c;font-family:monospace;">%s</div>`,
			html.EscapeString(otpCode),
		))
	}
	b.WriteString(`<div style="margin-bottom:10px;padding:10px 12px;background:#f6f8fa;border-radius:8px;">`)
	b.WriteString(html.EscapeString(content))
	b.WriteString(`</div>`)
	b.WriteString(`<div style="font-size:12px;color:#6e7781;">`)
	b.WriteString(fmt.Sprintf(`发件方：%s`, html.EscapeString(sender)))
	if phone != "" && phone != sender {
		b.WriteString(fmt.Sprintf(` (%s)`, html.EscapeString(phone)))
	}
	if smsTime != "" {
		b.WriteString(fmt.Sprintf(`<br/>时间：%s`, html.EscapeString(smsTime)))
	}
	b.WriteString(`</div></div>`)

	payload := map[string]string{
		"token":    p.token,
		"title":    title,
		"content":  b.String(),
		"template": "html",
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, "https://www.pushplus.plus/send", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := p.http.Do(req)
	if err != nil {
		return fmt.Errorf("pushplus request: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != 200 {
		return fmt.Errorf("pushplus HTTP %d", resp.StatusCode)
	}
	var res struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(respBody, &res); err != nil {
		return fmt.Errorf("pushplus parse response: %w", err)
	}
	if res.Code != 200 {
		return fmt.Errorf("pushplus error %d: %s", res.Code, res.Msg)
	}
	return nil
}
