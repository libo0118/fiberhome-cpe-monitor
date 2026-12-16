package web

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"strconv"
	"time"

	"fiberhome-cpe-monitor/internal/poller"
	"fiberhome-cpe-monitor/internal/store"
)

//go:embed static/index.html
var staticFS embed.FS

type Server struct {
	poller *poller.Poller
	store  *store.Store
	mux    *http.ServeMux
}

func NewServer(p *poller.Poller, st *store.Store) *Server {
	s := &Server{
		poller: p,
		store:  st,
		mux:    http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) routes() {
	s.mux.HandleFunc("/", s.handleIndex)
	s.mux.HandleFunc("/api/overview", s.handleOverview)
	s.mux.HandleFunc("/api/history", s.handleHistory)
	s.mux.HandleFunc("/api/sms", s.handleSMS)
	s.mux.HandleFunc("/api/refresh", s.handleRefresh)
	s.mux.HandleFunc("/api/resume", s.handleResume)
	s.mux.HandleFunc("/api/yield", s.handleYield)
	s.mux.HandleFunc("/api/reconnect", s.handleReconnect)
	s.mux.HandleFunc("/api/reboot", s.handleReboot)
	s.mux.HandleFunc("/api/sms/send", s.handleSendSMS)
	s.mux.HandleFunc("/api/traffic/profile", s.handleTrafficProfile)
	s.mux.HandleFunc("/api/traffic/cpe-limits", s.handleCPETrafficLimits)
	s.mux.HandleFunc("/api/traffic/dismiss-hint", s.handleDismissTrafficHint)
	s.mux.HandleFunc("/api/settings", s.handleSettings)
	s.mux.HandleFunc("/api/test-push", s.handleTestPush)
	s.mux.HandleFunc("/api/debug/raw", s.handleDebugRaw)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(staticFS, "static/index.html")
	if err != nil {
		http.Error(w, "ui missing", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(data)
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.poller.Status())
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	rng := r.URL.Query().Get("range")
	var dur time.Duration
	maxPts := 90
	switch rng {
	case "6h":
		dur = 6 * time.Hour
	case "24h":
		dur = 24 * time.Hour
	case "7d":
		dur = 7 * 24 * time.Hour
		maxPts = 120
	default:
		rng = "1h"
		dur = 1 * time.Hour
	}
	since := time.Now().Add(-dur).Unix()
	samples, err := s.store.ListRFSamples(since, maxPts)
	if err != nil {
		writeJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok":      true,
		"range":   rng,
		"samples": samples,
	})
}

func (s *Server) handleSMS(w http.ResponseWriter, r *http.Request) {
	filter := r.URL.Query().Get("filter")
	q := r.URL.Query().Get("q")
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	if pageSize <= 0 {
		pageSize = 10
	}
	if pageSize > 100 {
		pageSize = 100
	}
	list, total, err := s.store.ListSMSPage(filter, q, page, pageSize)
	if err != nil {
		writeJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	totalPages := (total + pageSize - 1) / pageSize
	if totalPages < 1 {
		totalPages = 1
	}
	writeJSON(w, 200, map[string]any{
		"ok":          true,
		"total":       total,
		"page":        page,
		"page_size":   pageSize,
		"total_pages": totalPages,
		"stats":       s.store.SMSStats(),
		"items":       list,
	})
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	if err := s.poller.TriggerRefresh(); err != nil {
		writeJSON(w, 409, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "status": s.poller.Status()})
}

func (s *Server) handleResume(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	s.poller.ResumeNow()
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleYield(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	mins, _ := strconv.Atoi(r.URL.Query().Get("minutes"))
	if mins <= 0 || mins > 60 {
		mins = 10
	}
	s.poller.YieldNow(time.Duration(mins) * time.Minute)
	writeJSON(w, 200, map[string]any{"ok": true, "minutes": mins})
}

func (s *Server) handleReconnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	if err := s.poller.ReconnectCellular(); err != nil {
		writeJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": "已触发蜂窝重拨，约 10 秒后自动刷新出口 IP"})
}



func (s *Server) handleReboot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	if err := s.poller.RebootCPE(); err != nil {
		writeJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": "已下发 CPE 重启指令，预计 60–90 秒后自动恢复连接"})
}

func (s *Server) handleSendSMS(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	var req struct {
		Phone   string `json:"phone"`
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "error": "请求格式无效"})
		return
	}
	if err := s.poller.SendSMS(req.Phone, req.Content); err != nil {
		writeJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": "短信已提交发送，回复将自动同步至收件箱"})
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, s.poller.GetSettings())
	case http.MethodPost, http.MethodPut:
		var req poller.SettingsUpdate
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "error": "请求格式无效"})
			return
		}
		if err := s.poller.UpdateSettings(req); err != nil {
			writeJSON(w, 403, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{
			"ok":       true,
			"message":  "配置已保存并即时生效",
			"settings": s.poller.GetSettings(),
		})
	default:
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
	}
}

func (s *Server) handleTestPush(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	if err := s.poller.SendTestPush(); err != nil {
		writeJSON(w, 500, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": "已发送测试微信推送（标题：【验证码 839204】CPE 监控台测试）"})
}

func (s *Server) handleTrafficProfile(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost, http.MethodPut:
		var req poller.TrafficProfileUpdateReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "error": "请求格式无效"})
			return
		}
		view, err := s.poller.UpdateSIMTrafficProfile(req)
		if err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "message": "SIM 卡流量档案与校准已保存", "profile": view})
	case http.MethodDelete:
		id := r.URL.Query().Get("id")
		if err := s.poller.DeleteSIMProfile(id); err != nil {
			writeJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "message": "已删除历史 SIM 卡档案"})
	default:
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
	}
}

func (s *Server) handleCPETrafficLimits(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	var req poller.CPETrafficLimitsReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "error": "请求格式无效"})
		return
	}
	if err := s.poller.UpdateCPETrafficLimits(req); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	msg := "CPE 原厂流量限制已更新"
	if req.SaveFlash && req.MonthLimitEnable == nil && req.TodayLimitEnable == nil && req.MonthStartDay == nil {
		msg = "已触发 CPE 流量统计落盘保存"
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": msg})
}

func (s *Server) handleDismissTrafficHint(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]any{"ok": false, "error": "method not allowed"})
		return
	}
	var req struct {
		SMSID int64 `json:"sms_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "error": "请求格式无效"})
		return
	}
	if err := s.poller.DismissTrafficSMSHint(req.SMSID); err != nil {
		writeJSON(w, 400, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleDebugRaw(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.poller.RawDebug())
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
