package poller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"fiberhome-cpe-monitor/internal/cpe"
	"fiberhome-cpe-monitor/internal/notify"
	"fiberhome-cpe-monitor/internal/store"
)

type fakeCPE struct {
	mu             sync.Mutex
	encHelper      string
	sessionActive  bool
	otherUserIn    bool
	alwaysExpire   bool
	loginCalls     int
	heartbeatCalls int
	headerCalls    int
	smsListCalls   int
}

func newFakeCPE(t *testing.T) (*fakeCPE, *httptest.Server) {
	t.Helper()
	cr, err := cpe.NewCrypto()
	if err != nil {
		t.Fatalf("NewCrypto: %v", err)
	}
	encHelper, err := cr.EncryptHelper("49YeG")
	if err != nil {
		t.Fatalf("EncryptHelper: %v", err)
	}
	fc := &fakeCPE{encHelper: encHelper}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fc.mu.Lock()
		defer fc.mu.Unlock()

		ajax := r.URL.Query().Get("ajaxmethod")
		switch {
		case r.URL.Path == "/fh_api/tmp/FHNCAPIS" && ajax == "is_encrypt":
			_ = json.NewEncoder(w).Encode(map[string]string{"data": fc.encHelper})
			return
		case r.URL.Path == "/fh_api/tmp/FHNCAPIS" && ajax == "get_refresh_sessionid":
			_ = json.NewEncoder(w).Encode(map[string]string{"sessionid": "tMNG9Z57Yxo1LUY7jzBzOtIG7C765cvX"})
			return
		case r.URL.Path == "/fh_api/sign/DO_WEB_LOGIN":
			fc.loginCalls++
			if fc.otherUserIn {
				_ = json.NewEncoder(w).Encode(map[string]int{"result": 1})
				return
			}
			fc.sessionActive = !fc.alwaysExpire
			_ = json.NewEncoder(w).Encode(map[string]int{"result": 0})
			return
		case r.URL.Path == "/fh_api/sign/DO_WEB_LOGOUT":
			fc.sessionActive = false
			_ = json.NewEncoder(w).Encode(map[string]int{"result": 0})
			return
		case r.URL.Path == "/fh_api/tmp/heartbeat":
			fc.heartbeatCalls++
			if !fc.sessionActive {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte("1"))
			return
		case r.URL.Path == "/fh_api/tmp/FHAPIS" && ajax == "get_header_info":
			fc.headerCalls++
			if !fc.sessionActive {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"new_sms_flag": "0"})
			return
		case r.URL.Path == "/fh_api/tmp/FHAPIS":
			if !fc.sessionActive {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			// Both get_sms_data and get_value_by_xmlnode return valid empty JSON maps
			fc.smsListCalls++
			_, _ = w.Write([]byte(`{}`))
			return
		default:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		}
	}))
	t.Cleanup(srv.Close)
	return fc, srv
}

func newTestPoller(t *testing.T, baseURL string) *Poller {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	client, err := cpe.NewClient(baseURL)
	if err != nil {
		t.Fatalf("cpe.NewClient: %v", err)
	}
	p := New(Config{
		CPEHost:          baseURL,
		CPEUsername:      "admin",
		CPEPassword:      "secret",
		SMSInterval:      3 * time.Second,
		RFInterval:       30 * time.Second,
		YieldDuration:    10 * time.Minute,
		AllowWebSettings: true,
	}, client, st, notify.NewPushPlus(""))
	return p
}

func TestPollerSilentReloginOnIdleExpiry(t *testing.T) {
	fc, srv := newFakeCPE(t)
	p := newTestPoller(t, srv.URL)

	// Initial tick logs in cleanly and enters watching
	p.tick(true)
	if st := p.Status(); st.State != "watching" {
		t.Fatalf("initial state = %q, want watching (err=%q)", st.State, st.LastError)
	}
	if fc.loginCalls != 1 {
		t.Fatalf("loginCalls = %d, want 1", fc.loginCalls)
	}

	// Simulate CPE 5-minute idle session timeout while NO other user is logged in
	fc.mu.Lock()
	fc.sessionActive = false
	fc.otherUserIn = false
	fc.mu.Unlock()

	// Next lightweight tick hits 401 on CheckNewSMSFlag -> silently re-logs in -> stays watching
	p.tick(false)
	st := p.Status()
	if st.State != "watching" {
		t.Fatalf("state after idle expiry = %q, want watching (err=%q)", st.State, st.LastError)
	}
	if fc.loginCalls != 2 {
		t.Fatalf("loginCalls = %d, want 2 (initial + 1 silent relogin)", fc.loginCalls)
	}
}

func TestPollerYieldsWhenOtherUserLoggedIn(t *testing.T) {
	fc, srv := newFakeCPE(t)
	p := newTestPoller(t, srv.URL)

	p.tick(true)
	if st := p.Status(); st.State != "watching" {
		t.Fatalf("initial state = %q, want watching", st.State)
	}

	// Simulate another browser actively logged into 192.168.8.1
	fc.mu.Lock()
	fc.sessionActive = false
	fc.otherUserIn = true
	fc.mu.Unlock()

	p.tick(false)
	st := p.Status()
	if st.State != "yielding" {
		t.Fatalf("state when other user active = %q, want yielding", st.State)
	}
	if fc.loginCalls != 2 {
		t.Fatalf("loginCalls = %d, want 2 (initial + 1 probe returning result=1)", fc.loginCalls)
	}
}

func TestPollerYieldsOnRepeatedExpiryWithoutLooping(t *testing.T) {
	fc, srv := newFakeCPE(t)
	p := newTestPoller(t, srv.URL)

	p.tick(true)
	if st := p.Status(); st.State != "watching" {
		t.Fatalf("initial state = %q, want watching", st.State)
	}

	// Simulate broken session where Login returns result=0 but CPE immediately rejects API with 401
	fc.mu.Lock()
	fc.sessionActive = false
	fc.alwaysExpire = true
	fc.mu.Unlock()

	p.tick(false)
	st := p.Status()
	if st.State != "yielding" {
		t.Fatalf("state on repeated expiry = %q, want yielding", st.State)
	}
	if fc.loginCalls != 2 {
		t.Fatalf("loginCalls = %d, want 2 (must not retry loop)", fc.loginCalls)
	}
}

func TestPollerHeartbeatCalledPeriodically(t *testing.T) {
	fc, srv := newFakeCPE(t)
	p := newTestPoller(t, srv.URL)

	p.tick(true)
	if fc.heartbeatCalls != 0 {
		t.Fatalf("heartbeatCalls immediately after login = %d, want 0", fc.heartbeatCalls)
	}

	// Age lastHeartbeat past 60s
	p.cpeMu.Lock()
	p.lastHeartbeat = time.Now().Add(-65 * time.Second)
	p.cpeMu.Unlock()

	p.tick(false)
	if fc.heartbeatCalls != 1 {
		t.Fatalf("heartbeatCalls after 65s = %d, want 1", fc.heartbeatCalls)
	}
}
