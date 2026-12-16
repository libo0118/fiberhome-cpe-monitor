package cpe

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// TrafficSMSHint represents a parsed monthly cellular traffic balance report from a carrier SMS.
type TrafficSMSHint struct {
	SMSID          int64  `json:"sms_id"`
	Phone          string `json:"phone"`
	Sender         string `json:"sender"`
	Carrier        string `json:"carrier"` // "cmcc" | "ctcc" | "cucc" | ""
	SMSTime        string `json:"sms_time"`
	ReceivedAt     int64  `json:"received_at"`
	UsedBytes      int64  `json:"used_bytes"`
	RemainBytes    int64  `json:"remain_bytes"`
	TotalBytes     int64  `json:"total_bytes"`
	HasUsed        bool   `json:"has_used"`
	HasRemain      bool   `json:"has_remain"`
	Summary        string `json:"summary"`
	Snippet        string `json:"snippet"`
	AlreadyApplied bool   `json:"already_applied"`
	Dismissed      bool   `json:"dismissed"`
}

var (
	// Reject add-on day/hour pack notifications, order confirmations, and OTPs.
	trafficExcludeKeywords = []string{
		"流量小时套餐提醒",
		"小时套餐",
		"流量日包",
		"小时包",
		"日包",
		"订购提醒",
		"成功办理",
		"已成功订购",
		"验证密码",
		"验证码",
		"兑换",
		"退订",
		"已用完。如继续使用流量",
	}

	// Must indicate account-level monthly traffic status.
	trafficMonthlyHints = []string{
		"本月",
		"当月",
		"余量查询",
		"流量使用情况",
		"移动数据流量",
		"国内通用流量",
		"套内通用流量",
	}

	// Match used traffic: e.g. "已使用移动数据流量16.88GB", "已用通用流量10GB200MB", "共使用流量 32.5G"
	reTrafficUsed = regexp.MustCompile(`(?:已使用|已用|共使用|累计使用|使用)(?:[^0-9\n，,。；;：:]{0,14}?)(?:流量|数据)?\s*[:：]?\s*(\d+(?:\.\d+)?)\s*(TB|GB|MB|KB|G|M|K)(?:\s*(\d+(?:\.\d+)?)\s*(MB|KB|M|K))?`)

	// Match remaining traffic: e.g. "剩余198.05GB", "套内剩余流量75.88GB", "剩余国内通用流量 117.5GB"
	reTrafficRemain = regexp.MustCompile(`(?:剩余|还剩|可用余量|流量余量|余量)(?:[^0-9\n，,。；;：:]{0,14}?)(?:流量|数据)?\s*[:：]?\s*(\d+(?:\.\d+)?)\s*(TB|GB|MB|KB|G|M|K)(?:\s*(\d+(?:\.\d+)?)\s*(MB|KB|M|K))?`)

	// Match explicit monthly total if stated: e.g. "套内通用流量共150GB", "套餐总流量200GB"
	reTrafficTotal = regexp.MustCompile(`(?:套餐内?|套内|国内通用|本月)[^0-9\n，,。；;：:]{0,10}?(?:共|总计|总量|总额|含)\s*[:：]?\s*(\d+(?:\.\d+)?)\s*(TB|GB|MB|KB|G|M|K)`)
)

func detectSMSCarrier(phone, sender, content string) string {
	p := strings.TrimSpace(phone)
	all := phone + " " + sender + " " + content
	switch {
	case strings.HasPrefix(p, "10086") || strings.Contains(all, "中国移动") || strings.Contains(all, "10086"):
		return "cmcc"
	case strings.HasPrefix(p, "10001") || strings.HasPrefix(p, "10000") || strings.Contains(all, "中国电信") || strings.Contains(all, "10001"):
		return "ctcc"
	case strings.HasPrefix(p, "10010") || strings.Contains(all, "中国联通") || strings.Contains(all, "10010"):
		return "cucc"
	default:
		return ""
	}
}

// CarrierMatchesSIM checks whether a carrier SMS matches the currently inserted SIM card.
// Returns true if either side is unknown so generic carriers still work.
func CarrierMatchesSIM(smsCarrier, plmn, simCarrierName string) bool {
	if smsCarrier == "" {
		return true
	}
	sim := DetectSIMCarrier(plmn, simCarrierName)
	if sim == "" {
		return true
	}
	return smsCarrier == sim
}

// DetectSIMCarrier normalizes a SIM card's PLMN / carrier name into "cmcc" | "ctcc" | "cucc" | "".
func DetectSIMCarrier(plmn, carrierName string) string {
	p := strings.TrimSpace(plmn)
	c := strings.TrimSpace(carrierName)
	switch {
	case p == "46000" || p == "46002" || p == "46004" || p == "46007" || p == "46008" || strings.Contains(c, "移动") || strings.Contains(strings.ToUpper(c), "CMCC"):
		return "cmcc"
	case p == "46003" || p == "46005" || p == "46011" || strings.Contains(c, "电信") || strings.Contains(strings.ToUpper(c), "CTCC") || strings.Contains(strings.ToUpper(c), "TELECOM"):
		return "ctcc"
	case p == "46001" || p == "46006" || p == "46009" || strings.Contains(c, "联通") || strings.Contains(strings.ToUpper(c), "CUCC") || strings.Contains(strings.ToUpper(c), "UNICOM"):
		return "cucc"
	default:
		return ""
	}
}

func unitBytes(val float64, unit string) int64 {
	u := strings.ToUpper(strings.TrimSpace(unit))
	var mul float64
	switch u {
	case "TB", "T":
		mul = 1024 * 1024 * 1024 * 1024
	case "GB", "G":
		mul = 1024 * 1024 * 1024
	case "MB", "M":
		mul = 1024 * 1024
	case "KB", "K":
		mul = 1024
	default:
		mul = 1
	}
	return int64(math.Round(val * mul))
}

func parseCompoundTrafficMatch(m []string) (int64, bool) {
	if len(m) < 3 {
		return 0, false
	}
	v1, err := strconv.ParseFloat(m[1], 64)
	if err != nil || v1 < 0 {
		return 0, false
	}
	total := unitBytes(v1, m[2])
	if len(m) >= 5 && m[3] != "" && m[4] != "" {
		if v2, err2 := strconv.ParseFloat(m[3], 64); err2 == nil && v2 >= 0 {
			total += unitBytes(v2, m[4])
		}
	}
	return total, true
}

// ParseTrafficSMS inspects an inbox SMS and extracts monthly carrier traffic used/remaining bytes.
// Returns nil if the SMS is not a monthly balance query/report (e.g. day packs, OTPs, order notices).
func ParseTrafficSMS(id int64, phone, sender, content, smsTime string, receivedAt int64) *TrafficSMSHint {
	text := strings.TrimSpace(content)
	if text == "" {
		return nil
	}
	for _, bad := range trafficExcludeKeywords {
		if strings.Contains(text, bad) || strings.Contains(sender, bad) {
			return nil
		}
	}
	carrier := detectSMSCarrier(phone, sender, text)
	if carrier == "" && !strings.Contains(text, "余量查询") && !strings.Contains(text, "流量使用情况") {
		return nil
	}
	hasMonthlyScope := false
	for _, kw := range trafficMonthlyHints {
		if strings.Contains(text, kw) || strings.Contains(sender, kw) {
			hasMonthlyScope = true
			break
		}
	}
	if !hasMonthlyScope {
		return nil
	}

	// Prefer the summary portion before "其中" sub-breakdowns (e.g. directional/domestic split)
	primary := text
	if idx := strings.Index(primary, "其中"); idx > 16 {
		primary = primary[:idx]
	}

	var usedBytes, remainBytes, totalBytes int64
	var hasUsed, hasRemain bool

	if m := reTrafficUsed.FindStringSubmatch(primary); len(m) >= 3 {
		usedBytes, hasUsed = parseCompoundTrafficMatch(m)
	} else if m := reTrafficUsed.FindStringSubmatch(text); len(m) >= 3 {
		usedBytes, hasUsed = parseCompoundTrafficMatch(m)
	}

	if m := reTrafficRemain.FindStringSubmatch(primary); len(m) >= 3 {
		remainBytes, hasRemain = parseCompoundTrafficMatch(m)
	} else if m := reTrafficRemain.FindStringSubmatch(text); len(m) >= 3 {
		remainBytes, hasRemain = parseCompoundTrafficMatch(m)
	}

	if !hasUsed && !hasRemain {
		return nil
	}

	if m := reTrafficTotal.FindStringSubmatch(primary); len(m) >= 3 {
		if tb, ok := parseCompoundTrafficMatch(m); ok && tb > 0 {
			totalBytes = tb
		}
	}
	if totalBytes == 0 && hasUsed && hasRemain {
		totalBytes = usedBytes + remainBytes
	}

	var parts []string
	if hasUsed {
		parts = append(parts, "已用 "+formatBytesShort(usedBytes))
	}
	if hasRemain {
		parts = append(parts, "剩余 "+formatBytesShort(remainBytes))
	}
	if totalBytes > 0 && hasUsed && hasRemain {
		parts = append(parts, "合计 "+formatBytesShort(totalBytes))
	}

	snip := strings.ReplaceAll(strings.ReplaceAll(text, "\r", " "), "\n", " ")
	runes := []rune(snip)
	if len(runes) > 120 {
		snip = string(runes[:120]) + "…"
	}

	return &TrafficSMSHint{
		SMSID:       id,
		Phone:       phone,
		Sender:      sender,
		Carrier:     carrier,
		SMSTime:     smsTime,
		ReceivedAt:  receivedAt,
		UsedBytes:   usedBytes,
		RemainBytes: remainBytes,
		TotalBytes:  totalBytes,
		HasUsed:     hasUsed,
		HasRemain:   hasRemain,
		Summary:     strings.Join(parts, " · "),
		Snippet:     snip,
	}
}

func formatBytesShort(b int64) string {
	const (
		KB = 1024
		MB = 1024 * KB
		GB = 1024 * MB
		TB = 1024 * GB
	)
	switch {
	case b >= TB:
		return fmt.Sprintf("%.2f TB", float64(b)/float64(TB))
	case b >= GB:
		return fmt.Sprintf("%.2f GB", float64(b)/float64(GB))
	case b >= MB:
		return fmt.Sprintf("%.1f MB", float64(b)/float64(MB))
	case b >= KB:
		return fmt.Sprintf("%.0f KB", float64(b)/float64(KB))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
