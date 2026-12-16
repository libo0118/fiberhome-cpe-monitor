package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestSIMProfileSwapAndReserve(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	gb := func(n int64) int64 { return n * 1024 * 1024 * 1024 }
	t0 := time.Date(2026, 12, 16, 12, 0, 0, 0, time.Local)

	// 1. First SIM bootstrap from CPE readings (386 GB limit, 200 GB used, 1 GB default reserve)
	v1, swapped, err := st.SyncActiveSIM(t0, "89860000000000001111", "中国移动", "46000", gb(200), gb(386), 1)
	if err != nil || swapped || v1 == nil {
		t.Fatalf("bootstrap failed: v1=%+v swapped=%v err=%v", v1, swapped, err)
	}
	if v1.MonthlyQuotaBytes != gb(386) || v1.ReserveBytes != gb(1) || v1.UsedBytes != gb(200) {
		t.Fatalf("unexpected bootstrap values: %+v", v1)
	}
	if v1.RawRemainBytes != gb(186) || v1.UsableRemainBytes != gb(185) {
		t.Fatalf("unexpected remaining: raw=%d usable=%d", v1.RawRemainBytes, v1.UsableRemainBytes)
	}

	// 2. Normal delta +5 GB
	v1, swapped, err = st.SyncActiveSIM(t0.Add(time.Minute), "89860000000000001111", "中国移动", "46000", gb(205), gb(386), 1)
	if err != nil || swapped || v1.UsedBytes != gb(205) {
		t.Fatalf("delta failed: %+v", v1)
	}

	// 3. CPE reboot drops MonthTotalBytes back to 190 GB -> must NOT lose tracked 205 GB, and next +2 GB adds to 207 GB!
	v1, _, _ = st.SyncActiveSIM(t0.Add(2*time.Minute), "89860000000000001111", "中国移动", "46000", gb(190), gb(386), 1)
	if v1.UsedBytes != gb(205) {
		t.Fatalf("reboot drop lost data: got %d want %d", v1.UsedBytes, gb(205))
	}
	v1, _, _ = st.SyncActiveSIM(t0.Add(3*time.Minute), "89860000000000001111", "中国移动", "46000", gb(192), gb(386), 1)
	if v1.UsedBytes != gb(207) {
		t.Fatalf("post-reboot delta failed: got %d want %d", v1.UsedBytes, gb(207))
	}

	// 4. SIM SWAP to brand-new Telecom SIM while CPE still shows 192 GB -> Telecom card MUST start at 0, NOT 192 GB!
	v2, swapped, err := st.SyncActiveSIM(t0.Add(4*time.Minute), "89860300000000002222", "中国电信", "46011", gb(192), gb(386), 1)
	if err != nil || !swapped || v2.UsedBytes != 0 || v2.MonthlyQuotaBytes != 0 {
		t.Fatalf("brand-new swapped SIM polluted: v2=%+v swapped=%v err=%v", v2, swapped, err)
	}
	// Telecom uses 3 GB on CPE (192 -> 195)
	v2, swapped, _ = st.SyncActiveSIM(t0.Add(5*time.Minute), "89860300000000002222", "中国电信", "46011", gb(195), gb(386), 1)
	if swapped || v2.UsedBytes != gb(3) {
		t.Fatalf("telecom delta failed: %+v", v2)
	}

	// 5. Swap BACK to Mobile SIM while CPE is at 195 GB -> Mobile MUST remain 207 GB (zero bleed of Telecom's 3 GB!)
	v1Back, swapped, _ := st.SyncActiveSIM(t0.Add(6*time.Minute), "89860000000000001111", "中国移动", "46000", gb(195), gb(386), 1)
	if !swapped || v1Back.UsedBytes != gb(207) {
		t.Fatalf("swap-back polluted Mobile SIM: v1Back=%+v swapped=%v", v1Back, swapped)
	}

	// 6. Trigger reserve warning when entering last 1 GB (385.5 GB / 386 GB)
	half := gb(385) + gb(1)/2
	vWarn, err := st.UpdateSIMProfile(t0.Add(7*time.Minute), "89860000000000001111", SIMProfileUpdate{
		ProfileID: v1Back.ProfileID,
		UsedBytes: &half,
	})
	if err != nil || !vWarn.ReserveWarning || vWarn.QuotaExceeded || vWarn.UsableRemainBytes != 0 || vWarn.RawRemainBytes != gb(1)/2 {
		t.Fatalf("reserve warning check failed: %+v err=%v", vWarn, err)
	}

	// 7. Billing cycle rollover on Jan 1 resets used to 0!
	tNext := time.Date(2027, 1, 1, 0, 5, 0, 0, time.Local)
	vReset, _, _ := st.SyncActiveSIM(tNext, "89860000000000001111", "中国移动", "46000", gb(1), gb(386), 1)
	if vReset.UsedBytes != 0 || vReset.CycleKey != "2027-01-01" {
		t.Fatalf("cycle rollover failed: %+v", vReset)
	}
}
