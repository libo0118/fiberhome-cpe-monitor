package cpe

import (
	"math"
	"testing"
)

func TestParseTrafficSMS(t *testing.T) {
	gb := func(v float64) int64 { return int64(math.Round(v * 1024 * 1024 * 1024)) }
	mb := func(v float64) int64 { return int64(math.Round(v * 1024 * 1024)) }

	// 1. Real CMCC 10086 monthly query SMS
	h := ParseTrafficSMS(15661, "10086", "流量使用情况",
		"【流量使用情况】[【余量查询】尊敬的138****0000客户，截至12月16日11时52分，您本月已使用移动数据流量16.88GB，剩余198.05GB。\r\n其中国内流量剩余198.05GB。] 更多套餐余量情况，点击查看 https://dx.10086.cn/xxx 。【中国移动】",
		"2026/12/16 11:52:02", 1797393122)
	if h == nil {
		t.Fatalf("expected CMCC monthly SMS to parse, got nil")
	}
	if !h.HasUsed || !h.HasRemain {
		t.Fatalf("expected both used and remain, got %+v", h)
	}
	if h.UsedBytes != gb(16.88) || h.RemainBytes != gb(198.05) {
		t.Fatalf("unexpected bytes: used=%d remain=%d", h.UsedBytes, h.RemainBytes)
	}
	if h.TotalBytes != gb(16.88)+gb(198.05) {
		t.Fatalf("unexpected total=%d", h.TotalBytes)
	}
	if h.Carrier != "cmcc" {
		t.Fatalf("expected cmcc, got %q", h.Carrier)
	}

	// 2. Reject CMCC 500MB day pack reminder
	if bad := ParseTrafficSMS(17494, "10086", "流量小时套餐提醒",
		"【流量小时套餐提醒】尊敬的客户，您好！截至16日11时55分，统一营销流量日包-500MB所含流量已使用474MB，套餐内流量剩余26MB。【中国移动】",
		"2026/12/16 11:56:01", 1797393361); bad != nil {
		t.Fatalf("expected day pack SMS to be rejected, got %+v", bad)
	}

	// 3. Reject 2GB day pack reminder
	if bad := ParseTrafficSMS(257, "10086", "流量提醒",
		"【流量提醒】尊敬的客户，您好！截至14日17时43分，您办理的“统一营销流量日包-2GB”流量已使用1844MB，流量剩余204MB。【中国移动】",
		"2026/12/14 17:43:40", 1797241420); bad != nil {
		t.Fatalf("expected 2GB day pack SMS to be rejected, got %+v", bad)
	}

	// 4. Reject order confirmation & OTP
	if bad := ParseTrafficSMS(3393, "10086", "订购提醒",
		"【订购提醒】尊敬的客户，您已成功办理统一营销流量日包-500MB，包含500MB国内通用流量。【中国移动】",
		"2026/12/16 11:24:40", 1797391480); bad != nil {
		t.Fatalf("expected order SMS to be rejected, got %+v", bad)
	}

	// 5. China Telecom 10001 format
	ct := ParseTrafficSMS(501, "10001", "中国电信",
		"尊敬的用户，截至12月16日，您本月已使用国内通用流量32.50GB，剩余117.50GB，其中定向流量剩余20GB。【中国电信】",
		"2026/12/16 12:00:00", 1797393600)
	if ct == nil || ct.Carrier != "ctcc" || ct.UsedBytes != gb(32.50) || ct.RemainBytes != gb(117.50) {
		t.Fatalf("unexpected CTCC parse: %+v", ct)
	}
	if CarrierMatchesSIM(ct.Carrier, "46000", "中国移动") {
		t.Fatalf("expected CTCC SMS not to match CMCC SIM")
	}
	if !CarrierMatchesSIM(ct.Carrier, "46011", "中国电信") {
		t.Fatalf("expected CTCC SMS to match CTCC SIM")
	}

	// 6. China Unicom 10010 compound GB+MB format
	cu := ParseTrafficSMS(502, "10010", "中国联通",
		"【中国联通】截至16日12时，您本月已用通用流量10GB512MB，套内剩余流量89GB512MB。",
		"2026/12/16 12:01:00", 1797393660)
	if cu == nil || cu.Carrier != "cucc" || cu.UsedBytes != gb(10)+mb(512) || cu.RemainBytes != gb(89)+mb(512) {
		t.Fatalf("unexpected CUCC parse: %+v", cu)
	}
}
