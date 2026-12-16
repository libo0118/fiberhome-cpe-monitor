package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"fiberhome-cpe-monitor/internal/cpe"
	"fiberhome-cpe-monitor/internal/notify"
	"fiberhome-cpe-monitor/internal/poller"
	"fiberhome-cpe-monitor/internal/store"
	"fiberhome-cpe-monitor/internal/web"
)

func envStr(k, def string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func envBool(k string, def bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(k)))
	if v == "" {
		return def
	}
	return v == "1" || v == "true" || v == "yes"
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lmsgprefix)
	log.SetPrefix("[cpe-monitor] ")

	listenAddr := envStr("LISTEN_ADDR", ":8090")
	dbPath := envStr("DB_PATH", "/var/lib/cpe-monitor/cpe.db")
	cpeHost := envStr("CPE_HOST", "http://192.168.8.1")
	cpeUser := envStr("CPE_USERNAME", "admin")
	cpePass := os.Getenv("CPE_PASSWORD")
	pushToken := os.Getenv("PUSHPLUS_TOKEN")
	smsInt := envInt("SMS_INTERVAL_SEC", 3)
	rfInt := envInt("RF_INTERVAL_SEC", 30)
	yieldMin := envInt("YIELD_MINUTES", 10)
	markRead := envBool("MARK_SMS_READ", true)
	allowWebSettings := envBool("ALLOW_WEB_SETTINGS", true)
	pushMode := envStr("PUSH_MODE", "otp")

	st, err := store.Open(dbPath)
	if err != nil {
		log.Fatalf("open store failed: %v", err)
	}
	defer st.Close()

	// Web UI saved settings in SQLite take precedence over env defaults
	if v := strings.TrimSpace(st.GetMeta("cfg_cpe_host")); v != "" {
		cpeHost = v
	}
	if v := strings.TrimSpace(st.GetMeta("cfg_cpe_username")); v != "" {
		cpeUser = v
	}
	if v := st.GetMeta("cfg_cpe_password"); v != "" {
		if v == "__CLEARED__" {
			cpePass = ""
		} else {
			cpePass = v
		}
	}
	if v := st.GetMeta("cfg_pushplus_token"); v != "" {
		if v == "__CLEARED__" {
			pushToken = ""
		} else {
			pushToken = strings.TrimSpace(v)
		}
	}
	if n, err := strconv.Atoi(strings.TrimSpace(st.GetMeta("cfg_sms_interval_sec"))); err == nil && n >= 2 {
		smsInt = n
	}
	if n, err := strconv.Atoi(strings.TrimSpace(st.GetMeta("cfg_rf_interval_sec"))); err == nil && n >= 5 {
		rfInt = n
	}
	if n, err := strconv.Atoi(strings.TrimSpace(st.GetMeta("cfg_yield_minutes"))); err == nil && n >= 1 {
		yieldMin = n
	}
	if v := strings.TrimSpace(st.GetMeta("cfg_mark_sms_read")); v != "" {
		markRead = v == "true" || v == "1"
	}
	if v := strings.TrimSpace(st.GetMeta("cfg_push_mode")); v != "" {
		pushMode = v
	}

	if st.GetMeta("otp_parser_ver") != "v2" {
		if err := st.ReextractAllSMS(func(content, phone string) (string, string, string) {
			sender := cpe.ExtractSender(content, phone)
			otp := cpe.ExtractOTP(content)
			return sender, otp, cpe.BuildPushTitle(sender, otp)
		}); err != nil {
			log.Printf("reextract sms v2 failed: %v", err)
		} else {
			_ = st.SetMeta("otp_parser_ver", "v2")
			log.Printf("re-extracted archived SMS OTPs with parser v2")
		}
	}

	client, err := cpe.NewClient(cpeHost)
	if err != nil {
		log.Fatalf("init cpe client failed: %v", err)
	}

	pp := notify.NewPushPlus(pushToken)
	p := poller.New(poller.Config{
		CPEHost:          cpeHost,
		CPEUsername:      cpeUser,
		CPEPassword:      cpePass,
		PushPlusToken:    pushToken,
		SMSInterval:      time.Duration(smsInt) * time.Second,
		RFInterval:       time.Duration(rfInt) * time.Second,
		YieldDuration:    time.Duration(yieldMin) * time.Minute,
		MarkSMSRead:      markRead,
		AllowWebSettings: allowWebSettings,
		PushMode:         pushMode,
	}, client, st, pp)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go p.Run(ctx)

	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           web.NewServer(p, st).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shCtx)
	}()

	log.Printf("listening on %s (cpe=%s db=%s pushplus=%v)", listenAddr, cpeHost, dbPath, pp.Enabled())
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("http server error: %v", err)
	}
}
