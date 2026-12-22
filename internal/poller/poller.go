package poller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"fiberhome-cpe-monitor/internal/cpe"
	"fiberhome-cpe-monitor/internal/notify"
	"fiberhome-cpe-monitor/internal/store"
)

type Config struct {
	CPEHost          string
	CPEUsername      string
	CPEPassword      string
	PushPlusToken    string
	SMSInterval      time.Duration
	RFInterval       time.Duration
	YieldDuration    time.Duration
	MarkSMSRead      bool
	AllowWebSettings bool
	PushMode         string // "otp" (default) | "all"
}

type SettingsView struct {
	AllowWebSettings bool   `json:"allow_web_settings"`
	CPEHost          string `json:"cpe_host"`
	CPEUsername      string `json:"cpe_username"`
	HasCPEPassword   bool   `json:"has_cpe_password"`
	HasPushPlusToken bool   `json:"has_pushplus_token"`
	SMSIntervalSec   int    `json:"sms_interval_sec"`
	RFIntervalSec    int    `json:"rf_interval_sec"`
	YieldMinutes     int    `json:"yield_minutes"`
	MarkSMSRead      bool   `json:"mark_sms_read"`
	PushMode         string `json:"push_mode"`
}

type SettingsUpdate struct {
	CPEHost            string `json:"cpe_host"`
	CPEUsername        string `json:"cpe_username"`
	CPEPassword        string `json:"cpe_password"`
	ClearCPEPassword   bool   `json:"clear_cpe_password"`
	PushPlusToken      string `json:"pushplus_token"`
	ClearPushPlusToken bool   `json:"clear_pushplus_token"`
	SMSIntervalSec     int    `json:"sms_interval_sec"`
	RFIntervalSec      int    `json:"rf_interval_sec"`
	YieldMinutes       int    `json:"yield_minutes"`
	MarkSMSRead        *bool  `json:"mark_sms_read"`
	PushMode           string `json:"push_mode"`
}

type StatusView struct {
	State             string                 `json:"state"` // watching | yielding | unconfigured | connecting | error
	LastError         string                 `json:"last_error"`
	YieldUntil        int64                  `json:"yield_until"`
	YieldRemainSec    int64                  `json:"yield_remain_sec"`
	LastSyncAt        int64                  `json:"last_sync_at"`
	SMSIntervalSec    int                    `json:"sms_interval_sec"`
	YieldMinutes      int                    `json:"yield_minutes"`
	PushConfigured    bool                   `json:"push_configured"`
	PushMode          string                 `json:"push_mode"`
	AllowWebSettings  bool                   `json:"allow_web_settings"`
	CPEHost           string                 `json:"cpe_host"`
	Snapshot          *cpe.Snapshot          `json:"snapshot"`
	SMSStats          store.SMSStats         `json:"sms_stats"`
	LatestOTP         *store.SMSRecord       `json:"latest_otp"`
	ActiveSIM         *store.SIMProfileView  `json:"active_sim"`
	SIMProfiles       []store.SIMProfileView `json:"sim_profiles"`
	TrafficSMSHint    *cpe.TrafficSMSHint    `json:"traffic_sms_hint"`
	AutoAdaptCPELimit bool                   `json:"auto_adapt_cpe_limit"`
}

type TrafficProfileUpdateReq struct {
	ProfileID         string   `json:"profile_id"`
	Alias             *string  `json:"alias"`
	PhoneNumber       *string  `json:"phone_number"`
	MonthlyQuotaGB    *float64 `json:"monthly_quota_gb"`
	ReserveGB         *float64 `json:"reserve_gb"`
	MonthStartDay     *int     `json:"month_start_day"`
	CalibrateMode     string   `json:"calibrate_mode"` // "" | "none" | "used" | "remain"
	CalibrateValue    *float64 `json:"calibrate_value"`
	CalibrateUnit     string   `json:"calibrate_unit"` // "GB" | "MB"
	CalibratedNote    string   `json:"calibrated_note"`
	SyncUsedToCPE     bool     `json:"sync_used_to_cpe"`
	SyncLimitToCPE    bool     `json:"sync_limit_to_cpe"`
	DeductReserve     *bool    `json:"deduct_reserve"`
	SyncStartDayCPE   bool     `json:"sync_start_day_cpe"`
	SaveFlash         bool     `json:"save_flash"`
	AutoAdaptCPELimit *bool    `json:"auto_adapt_cpe_limit"`
}

type CPETrafficLimitsReq struct {
	MonthStartDay     *int     `json:"month_start_day"`
	MonthLimitEnable  *bool    `json:"month_limit_enable"`
	MonthLimitGB      *float64 `json:"month_limit_gb"`
	TodayLimitEnable  *bool    `json:"today_limit_enable"`
	TodayLimitMB      *float64 `json:"today_limit_mb"`
	SaveFlash         bool     `json:"save_flash"`
	AutoAdaptCPELimit *bool    `json:"auto_adapt_cpe_limit"`
}

type Poller struct {
	cfg    Config
	client *cpe.Client
	store  *store.Store
	push   *notify.PushPlus

	cpeMu         sync.Mutex
	lastHeartbeat time.Time
	lastRelogin   time.Time

	reloginCooldown time.Duration

	stateMu      sync.RWMutex
	state        string
	lastError    string
	yieldUntil   time.Time
	lastSyncAt   time.Time
	lastSMSSync  time.Time
	lastRFSync   time.Time
	lastIPSync   time.Time
	publicIP     string
	publicIPInfo string
	snapshot     *cpe.Snapshot
	rawDebug     map[string]any

	wakeCh chan struct{}
}

func New(cfg Config, client *cpe.Client, st *store.Store, push *notify.PushPlus) *Poller {
	if cfg.SMSInterval <= 0 {
		cfg.SMSInterval = 3 * time.Second
	}
	if cfg.RFInterval <= 0 {
		cfg.RFInterval = 30 * time.Second
	}
	if cfg.YieldDuration <= 0 {
		cfg.YieldDuration = 10 * time.Minute
	}
	cfg.PushMode = normalizePushMode(cfg.PushMode)
	initState := "connecting"
	if strings.TrimSpace(cfg.CPEPassword) == "" {
		initState = "unconfigured"
	}
	return &Poller{
		cfg:             cfg,
		client:          client,
		store:           st,
		push:            push,
		reloginCooldown: 30 * time.Second,
		state:           initState,
		rawDebug:        make(map[string]any),
		wakeCh:          make(chan struct{}, 1),
	}
}

func (p *Poller) Run(ctx context.Context) {
	// Fetch unauthenticated model info + public IP immediately so UI is informative right away
	p.refreshPublicIP()
	p.fetchUnauthBasicInfo()

	curInterval := p.getSMSInterval()
	ticker := time.NewTicker(curInterval)
	defer ticker.Stop()

	// Run initial tick immediately
	p.tick(true)

	for {
		select {
		case <-ctx.Done():
			p.cpeMu.Lock()
			p.client.Logout()
			p.cpeMu.Unlock()
			return
		case <-ticker.C:
			if next := p.getSMSInterval(); next != curInterval {
				curInterval = next
				ticker.Reset(curInterval)
			}
			p.tick(false)
		case <-p.wakeCh:
			if next := p.getSMSInterval(); next != curInterval {
				curInterval = next
				ticker.Reset(curInterval)
			}
			p.tick(true)
		}
	}
}

func (p *Poller) TriggerRefresh() error {
	p.stateMu.RLock()
	st := p.state
	until := p.yieldUntil
	p.stateMu.RUnlock()

	if st == "unconfigured" {
		p.refreshPublicIP()
		p.fetchUnauthBasicInfo()
		return errors.New("尚未配置 CPE 登录密码，请先运行初始化脚本")
	}
	if time.Now().Before(until) {
		return fmt.Errorf("当前处于网页登录避让期，剩余 %d 秒（可点「立即恢复监听」取消避让）", int(time.Until(until).Seconds()))
	}
	p.tick(true)
	return nil
}

func (p *Poller) ResumeNow() {
	p.stateMu.Lock()
	p.yieldUntil = time.Time{}
	if p.state == "yielding" {
		p.state = "connecting"
		p.lastError = ""
	}
	p.stateMu.Unlock()
	p.signalWake()
}

func (p *Poller) YieldNow(d time.Duration) {
	if d <= 0 {
		d = p.cfg.YieldDuration
	}
	p.cpeMu.Lock()
	p.client.Logout()
	p.lastHeartbeat = time.Time{}
	p.lastRelogin = time.Time{}
	p.cpeMu.Unlock()

	p.stateMu.Lock()
	p.yieldUntil = time.Now().Add(d)
	p.state = "yielding"
	p.lastError = "已手动暂停监听，可安全登录 192.168.8.1"
	p.stateMu.Unlock()
}

func (p *Poller) ReconnectCellular() error {
	p.stateMu.RLock()
	st := p.state
	allowed := p.cfg.AllowWebSettings
	p.stateMu.RUnlock()
	if !allowed {
		return errors.New("当前为只读模式（ALLOW_WEB_SETTINGS=false）")
	}
	if st == "unconfigured" {
		return errors.New("尚未配置 CPE 登录密码")
	}

	p.cpeMu.Lock()
	defer p.cpeMu.Unlock()

	log.Printf("[poller] triggering cellular reconnect via airplane mode toggle...")
	if err := p.callWithAuthRetryLocked(func() error {
		return p.client.ReconnectCellular()
	}); err != nil {
		p.handleAuthErr(err)
		return err
	}
	// Clear cached IP and trigger delayed refresh after modem re-registers
	p.stateMu.Lock()
	p.lastIPSync = time.Time{}
	p.lastRFSync = time.Time{}
	p.stateMu.Unlock()

	go func() {
		time.Sleep(10 * time.Second)
		p.refreshPublicIP()
		p.signalWake()
	}()
	return nil
}

func (p *Poller) SendTestPush() error {
	p.stateMu.RLock()
	pp := p.push
	p.stateMu.RUnlock()
	if pp == nil || !pp.Enabled() {
		return errors.New("尚未配置 PushPlus Token")
	}
	title := cpe.BuildPushTitle("CPE 监控台测试", "839204")
	nowStr := time.Now().Format("2006-01-02 15:04:05")
	return pp.SendSMS(
		title,
		"CPE 监控台测试",
		"cpe-monitor",
		"839204",
		"【CPE 监控台测试】这是一条测试推送，验证 PushPlus 微信通知标题直接展示验证码 839204。",
		nowStr,
	)
}

func (p *Poller) Status() StatusView {
	p.stateMu.RLock()
	defer p.stateMu.RUnlock()

	var remain int64
	if !p.yieldUntil.IsZero() {
		if d := time.Until(p.yieldUntil); d > 0 {
			remain = int64(d.Seconds())
		}
	}
	var snapCopy *cpe.Snapshot
	if p.snapshot != nil {
		cp := *p.snapshot
		cp.PublicIP = p.publicIP
		cp.PublicIPInfo = p.publicIPInfo
		snapCopy = &cp
	} else {
		snapCopy = &cpe.Snapshot{
			ModelName:    "LG6851F",
			PublicIP:     p.publicIP,
			PublicIPInfo: p.publicIPInfo,
		}
	}
	latestOTP, _ := p.store.LatestOTP()
	now := time.Now()
	activeICCID := strings.TrimSpace(snapCopy.ICCID)
	profiles, _ := p.store.ListSIMProfiles(now, activeICCID)
	var activeSIM *store.SIMProfileView
	for i := range profiles {
		if profiles[i].IsActive {
			cp := profiles[i]
			activeSIM = &cp
			break
		}
	}
	if strings.TrimSpace(snapCopy.PhoneNumber) == "" && activeSIM != nil && strings.TrimSpace(activeSIM.PhoneNumber) != "" {
		snapCopy.PhoneNumber = strings.TrimSpace(activeSIM.PhoneNumber)
	}
	trafficHint := p.findLatestTrafficSMSHint(activeSIM, snapCopy)
	return StatusView{
		State:             p.state,
		LastError:         p.lastError,
		YieldUntil:        unixOrZero(p.yieldUntil),
		YieldRemainSec:    remain,
		LastSyncAt:        unixOrZero(p.lastSyncAt),
		SMSIntervalSec:    int(p.cfg.SMSInterval.Seconds()),
		YieldMinutes:      int(p.cfg.YieldDuration.Minutes()),
		PushConfigured:    p.push.Enabled(),
		PushMode:          normalizePushMode(p.cfg.PushMode),
		AllowWebSettings:  p.cfg.AllowWebSettings,
		CPEHost:           p.cfg.CPEHost,
		Snapshot:          snapCopy,
		SMSStats:          p.store.SMSStats(),
		LatestOTP:         latestOTP,
		ActiveSIM:         activeSIM,
		SIMProfiles:       profiles,
		TrafficSMSHint:    trafficHint,
		AutoAdaptCPELimit: p.store.GetMeta("cfg_auto_adapt_cpe_limit") == "1",
	}
}

func (p *Poller) RawDebug() map[string]any {
	p.stateMu.RLock()
	defer p.stateMu.RUnlock()
	out := make(map[string]any, len(p.rawDebug))
	for k, v := range p.rawDebug {
		out[k] = v
	}
	return out
}

func (p *Poller) signalWake() {
	select {
	case p.wakeCh <- struct{}{}:
	default:
	}
}

func (p *Poller) fetchUnauthBasicInfo() {
	p.cpeMu.Lock()
	model, mac, err := p.client.GetBasicDeviceInfo()
	p.cpeMu.Unlock()
	if err != nil {
		return
	}
	p.stateMu.Lock()
	if p.snapshot == nil {
		p.snapshot = &cpe.Snapshot{ModelName: model, MAC: mac}
	} else {
		if p.snapshot.ModelName == "" {
			p.snapshot.ModelName = model
		}
		if p.snapshot.MAC == "" {
			p.snapshot.MAC = mac
		}
	}
	p.stateMu.Unlock()
}

func (p *Poller) tick(forceFull bool) {
	p.stateMu.RLock()
	cfg := p.cfg
	yieldUntil := p.yieldUntil
	lastRF := p.lastRFSync
	lastSMS := p.lastSMSSync
	lastIP := p.lastIPSync
	p.stateMu.RUnlock()

	if strings.TrimSpace(cfg.CPEPassword) == "" {
		if time.Since(lastIP) >= 2*time.Minute {
			p.refreshPublicIP()
		}
		return
	}

	now := time.Now()
	if now.Before(yieldUntil) {
		return
	}

	if forceFull || now.Sub(lastIP) >= 2*time.Minute {
		p.refreshPublicIP()
	}

	p.cpeMu.Lock()
	defer p.cpeMu.Unlock()

	if err := p.ensureLoginLocked(); err != nil {
		p.handleAuthErr(err)
		return
	}

	// 1) Lightweight SMS flag check every tick; full SMS list on flag/force or 3m fallback
	// (3m stays safely below FiberHome LG6851F's 5m idle session timeout while keeping CPE CPU low).
	needSMSList := forceFull || lastSMS.IsZero() || now.Sub(lastSMS) >= 3*time.Minute
	if !needSMSList {
		var hasNew bool
		err := p.callWithAuthRetryLocked(func() error {
			var cerr error
			hasNew, cerr = p.client.CheckNewSMSFlag()
			return cerr
		})
		if err != nil {
			p.handleAuthErr(err)
			return
		}
		if hasNew {
			needSMSList = true
		}
	}
	if needSMSList {
		if err := p.callWithAuthRetryLocked(func() error {
			return p.syncSMSLocked()
		}); err != nil {
			p.handleAuthErr(err)
			return
		}
		p.stateMu.Lock()
		p.lastSMSSync = time.Now()
		p.stateMu.Unlock()
	}

	// 2) Full RF + CA + Device + Traffic snapshot every RFInterval (default 30s)
	if forceFull || now.Sub(lastRF) >= cfg.RFInterval {
		var snap *cpe.Snapshot
		var raw map[string]any
		err := p.callWithAuthRetryLocked(func() error {
			var ferr error
			snap, raw, ferr = p.client.FetchSnapshotOpts(forceFull)
			return ferr
		})
		if err != nil {
			p.handleAuthErr(err)
			return
		}
		p.stateMu.Lock()
		snap.PublicIP = p.publicIP
		snap.PublicIPInfo = p.publicIPInfo
		p.snapshot = snap
		if p.rawDebug != nil {
			if v, ok := p.rawDebug["sms_count"]; ok {
				raw["sms_count"] = v
			}
			if v, ok := p.rawDebug["sms_raw_sample"]; ok {
				raw["sms_raw_sample"] = v
			}
		}
		p.rawDebug = raw
		p.lastRFSync = time.Now()
		p.lastSyncAt = time.Now()
		p.state = "watching"
		p.lastError = ""
		p.stateMu.Unlock()

		if strings.TrimSpace(snap.ICCID) != "" {
			prof, swapped, serr := p.store.SyncActiveSIM(time.Now(), snap.ICCID, snap.CarrierName, snap.PLMN, snap.MonthTotalBytes, snap.MonthLimitBytes, snap.MonthStartDay)
			if strings.TrimSpace(snap.PhoneNumber) != "" {
				_ = p.store.RememberSIMPhoneIfEmpty(snap.ICCID, snap.PhoneNumber)
			}
			if serr != nil {
				log.Printf("[poller] sync sim profile error: %v", serr)
			} else if prof != nil {
				if swapped {
					log.Printf("[poller] SIM card swapped -> active=%s (%s) used=%d quota=%d", prof.Alias, prof.ICCIDMasked, prof.UsedBytes, prof.MonthlyQuotaBytes)
				}
				// Optional auto-adapt: keep CPE MonthThresholdBytes aligned to (CPE MonthTotalBytes + SIM UsableRemainBytes)
				// Uses >= 2 GB hysteresis so steady browsing causes zero flash writes, while swaps/calibrations/reboots self-heal.
				if cfg.AllowWebSettings && p.store.GetMeta("cfg_auto_adapt_cpe_limit") == "1" && prof.MonthlyQuotaBytes > 0 {
					desired := ComputeAdaptedCPELimitBytes(snap.MonthTotalBytes, prof.UsableRemainBytes)
					drift := snap.MonthLimitBytes - desired
					if drift < 0 {
						drift = -drift
					}
					const hysteresis int64 = 2 * 1024 * 1024 * 1024
					if !snap.MonthLimitEnable || drift >= hysteresis {
						en := true
						if aerr := p.client.SetTrafficLimits(nil, &en, &desired, nil, nil); aerr != nil {
							log.Printf("[poller] auto-adapt CPE month limit failed: %v", aerr)
						} else {
							log.Printf("[poller] auto-adapted CPE month limit -> %d GB (cpe_used=%.2fGB + sim_usable=%.2fGB)",
								desired/(1024*1024*1024),
								float64(snap.MonthTotalBytes)/(1024*1024*1024),
								float64(prof.UsableRemainBytes)/(1024*1024*1024))
							p.stateMu.Lock()
							if p.snapshot != nil {
								p.snapshot.MonthLimitEnable = true
								p.snapshot.MonthLimitBytes = desired
								p.snapshot.MonthExceeded = p.snapshot.MonthTotalBytes >= desired
							}
							p.stateMu.Unlock()
						}
					}
				}
			}
		}
		if snap.HasRSRP || snap.HasSINR {
			_ = p.store.InsertRFSample(store.RFSample{
				TS:       snap.FetchedAt,
				WorkMode: snap.WorkMode,
				Band:     snap.Band,
				PCI:      snap.PCI,
				RSRP:     snap.RSRP,
				SINR:     snap.SINR,
				RSRQ:     snap.RSRQ,
				CQI:      snap.CQI,
				Temp5G:   snap.Temp5G,
				PublicIP: snap.PublicIP,
			})
			p.store.PruneRFSamples(7)
		}
	} else {
		p.stateMu.Lock()
		p.lastSyncAt = time.Now()
		p.state = "watching"
		p.lastError = ""
		p.stateMu.Unlock()
	}

	// 3) Lightweight periodic heartbeat keepalive every 60s while logged in
	if p.client.IsLoggedInFlag() && (p.lastHeartbeat.IsZero() || time.Since(p.lastHeartbeat) >= 60*time.Second) {
		_ = p.client.Heartbeat()
		p.lastHeartbeat = time.Now()
	}
}

func (p *Poller) ensureLoginLocked() error {
	if p.client.IsLoggedInFlag() {
		return nil
	}
	p.stateMu.RLock()
	u, pw, h := p.cfg.CPEUsername, p.cfg.CPEPassword, p.cfg.CPEHost
	p.stateMu.RUnlock()
	if err := p.client.Login(u, pw); err != nil {
		return err
	}
	p.lastHeartbeat = time.Now()
	log.Printf("[poller] logged in to FiberHome CPE %s", h)
	return nil
}

// callWithAuthRetryLocked executes fn once; if the CPE reports ErrAuthExpired
// (e.g. idle session timeout or CPE reboot), it safely attempts ONE silent Login().
// On FiberHome LG6851F, DO_WEB_LOGIN rejects a second session with result=1
// (ErrOtherLoggedIn) without kicking an active browser user, so:
//   - Login() == nil              -> nobody is logged into 192.168.8.1; retry fn once silently
//   - Login() == ErrOtherLoggedIn -> another web user is active; propagate to trigger yield
//   - Cooldown active / retry still expired -> do not loop; propagate ErrAuthExpired
func (p *Poller) callWithAuthRetryLocked(fn func() error) error {
	if err := p.ensureLoginLocked(); err != nil {
		return err
	}
	err := fn()
	if !errors.Is(err, cpe.ErrAuthExpired) {
		return err
	}
	cooldown := p.reloginCooldown
	if cooldown <= 0 {
		cooldown = 30 * time.Second
	}
	if !p.lastRelogin.IsZero() && time.Since(p.lastRelogin) < cooldown {
		return err
	}
	p.lastRelogin = time.Now()
	p.stateMu.RLock()
	u, pw, h := p.cfg.CPEUsername, p.cfg.CPEPassword, p.cfg.CPEHost
	p.stateMu.RUnlock()
	if lerr := p.client.Login(u, pw); lerr != nil {
		return lerr
	}
	p.lastHeartbeat = time.Now()
	log.Printf("[poller] CPE session expired with no other web user active; silently re-logged in to %s", h)
	return fn()
}

func (p *Poller) syncSMSLocked() error {
	msgs, rawSMS, err := p.client.GetSMSList()
	if err != nil {
		return err
	}
	p.stateMu.Lock()
	if p.rawDebug == nil {
		p.rawDebug = make(map[string]any)
	}
	p.rawDebug["sms_count"] = len(msgs)
	if rawSMS != nil {
		p.rawDebug["sms_raw_sample"] = rawSMS
	}
	p.stateMu.Unlock()

	baselineDone := p.store.GetMeta("baseline_synced") == "1"

	// Process oldest-first so notifications arrive in chronological order
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		title := cpe.BuildPushTitle(m.Sender, m.OTPCode)
		initPushed := 0
		if !baselineDone || m.IsSent {
			initPushed = 2 // archived baseline or outgoing SMS -> do not push
		}
		inserted, _, err := p.store.InsertSMSIfNew(store.SMSRecord{
			Fingerprint: m.Fingerprint,
			CPEID:       m.CPEID,
			Phone:       m.Phone,
			Sender:      m.Sender,
			OTPCode:     m.OTPCode,
			Content:     m.Content,
			SMSTime:     m.Time,
			ReceivedAt:  time.Now().Unix(),
			IsSent:      m.IsSent,
			Pushed:      initPushed,
			PushTitle:   title,
		})
		if err != nil {
			log.Printf("[poller] insert sms failed: %v", err)
			continue
		}
		if !inserted || !baselineDone || m.IsSent {
			continue
		}

		// Brand-new incoming SMS -> push to PushPlus immediately!
		log.Printf("[poller] new SMS detected: sender=%q phone=%q otp=%q", m.Sender, m.Phone, m.OTPCode)
		p.stateMu.RLock()
		pp := p.push
		markRead := p.cfg.MarkSMSRead
		pushMode := normalizePushMode(p.cfg.PushMode)
		p.stateMu.RUnlock()
		if pushMode == "otp" && m.OTPCode == "" {
			log.Printf("[poller] non-OTP SMS archived only (push_mode=otp): sender=%q", m.Sender)
			_ = p.store.UpdateSMSPushStatus(m.Fingerprint, 3, title, "")
		} else if pp != nil && pp.Enabled() {
			if err := pp.SendSMS(title, m.Sender, m.Phone, m.OTPCode, m.Content, m.Time); err != nil {
				log.Printf("[poller] pushplus send failed: %v", err)
				_ = p.store.UpdateSMSPushStatus(m.Fingerprint, -1, title, err.Error())
			} else {
				log.Printf("[poller] pushplus sent: %s", title)
				_ = p.store.UpdateSMSPushStatus(m.Fingerprint, 1, title, "")
			}
		} else {
			_ = p.store.UpdateSMSPushStatus(m.Fingerprint, 0, title, "PushPlus Token 未配置")
		}
		if markRead && !m.IsRead && m.CPEID != "" {
			_ = p.client.MarkSMSRead(m.CPEID)
		}
	}

	if !baselineDone {
		_ = p.store.SetMeta("baseline_synced", "1")
		log.Printf("[poller] initial baseline SMS archive completed (%d messages)", len(msgs))
	}
	return nil
}

func (p *Poller) handleAuthErr(err error) {
	if errors.Is(err, cpe.ErrOtherLoggedIn) {
		p.stateMu.Lock()
		p.yieldUntil = time.Now().Add(p.cfg.YieldDuration)
		p.state = "yielding"
		p.lastError = "检测到其他终端登录了 CPE 后台，已自动避让以免冲突"
		p.stateMu.Unlock()
		log.Printf("[poller] %v -> yielding for %v", err, p.cfg.YieldDuration)
		return
	}
	if errors.Is(err, cpe.ErrAuthExpired) {
		p.stateMu.Lock()
		p.yieldUntil = time.Now().Add(p.cfg.YieldDuration)
		p.state = "yielding"
		p.lastError = "CPE 会话连续失效，已自动避让以免冲突"
		p.stateMu.Unlock()
		log.Printf("[poller] session expired repeatedly (%v) -> yielding for %v", err, p.cfg.YieldDuration)
		return
	}
	if errors.Is(err, cpe.ErrBadCreds) || errors.Is(err, cpe.ErrRateLimited) {
		p.stateMu.Lock()
		p.yieldUntil = time.Now().Add(2 * time.Minute)
		p.state = "error"
		p.lastError = err.Error()
		p.stateMu.Unlock()
		log.Printf("[poller] auth error: %v (backoff 2m)", err)
		return
	}
	p.stateMu.Lock()
	p.state = "error"
	p.lastError = err.Error()
	p.stateMu.Unlock()
	log.Printf("[poller] poll error: %v", err)
}

var reIPv4 = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)

func (p *Poller) refreshPublicIP() {
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	hc := &http.Client{
		Timeout: 4 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				return dialer.DialContext(ctx, "tcp4", addr)
			},
		},
	}
	endpoints := []string{"http://myip.ipip.net", "http://ip.3322.net"}
	for _, u := range endpoints {
		resp, err := hc.Get(u)
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		txt := strings.TrimSpace(string(b))
		if ip := reIPv4.FindString(txt); ip != "" {
			info := ""
			if idx := strings.Index(txt, "来自于："); idx >= 0 {
				info = strings.TrimSpace(txt[idx+len("来自于："):])
			}
			p.stateMu.Lock()
			p.publicIP = ip
			if info != "" {
				p.publicIPInfo = info
			}
			p.lastIPSync = time.Now()
			p.stateMu.Unlock()
			return
		}
	}
}

func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func (p *Poller) getSMSInterval() time.Duration {
	p.stateMu.RLock()
	defer p.stateMu.RUnlock()
	if p.cfg.SMSInterval <= 0 {
		return 3 * time.Second
	}
	return p.cfg.SMSInterval
}

func (p *Poller) GetSettings() SettingsView {
	p.stateMu.RLock()
	defer p.stateMu.RUnlock()
	return SettingsView{
		AllowWebSettings: p.cfg.AllowWebSettings,
		CPEHost:          p.cfg.CPEHost,
		CPEUsername:      p.cfg.CPEUsername,
		HasCPEPassword:   strings.TrimSpace(p.cfg.CPEPassword) != "",
		HasPushPlusToken: p.push != nil && p.push.Enabled(),
		SMSIntervalSec:   int(p.cfg.SMSInterval.Seconds()),
		RFIntervalSec:    int(p.cfg.RFInterval.Seconds()),
		YieldMinutes:     int(p.cfg.YieldDuration.Minutes()),
		MarkSMSRead:      p.cfg.MarkSMSRead,
		PushMode:         normalizePushMode(p.cfg.PushMode),
	}
}

func (p *Poller) UpdateSettings(u SettingsUpdate) error {
	p.stateMu.RLock()
	allowed := p.cfg.AllowWebSettings
	newCfg := p.cfg
	oldHost := p.cfg.CPEHost
	oldUser := p.cfg.CPEUsername
	oldPass := p.cfg.CPEPassword
	p.stateMu.RUnlock()

	if !allowed {
		return errors.New("当前服务已禁用网页修改配置（ALLOW_WEB_SETTINGS=false）")
	}

	if host := strings.TrimSpace(u.CPEHost); host != "" {
		if !strings.HasPrefix(host, "http://") && !strings.HasPrefix(host, "https://") {
			host = "http://" + host
		}
		newCfg.CPEHost = strings.TrimRight(host, "/")
	}
	if user := strings.TrimSpace(u.CPEUsername); user != "" {
		newCfg.CPEUsername = user
	}
	if u.ClearCPEPassword {
		newCfg.CPEPassword = ""
	} else if u.CPEPassword != "" {
		newCfg.CPEPassword = u.CPEPassword
	}
	if u.ClearPushPlusToken {
		newCfg.PushPlusToken = ""
	} else if tok := strings.TrimSpace(u.PushPlusToken); tok != "" {
		newCfg.PushPlusToken = tok
	}
	if u.SMSIntervalSec >= 2 && u.SMSIntervalSec <= 300 {
		newCfg.SMSInterval = time.Duration(u.SMSIntervalSec) * time.Second
	}
	if u.RFIntervalSec >= 5 && u.RFIntervalSec <= 3600 {
		newCfg.RFInterval = time.Duration(u.RFIntervalSec) * time.Second
	}
	if u.YieldMinutes >= 1 && u.YieldMinutes <= 120 {
		newCfg.YieldDuration = time.Duration(u.YieldMinutes) * time.Minute
	}
	if u.MarkSMSRead != nil {
		newCfg.MarkSMSRead = *u.MarkSMSRead
	}
	if strings.TrimSpace(u.PushMode) != "" {
		newCfg.PushMode = normalizePushMode(u.PushMode)
	}

	// Persist to SQLite kv_meta (0600 db)
	_ = p.store.SetMeta("cfg_cpe_host", newCfg.CPEHost)
	_ = p.store.SetMeta("cfg_cpe_username", newCfg.CPEUsername)
	if newCfg.CPEPassword != "" {
		_ = p.store.SetMeta("cfg_cpe_password", newCfg.CPEPassword)
	} else if u.ClearCPEPassword {
		_ = p.store.SetMeta("cfg_cpe_password", "__CLEARED__")
	}
	if newCfg.PushPlusToken != "" {
		_ = p.store.SetMeta("cfg_pushplus_token", newCfg.PushPlusToken)
	} else if u.ClearPushPlusToken {
		_ = p.store.SetMeta("cfg_pushplus_token", "__CLEARED__")
	}
	_ = p.store.SetMeta("cfg_sms_interval_sec", fmt.Sprintf("%d", int(newCfg.SMSInterval.Seconds())))
	_ = p.store.SetMeta("cfg_rf_interval_sec", fmt.Sprintf("%d", int(newCfg.RFInterval.Seconds())))
	_ = p.store.SetMeta("cfg_yield_minutes", fmt.Sprintf("%d", int(newCfg.YieldDuration.Minutes())))
	if newCfg.MarkSMSRead {
		_ = p.store.SetMeta("cfg_mark_sms_read", "true")
	} else {
		_ = p.store.SetMeta("cfg_mark_sms_read", "false")
	}
	_ = p.store.SetMeta("cfg_push_mode", normalizePushMode(newCfg.PushMode))

	credsChanged := newCfg.CPEHost != oldHost || newCfg.CPEUsername != oldUser || newCfg.CPEPassword != oldPass

	if credsChanged {
		p.cpeMu.Lock()
		p.client.Logout()
		if newCfg.CPEHost != oldHost {
			if nc, err := cpe.NewClient(newCfg.CPEHost); err == nil {
				p.client = nc
			}
		} else {
			p.client.ResetSession()
		}
		p.lastHeartbeat = time.Time{}
		p.lastRelogin = time.Time{}
		p.cpeMu.Unlock()
	}

	p.stateMu.Lock()
	p.cfg = newCfg
	p.push = notify.NewPushPlus(newCfg.PushPlusToken)
	p.yieldUntil = time.Time{}
	if strings.TrimSpace(newCfg.CPEPassword) == "" {
		p.state = "unconfigured"
		p.lastError = ""
	} else if credsChanged || p.state == "unconfigured" || p.state == "error" || p.state == "yielding" {
		p.state = "connecting"
		p.lastError = ""
		p.lastRFSync = time.Time{}
		p.lastSMSSync = time.Time{}
	}
	p.stateMu.Unlock()

	log.Printf("[poller] settings updated via web UI (host=%s user=%s has_pass=%v pushplus=%v)",
		newCfg.CPEHost, newCfg.CPEUsername, newCfg.CPEPassword != "", p.push.Enabled())

	if strings.TrimSpace(newCfg.CPEPassword) != "" {
		p.signalWake()
	}
	return nil
}

func normalizePushMode(m string) string {
	if strings.EqualFold(strings.TrimSpace(m), "all") {
		return "all"
	}
	return "otp"
}

func (p *Poller) SendSMS(phone, content string) error {
	p.stateMu.RLock()
	st := p.state
	allowed := p.cfg.AllowWebSettings
	p.stateMu.RUnlock()
	if !allowed {
		return errors.New("当前为只读模式（ALLOW_WEB_SETTINGS=false）")
	}
	if st == "unconfigured" {
		return errors.New("尚未配置 CPE 登录密码")
	}

	p.cpeMu.Lock()
	defer p.cpeMu.Unlock()

	log.Printf("[poller] sending SMS to %s (len=%d)", phone, len(content))
	if err := p.callWithAuthRetryLocked(func() error {
		return p.client.SendSMS(phone, content)
	}); err != nil {
		p.handleAuthErr(err)
		return err
	}
	// Refresh SMS list shortly after sending so the sent message appears in Outbox
	go func() {
		time.Sleep(2 * time.Second)
		p.signalWake()
	}()
	return nil
}

func (p *Poller) RebootCPE() error {
	p.stateMu.RLock()
	st := p.state
	allowed := p.cfg.AllowWebSettings
	p.stateMu.RUnlock()
	if !allowed {
		return errors.New("当前为只读模式（ALLOW_WEB_SETTINGS=false）")
	}
	if st == "unconfigured" {
		return errors.New("尚未配置 CPE 登录密码")
	}

	p.cpeMu.Lock()
	defer p.cpeMu.Unlock()

	log.Printf("[poller] rebooting CPE via do_cmd_web REBOOT_WEB...")
	if err := p.callWithAuthRetryLocked(func() error {
		return p.client.RebootCPE()
	}); err != nil {
		p.handleAuthErr(err)
		return err
	}
	p.stateMu.Lock()
	p.state = "connecting"
	p.lastError = "CPE 正在重启，预计 60–90 秒后自动重连"
	p.lastIPSync = time.Time{}
	p.lastRFSync = time.Time{}
	p.stateMu.Unlock()
	return nil
}

func (p *Poller) findLatestTrafficSMSHint(activeSIM *store.SIMProfileView, snap *cpe.Snapshot) *cpe.TrafficSMSHint {
	recs, err := p.store.ListRecentInboxSMS(40)
	if err != nil || len(recs) == 0 {
		return nil
	}
	plmn := ""
	carrier := ""
	if snap != nil {
		plmn = snap.PLMN
		carrier = snap.CarrierName
	}
	if activeSIM != nil {
		if plmn == "" {
			plmn = activeSIM.PLMN
		}
		if carrier == "" {
			carrier = activeSIM.CarrierName
		}
	}
	for _, r := range recs {
		h := cpe.ParseTrafficSMS(r.ID, r.Phone, r.Sender, r.Content, r.SMSTime, r.ReceivedAt)
		if h == nil {
			continue
		}
		if !cpe.CarrierMatchesSIM(h.Carrier, plmn, carrier) {
			continue
		}
		if activeSIM != nil {
			if h.SMSID <= activeSIM.DismissedSMSID {
				h.Dismissed = true
			}
			if activeSIM.CalibratedAt > 0 && activeSIM.CalibratedAt >= h.ReceivedAt {
				h.AlreadyApplied = true
			}
		}
		return h
	}
	return nil
}

func (p *Poller) UpdateSIMTrafficProfile(req TrafficProfileUpdateReq) (*store.SIMProfileView, error) {
	p.stateMu.RLock()
	allowed := p.cfg.AllowWebSettings
	var activeICCID string
	if p.snapshot != nil {
		activeICCID = strings.TrimSpace(p.snapshot.ICCID)
	}
	p.stateMu.RUnlock()
	if !allowed {
		return nil, errors.New("当前服务已禁用网页修改配置（ALLOW_WEB_SETTINGS=false）")
	}

	now := time.Now()
	const gbMul = 1024.0 * 1024.0 * 1024.0
	const mbMul = 1024.0 * 1024.0

	var targetProf *store.SIMProfile
	var err error
	if strings.TrimSpace(req.ProfileID) != "" {
		targetProf, err = p.store.GetSIMProfileByID(req.ProfileID)
	} else if activeICCID != "" {
		targetProf, err = p.store.GetSIMProfileByICCID(activeICCID)
	} else {
		return nil, errors.New("当前尚未读取到在位 SIM 卡信息")
	}
	if err != nil {
		return nil, fmt.Errorf("未找到目标 SIM 卡档案: %w", err)
	}

	u := store.SIMProfileUpdate{
		ProfileID:      targetProf.ProfileID,
		Alias:          req.Alias,
		PhoneNumber:    req.PhoneNumber,
		MonthStartDay:  req.MonthStartDay,
		CalibratedNote: req.CalibratedNote,
	}

	effQuota := targetProf.MonthlyQuotaBytes
	if req.MonthlyQuotaGB != nil {
		v := int64(math.Round(*req.MonthlyQuotaGB * gbMul))
		if v < 0 {
			v = 0
		}
		u.MonthlyQuotaBytes = &v
		effQuota = v
	}

	effReserve := targetProf.ReserveBytes
	if req.ReserveGB != nil {
		v := int64(math.Round(*req.ReserveGB * gbMul))
		if v < 0 {
			v = 0
		}
		u.ReserveBytes = &v
		effReserve = v
	}

	var calibratedUsed *int64
	mode := strings.ToLower(strings.TrimSpace(req.CalibrateMode))
	if (mode == "used" || mode == "remain") && req.CalibrateValue != nil {
		val := *req.CalibrateValue
		if val < 0 {
			return nil, errors.New("校准流量数值不能为负数")
		}
		var b int64
		if strings.ToUpper(strings.TrimSpace(req.CalibrateUnit)) == "MB" {
			b = int64(math.Round(val * mbMul))
		} else {
			b = int64(math.Round(val * gbMul))
		}
		if mode == "remain" {
			if effQuota <= 0 {
				return nil, errors.New("按剩余流量校准前，请先填写月套餐总量（GB）")
			}
			used := effQuota - b
			if used < 0 {
				used = 0
			}
			calibratedUsed = &used
		} else {
			calibratedUsed = &b
		}
		u.UsedBytes = calibratedUsed
	}

	if req.AutoAdaptCPELimit != nil {
		if *req.AutoAdaptCPELimit {
			_ = p.store.SetMeta("cfg_auto_adapt_cpe_limit", "1")
		} else {
			_ = p.store.SetMeta("cfg_auto_adapt_cpe_limit", "0")
		}
	}

	needCPESync := req.SyncUsedToCPE || req.SyncLimitToCPE || req.SyncStartDayCPE || req.SaveFlash
	isActive := activeICCID != "" && targetProf.ICCID == activeICCID
	if needCPESync {
		if !isActive {
			return nil, errors.New("仅当前在位 SIM 卡支持同步回写到 CPE 硬件")
		}
		p.stateMu.RLock()
		st := p.state
		var cpeMonthTotal int64
		if p.snapshot != nil {
			cpeMonthTotal = p.snapshot.MonthTotalBytes
		}
		p.stateMu.RUnlock()
		if st == "unconfigured" {
			return nil, errors.New("尚未配置 CPE 登录凭据")
		}

		p.cpeMu.Lock()
		if err := p.ensureLoginLocked(); err != nil {
			p.cpeMu.Unlock()
			p.handleAuthErr(err)
			return nil, err
		}

		finalUsed := targetProf.UsedBytes
		if calibratedUsed != nil {
			finalUsed = *calibratedUsed
		}
		effCPETotal := cpeMonthTotal
		if req.SyncUsedToCPE {
			if err := p.callWithAuthRetryLocked(func() error {
				return p.client.CalibrateMonthTraffic(finalUsed)
			}); err != nil {
				p.cpeMu.Unlock()
				p.handleAuthErr(err)
				return nil, err
			}
			anchor := finalUsed
			u.ResetAnchorTo = &anchor
			effCPETotal = finalUsed
		}

		var cpeStartDay *int
		var cpeMonthEn *bool
		var cpeMonthBytes *int64
		if req.SyncStartDayCPE {
			sd := targetProf.MonthStartDay
			if req.MonthStartDay != nil {
				sd = *req.MonthStartDay
			}
			cpeStartDay = &sd
		}
		if req.SyncLimitToCPE {
			if effQuota <= 0 {
				p.cpeMu.Unlock()
				return nil, errors.New("适配 CPE 月限额前请先设置大于 0 的月套餐总量")
			}
			deduct := true
			if req.DeductReserve != nil {
				deduct = *req.DeductReserve
			}
			effCap := effQuota
			if deduct && effReserve > 0 {
				effCap = effQuota - effReserve
				if effCap < 0 {
					effCap = 0
				}
			}
			remain := effCap - finalUsed
			if remain < 0 {
				remain = 0
			}
			// Adapt CPE MonthThresholdBytes = floor(effectiveCPETotal + remaining) in GB!
			// Never triggers false exceeded when CPE's raw counter differs from current SIM's usage.
			limBytes := ComputeAdaptedCPELimitBytes(effCPETotal, remain)
			en := true
			cpeMonthEn = &en
			cpeMonthBytes = &limBytes
		}
		if cpeStartDay != nil || cpeMonthEn != nil || cpeMonthBytes != nil {
			if err := p.callWithAuthRetryLocked(func() error {
				return p.client.SetTrafficLimits(cpeStartDay, cpeMonthEn, cpeMonthBytes, nil, nil)
			}); err != nil {
				p.cpeMu.Unlock()
				p.handleAuthErr(err)
				return nil, err
			}
		}
		if req.SaveFlash {
			if err := p.callWithAuthRetryLocked(func() error {
				return p.client.SaveTrafficToFlash()
			}); err != nil {
				p.cpeMu.Unlock()
				p.handleAuthErr(err)
				return nil, err
			}
		}
		p.cpeMu.Unlock()
	}

	view, err := p.store.UpdateSIMProfile(now, activeICCID, u)
	if err != nil {
		return nil, err
	}
	if needCPESync || (req.AutoAdaptCPELimit != nil && *req.AutoAdaptCPELimit) {
		go p.tick(true)
	}
	return view, nil
}

func (p *Poller) UpdateCPETrafficLimits(req CPETrafficLimitsReq) error {
	p.stateMu.RLock()
	allowed := p.cfg.AllowWebSettings
	st := p.state
	p.stateMu.RUnlock()
	if !allowed {
		return errors.New("当前服务已禁用网页修改配置（ALLOW_WEB_SETTINGS=false）")
	}
	if st == "unconfigured" {
		return errors.New("尚未配置 CPE 登录凭据")
	}

	const gbMul = 1024.0 * 1024.0 * 1024.0
	const mbMul = 1024.0 * 1024.0

	var monthBytes *int64
	if req.MonthLimitGB != nil {
		if *req.MonthLimitGB < 0 {
			return errors.New("月流量上限不能为负数")
		}
		v := int64(math.Round(*req.MonthLimitGB * gbMul))
		monthBytes = &v
	}
	var todayBytes *int64
	if req.AutoAdaptCPELimit != nil {
		if *req.AutoAdaptCPELimit {
			_ = p.store.SetMeta("cfg_auto_adapt_cpe_limit", "1")
		} else {
			_ = p.store.SetMeta("cfg_auto_adapt_cpe_limit", "0")
		}
	}
	if req.TodayLimitMB != nil {
		if *req.TodayLimitMB < 0 {
			return errors.New("日流量上限不能为负数")
		}
		v := int64(math.Round(*req.TodayLimitMB * mbMul))
		todayBytes = &v
	}

	p.cpeMu.Lock()
	defer p.cpeMu.Unlock()
	if err := p.ensureLoginLocked(); err != nil {
		p.handleAuthErr(err)
		return err
	}
	if err := p.callWithAuthRetryLocked(func() error {
		return p.client.SetTrafficLimits(req.MonthStartDay, req.MonthLimitEnable, monthBytes, req.TodayLimitEnable, todayBytes)
	}); err != nil {
		p.handleAuthErr(err)
		return err
	}
	if req.SaveFlash {
		if err := p.callWithAuthRetryLocked(func() error {
			return p.client.SaveTrafficToFlash()
		}); err != nil {
			p.handleAuthErr(err)
			return err
		}
	}
	go p.tick(true)
	return nil
}

func (p *Poller) DismissTrafficSMSHint(smsID int64) error {
	p.stateMu.RLock()
	allowed := p.cfg.AllowWebSettings
	var activeICCID string
	if p.snapshot != nil {
		activeICCID = strings.TrimSpace(p.snapshot.ICCID)
	}
	p.stateMu.RUnlock()
	if !allowed {
		return errors.New("当前服务已禁用网页修改配置（ALLOW_WEB_SETTINGS=false）")
	}
	return p.store.DismissTrafficSMS(activeICCID, smsID)
}

func (p *Poller) DeleteSIMProfile(profileID string) error {
	p.stateMu.RLock()
	allowed := p.cfg.AllowWebSettings
	var activeICCID string
	if p.snapshot != nil {
		activeICCID = strings.TrimSpace(p.snapshot.ICCID)
	}
	p.stateMu.RUnlock()
	if !allowed {
		return errors.New("当前服务已禁用网页修改配置（ALLOW_WEB_SETTINGS=false）")
	}
	return p.store.DeleteSIMProfile(profileID, activeICCID)
}

// ComputeAdaptedCPELimitBytes computes the CPE hardware monthly threshold by adding the current SIM's
// usable remaining bytes on top of the CPE's raw MonthTotalBytes, floored to whole GB (>= 1 GB).
func ComputeAdaptedCPELimitBytes(cpeMonthTotalBytes, usableRemainBytes int64) int64 {
	const gb int64 = 1024 * 1024 * 1024
	if cpeMonthTotalBytes < 0 {
		cpeMonthTotalBytes = 0
	}
	if usableRemainBytes < 0 {
		usableRemainBytes = 0
	}
	gbVal := (cpeMonthTotalBytes + usableRemainBytes) / gb
	if gbVal < 1 {
		gbVal = 1
	}
	return gbVal * gb
}
