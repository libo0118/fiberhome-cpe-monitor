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

	st, err := store.Open(dbPath)
	if err != nil {
		log.Fatalf("open store failed: %v", err)
	}
	defer st.Close()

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
		CPEHost:       cpeHost,
		CPEUsername:   cpeUser,
		CPEPassword:   cpePass,
		PushPlusToken: pushToken,
		SMSInterval:   time.Duration(envInt("SMS_INTERVAL_SEC", 3)) * time.Second,
		RFInterval:    time.Duration(envInt("RF_INTERVAL_SEC", 30)) * time.Second,
		YieldDuration: time.Duration(envInt("YIELD_MINUTES", 10)) * time.Minute,
		MarkSMSRead:   envBool("MARK_SMS_READ", true),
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
