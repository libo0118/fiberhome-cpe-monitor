package cpe

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	reSigCN   = regexp.MustCompile(`【([^【】]{1,24})】`)
	reSigEN   = regexp.MustCompile(`\[([^\[\]]{2,24})\]`)
	reDigits  = regexp.MustCompile(`\d{4,8}`)
	reDateCtx = regexp.MustCompile(`^\d{4}[-/年]\d{1,2}`)
)

var otpKeywords = []string{
	"验证密码", "短信密码", "随机密码", "动态密码",
	"验证码", "校验码", "动态码", "确认码", "随机码",
	"登录码", "安全码", "短信码", "授权码", "取件码", "认证码", "口令",
	"verification code", "verify code", "security code", "login code",
	"auth code", "passcode", "one-time", "otp", "code is", "code:",
}

var genericSigs = map[string]bool{
	"验证码": true, "验证密码": true, "动态密码": true, "短信": true, "通知": true, "提醒": true, "系统通知": true,
}

var badSuffixes = []string{"年", "月", "日", "时", "分", "秒", "元", "块", "毛", "角", "gb", "mb", "kb", "tb", "%", "折", "倍", "条", "次", "天", "小时"}
var badPrefixes = []string{"尾号", "尾数", "编号：", "编号:", "单号", "订单", "¥", "￥", "$", "人民币", "消费", "余额", "欠费", "热线", "客服", "电话", "致电", "拨打", "400-", "800-", "http://", "https://"}

func ExtractSender(content, phone string) string {
	for _, re := range []*regexp.Regexp{reSigCN, reSigEN} {
		matches := re.FindAllStringSubmatch(content, -1)
		for _, m := range matches {
			cand := strings.TrimSpace(m[1])
			if cand != "" && !genericSigs[cand] && !isAllDigits(cand) {
				return cand
			}
		}
	}
	p := strings.TrimSpace(phone)
	switch p {
	case "10086", "1008611", "10086999":
		return "中国移动"
	case "10000", "10001":
		return "中国电信"
	case "10010", "10011":
		return "中国联通"
	}
	if p != "" {
		return p
	}
	return "未知发件人"
}

func isASCIIAlphaNum(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func ExtractOTP(content string) string {
	lower := strings.ToLower(content)
	kwPos := -1
	kwEnd := -1
	for _, kw := range otpKeywords {
		if idx := strings.Index(lower, kw); idx >= 0 {
			if kwPos < 0 || idx < kwPos {
				kwPos = idx
				kwEnd = idx + len(kw)
			}
		}
	}
	if kwPos < 0 {
		return ""
	}

	locs := reDigits.FindAllStringIndex(content, -1)
	if len(locs) == 0 {
		return ""
	}

	bestCode := ""
	bestScore := 1 << 30

	for _, loc := range locs {
		start, end := loc[0], loc[1]
		num := content[start:end]

		// Reject if embedded inside an alphanumeric code (e.g. 24JT200877), URL, phone, or decimal
		if start > 0 {
			prev := content[start-1]
			if prev == '.' || prev == '-' || prev == '/' || prev == '*' || isASCIIAlphaNum(prev) {
				continue
			}
		}
		if end < len(content) {
			next := content[end]
			if next == '-' || next == '/' || next == '*' || isASCIIAlphaNum(next) {
				continue
			}
			if next == '.' && end+1 < len(content) && content[end+1] >= '0' && content[end+1] <= '9' {
				continue
			}
		}
		if reDateCtx.MatchString(content[start:]) {
			continue
		}

		prefixWin := strings.ToLower(lastRunes(content[:start], 8))
		skip := false
		for _, bp := range badPrefixes {
			if strings.HasSuffix(strings.TrimSpace(prefixWin), bp) || strings.Contains(prefixWin, bp) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		suffixWin := strings.ToLower(strings.TrimSpace(firstRunes(content[end:], 4)))
		for _, bs := range badSuffixes {
			if strings.HasPrefix(suffixWin, bs) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		if num == "10086" || num == "10010" || num == "10000" || num == "12306" || num == "95588" || num == "95533" || num == "95599" {
			continue
		}

		var dist int
		if start >= kwEnd {
			dist = utf8.RuneCountInString(content[kwEnd:start])
		} else {
			dist = utf8.RuneCountInString(content[end:kwPos]) + 12
		}
		if len(num) == 6 {
			dist -= 2
		} else if len(num) == 4 {
			dist -= 1
		} else if len(num) >= 7 {
			dist += 3
		}
		if dist < bestScore {
			bestScore = dist
			bestCode = num
		}
	}
	return bestCode
}

func BuildPushTitle(sender, code string) string {
	if code != "" {
		return fmt.Sprintf("【验证码 %s】%s", code, sender)
	}
	return fmt.Sprintf("【CPE短信】%s", sender)
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func lastRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}

func firstRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
