package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

const DefaultReserveBytes int64 = 1024 * 1024 * 1024 // 1 GB safety margin

type SIMProfile struct {
	ICCID             string
	ProfileID         string
	Alias             string
	PhoneNumber       string
	CarrierName       string
	PLMN              string
	MonthlyQuotaBytes int64
	ReserveBytes      int64
	MonthStartDay     int
	CycleKey          string
	UsedBytes         int64
	LastCPEMonthTot   int64
	CalibratedAt      int64
	CalibratedNote    string
	DismissedSMSID    int64
	LastSeenAt        int64
	CreatedAt         int64
}

type SIMProfileView struct {
	ProfileID         string  `json:"profile_id"`
	ICCIDMasked       string  `json:"iccid_masked"`
	ICCIDTail         string  `json:"iccid_tail"`
	IsActive          bool    `json:"is_active"`
	Alias             string  `json:"alias"`
	PhoneNumber       string  `json:"phone_number"`
	CarrierName       string  `json:"carrier_name"`
	PLMN              string  `json:"plmn"`
	MonthlyQuotaBytes int64   `json:"monthly_quota_bytes"`
	ReserveBytes      int64   `json:"reserve_bytes"`
	EffectiveCapBytes int64   `json:"effective_cap_bytes"` // max(0, quota - reserve)
	MonthStartDay     int     `json:"month_start_day"`
	CycleKey          string  `json:"cycle_key"`
	UsedBytes         int64   `json:"used_bytes"`
	RawRemainBytes    int64   `json:"raw_remain_bytes"`    // max(0, quota - used)
	UsableRemainBytes int64   `json:"usable_remain_bytes"` // max(0, quota - reserve - used)
	UsedPercent       float64 `json:"used_percent"`        // used / quota * 100
	UsablePercent     float64 `json:"usable_percent"`      // used / (quota - reserve) * 100
	ReserveWarning    bool    `json:"reserve_warning"`     // quota > 0 && used >= quota - reserve
	QuotaExceeded     bool    `json:"quota_exceeded"`      // quota > 0 && used >= quota
	DaysLeft          int     `json:"days_left"`
	NextResetDate     string  `json:"next_reset_date"`
	DailyAvgBytes     int64   `json:"daily_avg_bytes"`
	CalibratedAt      int64   `json:"calibrated_at"`
	CalibratedNote    string  `json:"calibrated_note"`
	DismissedSMSID    int64   `json:"dismissed_sms_id"`
	LastSeenAt        int64   `json:"last_seen_at"`
}

type SIMProfileUpdate struct {
	ProfileID         string
	Alias             *string
	PhoneNumber       *string
	MonthlyQuotaBytes *int64
	ReserveBytes      *int64
	MonthStartDay     *int
	UsedBytes         *int64
	CalibratedNote    string
	ResetAnchorTo     *int64 // when synced to CPE, update last_cpe_month_tot to match
	DismissedSMSID    *int64
}

func ProfileIDForICCID(iccid string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(iccid)))
	return hex.EncodeToString(sum[:])[:12]
}

func MaskICCID(iccid string) (masked, tail string) {
	s := strings.TrimSpace(iccid)
	if len(s) <= 4 {
		return s, s
	}
	tail = s[len(s)-4:]
	if len(s) <= 8 {
		return "****" + tail, tail
	}
	return s[:4] + "****" + tail, tail
}

func clampStartDay(d int) int {
	if d < 1 || d > 28 {
		return 1
	}
	return d
}

// ComputeBillingCycle returns the current billing cycle start key ("YYYY-MM-DD"),
// whole days remaining until reset (>=1), and next reset date string ("MM月DD日").
func ComputeBillingCycle(now time.Time, startDay int) (cycleKey string, daysLeft int, nextResetDate string) {
	sd := clampStartDay(startDay)
	loc := now.Location()
	y, m, d := now.Date()
	var start, next time.Time
	if d >= sd {
		start = time.Date(y, m, sd, 0, 0, 0, 0, loc)
		next = time.Date(y, m+1, sd, 0, 0, 0, 0, loc)
	} else {
		start = time.Date(y, m-1, sd, 0, 0, 0, 0, loc)
		next = time.Date(y, m, sd, 0, 0, 0, 0, loc)
	}
	todayStart := time.Date(y, m, d, 0, 0, 0, 0, loc)
	daysLeft = int(next.Sub(todayStart).Hours() / 24)
	if daysLeft < 1 {
		daysLeft = 1
	}
	return start.Format("2006-01-02"), daysLeft, fmt.Sprintf("%d月%d日", int(next.Month()), next.Day())
}

func (p *SIMProfile) ToView(now time.Time, activeICCID string) SIMProfileView {
	masked, tail := MaskICCID(p.ICCID)
	_, daysLeft, nextReset := ComputeBillingCycle(now, p.MonthStartDay)

	reserve := p.ReserveBytes
	if reserve < 0 {
		reserve = 0
	}
	effCap := p.MonthlyQuotaBytes - reserve
	if effCap < 0 {
		effCap = 0
	}
	rawRemain := p.MonthlyQuotaBytes - p.UsedBytes
	if rawRemain < 0 {
		rawRemain = 0
	}
	usableRemain := effCap - p.UsedBytes
	if usableRemain < 0 {
		usableRemain = 0
	}

	var usedPct, usablePct float64
	if p.MonthlyQuotaBytes > 0 {
		usedPct = float64(p.UsedBytes) * 100 / float64(p.MonthlyQuotaBytes)
	}
	if effCap > 0 {
		usablePct = float64(p.UsedBytes) * 100 / float64(effCap)
	} else if p.MonthlyQuotaBytes > 0 {
		usablePct = usedPct
	}

	var dailyAvg int64
	if daysLeft > 0 && usableRemain > 0 {
		dailyAvg = usableRemain / int64(daysLeft)
	}

	alias := strings.TrimSpace(p.Alias)
	if alias == "" {
		if p.CarrierName != "" && tail != "" {
			alias = p.CarrierName + " · " + tail
		} else if tail != "" {
			alias = "SIM · " + tail
		} else {
			alias = "默认 SIM 卡"
		}
	}

	return SIMProfileView{
		ProfileID:         p.ProfileID,
		ICCIDMasked:       masked,
		ICCIDTail:         tail,
		IsActive:          activeICCID != "" && p.ICCID == activeICCID,
		Alias:             alias,
		PhoneNumber:       strings.TrimSpace(p.PhoneNumber),
		CarrierName:       p.CarrierName,
		PLMN:              p.PLMN,
		MonthlyQuotaBytes: p.MonthlyQuotaBytes,
		ReserveBytes:      reserve,
		EffectiveCapBytes: effCap,
		MonthStartDay:     clampStartDay(p.MonthStartDay),
		CycleKey:          p.CycleKey,
		UsedBytes:         p.UsedBytes,
		RawRemainBytes:    rawRemain,
		UsableRemainBytes: usableRemain,
		UsedPercent:       usedPct,
		UsablePercent:     usablePct,
		ReserveWarning:    p.MonthlyQuotaBytes > 0 && p.UsedBytes >= effCap,
		QuotaExceeded:     p.MonthlyQuotaBytes > 0 && p.UsedBytes >= p.MonthlyQuotaBytes,
		DaysLeft:          daysLeft,
		NextResetDate:     nextReset,
		DailyAvgBytes:     dailyAvg,
		CalibratedAt:      p.CalibratedAt,
		CalibratedNote:    p.CalibratedNote,
		DismissedSMSID:    p.DismissedSMSID,
		LastSeenAt:        p.LastSeenAt,
	}
}

func scanSIMProfile(row interface{ Scan(dest ...any) error }) (*SIMProfile, error) {
	var p SIMProfile
	err := row.Scan(
		&p.ICCID, &p.ProfileID, &p.Alias, &p.PhoneNumber, &p.CarrierName, &p.PLMN,
		&p.MonthlyQuotaBytes, &p.ReserveBytes, &p.MonthStartDay, &p.CycleKey,
		&p.UsedBytes, &p.LastCPEMonthTot, &p.CalibratedAt, &p.CalibratedNote,
		&p.DismissedSMSID, &p.LastSeenAt, &p.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

const simProfileCols = `iccid, profile_id, alias, phone_number, carrier_name, plmn,
	monthly_quota_bytes, reserve_bytes, month_start_day, cycle_key,
	used_bytes, last_cpe_month_tot, calibrated_at, calibrated_note,
	dismissed_sms_id, last_seen_at, created_at`

// SyncActiveSIM tracks per-SIM usage by ICCID using positive CPE deltas.
// Handles initial bootstrap, SIM swaps without cross-bleeding, CPE reboot/reset preservation, and billing cycle rollovers.
func (s *Store) SyncActiveSIM(now time.Time, iccid, carrierName, plmn string, cpeMonthTotal, cpeMonthLimit int64, cpeMonthStartDay int) (*SIMProfileView, bool, error) {
	iccid = strings.TrimSpace(iccid)
	if iccid == "" {
		return nil, false, nil
	}
	if cpeMonthTotal < 0 {
		cpeMonthTotal = 0
	}
	if cpeMonthLimit < 0 {
		cpeMonthLimit = 0
	}

	lastActive := s.GetMeta("last_active_iccid")
	swapped := lastActive != "" && lastActive != iccid

	existing, err := scanSIMProfile(s.db.QueryRow(`SELECT `+simProfileCols+` FROM sim_profiles WHERE iccid = ?`, iccid))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, false, err
	}

	if existing == nil {
		var totalProfiles int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM sim_profiles`).Scan(&totalProfiles)

		_, tail := MaskICCID(iccid)
		alias := "SIM · " + tail
		if strings.TrimSpace(carrierName) != "" {
			alias = strings.TrimSpace(carrierName) + " · " + tail
		}

		startDay := 1
		quota := int64(0)
		used := int64(0)
		note := ""

		// Very first SIM ever seen: bootstrap seamlessly from CPE's existing readings.
		// Any subsequent brand-new SIM (SIM swap): start clean at 0 without inheriting previous card's bytes!
		if totalProfiles == 0 {
			startDay = clampStartDay(cpeMonthStartDay)
			if cpeMonthLimit > 0 {
				quota = cpeMonthLimit
			}
			used = cpeMonthTotal
		} else {
			swapped = true
			note = "检测到新卡，已独立建档"
		}

		cycleKey, _, _ := ComputeBillingCycle(now, startDay)
		p := &SIMProfile{
			ICCID:             iccid,
			ProfileID:         ProfileIDForICCID(iccid),
			Alias:             alias,
			CarrierName:       strings.TrimSpace(carrierName),
			PLMN:              strings.TrimSpace(plmn),
			MonthlyQuotaBytes: quota,
			ReserveBytes:      DefaultReserveBytes,
			MonthStartDay:     startDay,
			CycleKey:          cycleKey,
			UsedBytes:         used,
			LastCPEMonthTot:   cpeMonthTotal,
			CalibratedAt:      0,
			CalibratedNote:    note,
			DismissedSMSID:    0,
			LastSeenAt:        now.Unix(),
			CreatedAt:         now.Unix(),
		}
		_, err = s.db.Exec(`INSERT INTO sim_profiles (`+simProfileCols+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			p.ICCID, p.ProfileID, p.Alias, p.PhoneNumber, p.CarrierName, p.PLMN,
			p.MonthlyQuotaBytes, p.ReserveBytes, p.MonthStartDay, p.CycleKey,
			p.UsedBytes, p.LastCPEMonthTot, p.CalibratedAt, p.CalibratedNote,
			p.DismissedSMSID, p.LastSeenAt, p.CreatedAt,
		)
		if err != nil {
			return nil, swapped, err
		}
		_ = s.SetMeta("last_active_iccid", iccid)
		v := p.ToView(now, iccid)
		return &v, swapped, nil
	}

	// Existing SIM profile: handle rollover, SIM swap re-anchor, and positive delta accumulation.
	curCycle, _, _ := ComputeBillingCycle(now, existing.MonthStartDay)
	if existing.CycleKey != "" && existing.CycleKey != curCycle {
		existing.CycleKey = curCycle
		existing.UsedBytes = 0
		existing.LastCPEMonthTot = cpeMonthTotal
		existing.CalibratedAt = 0
		existing.CalibratedNote = "新账期自动归零"
	} else {
		if existing.CycleKey == "" {
			existing.CycleKey = curCycle
		}
		if swapped {
			// Switched back from another SIM: preserve this card's used_bytes and re-anchor to current CPE counter.
			existing.LastCPEMonthTot = cpeMonthTotal
		} else if existing.LastCPEMonthTot >= 0 {
			if cpeMonthTotal >= existing.LastCPEMonthTot {
				delta := cpeMonthTotal - existing.LastCPEMonthTot
				existing.UsedBytes += delta
			}
			// If cpeMonthTotal < LastCPEMonthTot (CPE rebooted/cleared/recalibrated), keep UsedBytes intact and re-anchor!
			existing.LastCPEMonthTot = cpeMonthTotal
		} else {
			existing.LastCPEMonthTot = cpeMonthTotal
		}
	}

	if strings.TrimSpace(carrierName) != "" {
		existing.CarrierName = strings.TrimSpace(carrierName)
	}
	if strings.TrimSpace(plmn) != "" {
		existing.PLMN = strings.TrimSpace(plmn)
	}
	existing.LastSeenAt = now.Unix()

	_, err = s.db.Exec(`UPDATE sim_profiles
		SET carrier_name=?, plmn=?, cycle_key=?, used_bytes=?, last_cpe_month_tot=?,
		    calibrated_at=?, calibrated_note=?, last_seen_at=?
		WHERE iccid=?`,
		existing.CarrierName, existing.PLMN, existing.CycleKey, existing.UsedBytes,
		existing.LastCPEMonthTot, existing.CalibratedAt, existing.CalibratedNote,
		existing.LastSeenAt, existing.ICCID,
	)
	if err != nil {
		return nil, swapped, err
	}
	if lastActive != iccid {
		_ = s.SetMeta("last_active_iccid", iccid)
	}
	v := existing.ToView(now, iccid)
	return &v, swapped, nil
}

func (s *Store) ListSIMProfiles(now time.Time, activeICCID string) ([]SIMProfileView, error) {
	rows, err := s.db.Query(`SELECT ` + simProfileCols + ` FROM sim_profiles ORDER BY last_seen_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var active []SIMProfileView
	var others []SIMProfileView
	for rows.Next() {
		p, err := scanSIMProfile(rows)
		if err != nil {
			continue
		}
		v := p.ToView(now, activeICCID)
		if v.IsActive {
			active = append(active, v)
		} else {
			others = append(others, v)
		}
	}
	return append(active, others...), nil
}

func (s *Store) GetSIMProfileByID(profileID string) (*SIMProfile, error) {
	p, err := scanSIMProfile(s.db.QueryRow(`SELECT `+simProfileCols+` FROM sim_profiles WHERE profile_id = ?`, strings.TrimSpace(profileID)))
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (s *Store) GetSIMProfileByICCID(iccid string) (*SIMProfile, error) {
	p, err := scanSIMProfile(s.db.QueryRow(`SELECT `+simProfileCols+` FROM sim_profiles WHERE iccid = ?`, strings.TrimSpace(iccid)))
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (s *Store) UpdateSIMProfile(now time.Time, activeICCID string, u SIMProfileUpdate) (*SIMProfileView, error) {
	var p *SIMProfile
	var err error
	if strings.TrimSpace(u.ProfileID) != "" {
		p, err = s.GetSIMProfileByID(u.ProfileID)
	} else if activeICCID != "" {
		p, err = s.GetSIMProfileByICCID(activeICCID)
	} else {
		return nil, errors.New("未指定 SIM 卡档案")
	}
	if err != nil {
		return nil, fmt.Errorf("未找到对应的 SIM 卡档案: %w", err)
	}

	if u.Alias != nil {
		p.Alias = strings.TrimSpace(*u.Alias)
	}
	if u.PhoneNumber != nil {
		p.PhoneNumber = strings.TrimSpace(*u.PhoneNumber)
	}
	if u.MonthlyQuotaBytes != nil {
		v := *u.MonthlyQuotaBytes
		if v < 0 {
			v = 0
		}
		p.MonthlyQuotaBytes = v
	}
	if u.ReserveBytes != nil {
		v := *u.ReserveBytes
		if v < 0 {
			v = 0
		}
		p.ReserveBytes = v
	}
	if u.MonthStartDay != nil {
		p.MonthStartDay = clampStartDay(*u.MonthStartDay)
		p.CycleKey, _, _ = ComputeBillingCycle(now, p.MonthStartDay)
	}
	if u.UsedBytes != nil {
		v := *u.UsedBytes
		if v < 0 {
			v = 0
		}
		p.UsedBytes = v
		p.CalibratedAt = now.Unix()
		if strings.TrimSpace(u.CalibratedNote) != "" {
			p.CalibratedNote = strings.TrimSpace(u.CalibratedNote)
		} else {
			p.CalibratedNote = "手动校准"
		}
	}
	if u.ResetAnchorTo != nil {
		p.LastCPEMonthTot = *u.ResetAnchorTo
	}
	if u.DismissedSMSID != nil && *u.DismissedSMSID > p.DismissedSMSID {
		p.DismissedSMSID = *u.DismissedSMSID
	}

	_, err = s.db.Exec(`UPDATE sim_profiles
		SET alias=?, phone_number=?, monthly_quota_bytes=?, reserve_bytes=?, month_start_day=?, cycle_key=?,
		    used_bytes=?, last_cpe_month_tot=?, calibrated_at=?, calibrated_note=?, dismissed_sms_id=?
		WHERE iccid=?`,
		p.Alias, p.PhoneNumber, p.MonthlyQuotaBytes, p.ReserveBytes, p.MonthStartDay, p.CycleKey,
		p.UsedBytes, p.LastCPEMonthTot, p.CalibratedAt, p.CalibratedNote, p.DismissedSMSID,
		p.ICCID,
	)
	if err != nil {
		return nil, err
	}
	v := p.ToView(now, activeICCID)
	return &v, nil
}

func (s *Store) DismissTrafficSMS(iccid string, smsID int64) error {
	if strings.TrimSpace(iccid) == "" || smsID <= 0 {
		return nil
	}
	_, err := s.db.Exec(`UPDATE sim_profiles SET dismissed_sms_id = MAX(dismissed_sms_id, ?) WHERE iccid = ?`, smsID, strings.TrimSpace(iccid))
	return err
}

func (s *Store) DeleteSIMProfile(profileID, activeICCID string) error {
	p, err := s.GetSIMProfileByID(profileID)
	if err != nil {
		return errors.New("未找到该 SIM 卡档案")
	}
	if activeICCID != "" && p.ICCID == activeICCID {
		return errors.New("无法删除当前正在使用的 SIM 卡档案")
	}
	_, err = s.db.Exec(`DELETE FROM sim_profiles WHERE profile_id = ?`, p.ProfileID)
	return err
}

func (s *Store) ListRecentInboxSMS(limit int) ([]SMSRecord, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := s.db.Query(`
		SELECT id, fingerprint, cpe_id, phone, sender, otp_code, content, sms_time, received_at, is_sent, pushed, push_title, push_error
		FROM sms_messages
		WHERE is_sent = 0
		ORDER BY sms_time DESC, id DESC
		LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SMSRecord
	for rows.Next() {
		var r SMSRecord
		var isSent, pushed int
		if err := rows.Scan(&r.ID, &r.Fingerprint, &r.CPEID, &r.Phone, &r.Sender, &r.OTPCode, &r.Content, &r.SMSTime, &r.ReceivedAt, &isSent, &pushed, &r.PushTitle, &r.PushError); err != nil {
			continue
		}
		r.IsSent = isSent != 0
		r.Pushed = pushed
		out = append(out, r)
	}
	return out, nil
}

func ensureSIMProfileColumns(db *sql.DB) error {
	rows, err := db.Query(`PRAGMA table_info(sim_profiles)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	hasPhone := false
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil {
			if strings.EqualFold(name, "phone_number") {
				hasPhone = true
			}
		}
	}
	if !hasPhone {
		if _, err := db.Exec(`ALTER TABLE sim_profiles ADD COLUMN phone_number TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}
	return nil
}

// RememberSIMPhoneIfEmpty caches a live CPE-reported phone number onto the SIM profile
// when no phone number has been recorded yet, so future CPE reboots don't blank out the UI.
func (s *Store) RememberSIMPhoneIfEmpty(iccid, phone string) error {
	iccid = strings.TrimSpace(iccid)
	phone = strings.TrimSpace(phone)
	if iccid == "" || phone == "" {
		return nil
	}
	_, err := s.db.Exec(`UPDATE sim_profiles SET phone_number = ? WHERE iccid = ? AND TRIM(phone_number) = ''`, phone, iccid)
	return err
}
