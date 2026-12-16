package cpe

import "testing"

func TestExtractOTPAndSender(t *testing.T) {
	cases := []struct {
		phone   string
		content string
		sender  string
		otp     string
		title   string
	}{
		{
			phone:   "10690999",
			content: "【阿里云】验证码 482910，您正在登录控制台，5分钟内有效，请勿泄露给他人。",
			sender:  "阿里云",
			otp:     "482910",
			title:   "【验证码 482910】阿里云",
		},
		{
			phone:   "106589666300",
			content: "【中国移动】(验证密码)148119。尊敬的客户，您好！您正在中国移动线上渠道为号码138****0000兑换统一营销流量日包-2GB（编号：24XX100888），资费0元。 验证码有效期5分钟。",
			sender:  "中国移动",
			otp:     "148119",
			title:   "【验证码 148119】中国移动",
		},
		{
			phone:   "10086",
			content: "【验证密码】尊敬的客户，您正在登录网上营业厅，验证码为 173917，以上验证码5分钟内有效。【中国移动】",
			sender:  "中国移动",
			otp:     "173917",
			title:   "【验证码 173917】中国移动",
		},
		{
			phone:   "10690000",
			content: "【示例云服务】01编号验证码706239，有效期5分钟，请勿泄露于他人！",
			sender:  "示例云服务",
			otp:     "706239",
			title:   "【验证码 706239】示例云服务",
		},
		{
			phone:   "10086",
			content: "尊敬的客户，截至2026年12月16日09时，您本月已使用国内通用流量 18.4GB，剩余 181.6GB。",
			sender:  "中国移动",
			otp:     "",
			title:   "【CPE短信】中国移动",
		},
		{
			phone:   "10691820",
			content: "Your Cloudflare verification code is 904718. Do not share this code with anyone.",
			sender:  "10691820",
			otp:     "904718",
			title:   "【验证码 904718】10691820",
		},
		{
			phone:   "95588",
			content: "您尾号8821的储蓄卡正在登录网银，动态验证码为550194，切勿告知他人，客服95588。【工商银行】",
			sender:  "工商银行",
			otp:     "550194",
			title:   "【验证码 550194】工商银行",
		},
	}

	for _, tc := range cases {
		gotSender := ExtractSender(tc.content, tc.phone)
		gotOTP := ExtractOTP(tc.content)
		gotTitle := BuildPushTitle(gotSender, gotOTP)
		if gotSender != tc.sender || gotOTP != tc.otp || gotTitle != tc.title {
			t.Errorf("content=%q:\n  got  (%q, %q, %q)\n  want (%q, %q, %q)",
				tc.content, gotSender, gotOTP, gotTitle, tc.sender, tc.otp, tc.title)
		}
	}
}

func TestCryptoRoundTrip(t *testing.T) {
	_, err := NewCrypto()
	if err != nil {
		t.Fatalf("NewCrypto: %v", err)
	}
	sid := "tMNG9Z57Yxo1LUY7jzBzOtIG7C765cvX"
	helper := "49YeG"
	plain := `{"dataObj":null,"ajaxmethod":"get_device_info","sessionid":"` + sid + `"}`
	enc, err := EncryptPayload(plain, sid, helper)
	if err != nil {
		t.Fatalf("EncryptPayload: %v", err)
	}
	dec, err := DecryptPayload(enc, sid, helper)
	if err != nil {
		t.Fatalf("DecryptPayload: %v", err)
	}
	if dec != plain {
		t.Fatalf("roundtrip mismatch:\ngot:  %s\nwant: %s", dec, plain)
	}
}
