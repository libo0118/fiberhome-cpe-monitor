package poller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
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
	CPEHost       string
	CPEUsername   string
	CPEPassword   string
	PushPlusToken string
	SMSInterval   time.Duration
	RFInterval    time.Duration
	YieldDuration time.Duration
	MarkSMSRead   bool
}

type StatusView struct {
	State          string          `json:"state"` // watching | yielding | unconfigured | connecting | error
	LastError      string          `json:"last_error"`
	YieldUntil     int64           `json:"yield_until"`
	YieldRemainSec int64           `json:"yield_remain_sec"`
	LastSyncAt     int64           `json:"last_sync_at"`
	SMSIntervalSec int             `json:"sms_interval_sec"`
	YieldMinutes   int             `json:"yield_minutes"`
	PushConfigured bool            `json:"push_configured"`
	CPEHost        string          `json:"cpe_host"`
	Snapshot       *cpe.Snapshot   `json:"snapshot"`
	SMSStats       store.SMSStats  `json:"sms_stats"`
	LatestOTP      *store.SMSRecord `json:"latest_otp"`
}

type Poller struct {
	cfg    Config
	client *cpe.Client
	store  *store.Store
	push   *notify.PushPlus

	cpeMu sync.Mutex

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
	initState := "connecting"
	if strings.TrimSpace(cfg.CPEPassword) == "" {
		initState = "unconfigured"
	}
	return &Poller{
		cfg:      cfg,
		client:   client,
		store:    st,
		push:     push,
		state:    initState,
		rawDebug: make(map[string]any),
		wakeCh:   make(chan struct{}, 1),
	}
}

func (p *Poller) Run(ctx context.Context) {
	// Fetch unauthenticated model info + public IP immediately so UI is informative right away
	p.refreshPublicIP()
	p.fetchUnauthBasicInfo()

	ticker := time.NewTicker(p.cfg.SMSInterval)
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
			p.tick(false)
		case <-p.wakeCh:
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
	p.stateMu.RUnlock()
	if st == "unconfigured" {
		return errors.New("尚未配置 CPE 登录密码")
	}

	p.cpeMu.Lock()
	defer p.cpeMu.Unlock()

	if err := p.ensureLoginLocked(); err != nil {
		p.handleAuthErr(err)
		return err
	}
	log.Printf("[poller] triggering cellular reconnect via airplane mode toggle...")
	if err := p.client.ReconnectCellular(); err != nil {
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
	if !p.push.Enabled() {
		return errors.New("尚未配置 PushPlus Token")
	}
	title := cpe.BuildPushTitle("CPE 监控台测试", "839204")
	nowStr := time.Now().Format("2006-01-02 15:04:05")
	return p.push.SendSMS(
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
	return StatusView{
		State:          p.state,
		LastError:      p.lastError,
		YieldUntil:     unixOrZero(p.yieldUntil),
		YieldRemainSec: remain,
		LastSyncAt:     unixOrZero(p.lastSyncAt),
		SMSIntervalSec: int(p.cfg.SMSInterval.Seconds()),
		YieldMinutes:   int(p.cfg.YieldDuration.Minutes()),
		PushConfigured: p.push.Enabled(),
		CPEHost:        p.cfg.CPEHost,
		Snapshot:       snapCopy,
		SMSStats:       p.store.SMSStats(),
		LatestOTP:      latestOTP,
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
	if strings.TrimSpace(p.cfg.CPEPassword) == "" {
		if time.Since(p.lastIPSync) >= 2*time.Minute {
			p.refreshPublicIP()
		}
		return
	}

	p.stateMu.RLock()
	yieldUntil := p.yieldUntil
	lastRF := p.lastRFSync
	lastSMS := p.lastSMSSync
	lastIP := p.lastIPSync
	p.stateMu.RUnlock()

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

	// 1) Lightweight SMS flag check every tick, plus periodic full SMS sync every 30s
	needSMSList := forceFull || now.Sub(lastSMS) >= 30*time.Second
	if !needSMSList {
		hasNew, err := p.client.CheckNewSMSFlag()
		if err != nil {
			p.handleAuthErr(err)
			return
		}
		if hasNew {
			needSMSList = true
		}
	}
	if needSMSList {
		if err := p.syncSMSLocked(); err != nil {
			p.handleAuthErr(err)
			return
		}
		p.stateMu.Lock()
		p.lastSMSSync = time.Now()
		p.stateMu.Unlock()
	}

	// 2) Full RF + CA + Device + Traffic snapshot every RFInterval (default 30s)
	if forceFull || now.Sub(lastRF) >= p.cfg.RFInterval {
		snap, raw, err := p.client.FetchSnapshot()
		if err != nil {
			p.handleAuthErr(err)
			return
		}
		p.stateMu.Lock()
		snap.PublicIP = p.publicIP
		snap.PublicIPInfo = p.publicIPInfo
		p.snapshot = snap
		p.rawDebug = raw
		p.lastRFSync = time.Now()
		p.lastSyncAt = time.Now()
		p.state = "watching"
		p.lastError = ""
		p.stateMu.Unlock()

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
}

func (p *Poller) ensureLoginLocked() error {
	if p.client.IsLoggedInFlag() {
		return nil
	}
	if err := p.client.Login(p.cfg.CPEUsername, p.cfg.CPEPassword); err != nil {
		return err
	}
	log.Printf("[poller] logged in to FiberHome CPE %s", p.cfg.CPEHost)
	return nil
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
		if p.push.Enabled() {
			if err := p.push.SendSMS(title, m.Sender, m.Phone, m.OTPCode, m.Content, m.Time); err != nil {
				log.Printf("[poller] pushplus send failed: %v", err)
				_ = p.store.UpdateSMSPushStatus(m.Fingerprint, -1, title, err.Error())
			} else {
				log.Printf("[poller] pushplus sent: %s", title)
				_ = p.store.UpdateSMSPushStatus(m.Fingerprint, 1, title, "")
			}
		} else {
			_ = p.store.UpdateSMSPushStatus(m.Fingerprint, 0, title, "PushPlus Token 未配置")
		}
		if p.cfg.MarkSMSRead && !m.IsRead && m.CPEID != "" {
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
	if errors.Is(err, cpe.ErrOtherLoggedIn) || errors.Is(err, cpe.ErrAuthExpired) {
		p.stateMu.Lock()
		p.yieldUntil = time.Now().Add(p.cfg.YieldDuration)
		p.state = "yielding"
		p.lastError = "检测到其他终端登录了 CPE 后台，已自动避让以免冲突"
		p.stateMu.Unlock()
		log.Printf("[poller] %v -> yielding for %v", err, p.cfg.YieldDuration)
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
	if t.IsZero() { return 0 }
	return t.Unix()
}
