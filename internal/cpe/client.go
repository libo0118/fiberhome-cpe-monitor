package cpe

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/cookiejar"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	ErrAuthExpired   = errors.New("cpe session expired or kicked")
	ErrOtherLoggedIn = errors.New("another user is logged into cpe web ui")
	ErrBadCreds      = errors.New("invalid cpe username or password")
	ErrRateLimited   = errors.New("cpe login rate limited (3 failed attempts)")
)

type CarrierInfo struct {
	Role         string `json:"role"`
	Type         string `json:"type"`
	State        string `json:"state"`
	Band         string `json:"band"`
	PCI          string `json:"pci"`
	ARFCN        string `json:"arfcn"`
	DLBandwidth  string `json:"dl_bandwidth"`
	ULBandwidth  string `json:"ul_bandwidth"`
	DLMimo       string `json:"dl_mimo"`
	ULMimo       string `json:"ul_mimo"`
	DLModulation string `json:"dl_modulation"`
	ULModulation string `json:"ul_modulation"`
	CQI          string `json:"cqi"`
	Rank         string `json:"rank"`
	PathLoss     string `json:"path_loss"`
}

type NeighbourCell struct {
	Band   string  `json:"band"`
	ARFCN  string  `json:"arfcn"`
	PCI    string  `json:"pci"`
	RSRP   string  `json:"rsrp"`
	SINR   string  `json:"sinr"`
	RSRPNo float64 `json:"rsrp_num"`
	SINRNo float64 `json:"sinr_num"`
}

type HostDevice struct {
	Index      int    `json:"index"`
	Name       string `json:"name"`
	HostName   string `json:"host_name"`
	DevName    string `json:"dev_name"`
	MAC        string `json:"mac"`
	IP         string `json:"ip"`
	IPv6       string `json:"ipv6"`
	Active     bool   `json:"active"`
	AccessType string `json:"access_type"` // wired | wifi24 | wifi5 | wifi
	AccessText string `json:"access_text"` // e.g. 有线 LAN1 / 5G Wi-Fi
	Port       string `json:"port"`
	UpSpeed    int64  `json:"up_speed"`   // Kbps
	DownSpeed  int64  `json:"down_speed"` // Kbps
	OnlineSec  int64  `json:"online_sec"`
}

type WiFiBandInfo struct {
	Band      string `json:"band"` // 2.4G | 5G
	SSID      string `json:"ssid"`
	Enabled   bool   `json:"enabled"`
	Bandwidth string `json:"bandwidth"`
	Channel   string `json:"channel"`
}

type Snapshot struct {
	FetchedAt int64 `json:"fetched_at"`

	// Device
	ModelName       string  `json:"model_name"`
	HardwareVersion string  `json:"hardware_version"`
	SoftwareVersion string  `json:"software_version"`
	SerialNumber    string  `json:"serial_number"`
	MAC             string  `json:"mac"`
	UptimeSec       int64   `json:"uptime_sec"`
	CPUUsage        float64 `json:"cpu_usage"`
	MemPercent      float64 `json:"mem_percent"`
	Temp5G          float64 `json:"temp_5g"`
	Temp4G          float64 `json:"temp_4g"`

	// Network & SIM
	SIMStatus      string `json:"sim_status"`
	CarrierName    string `json:"carrier_name"`
	PLMN           string `json:"plmn"`
	WorkMode       string `json:"work_mode"`
	RegisterStatus string `json:"register_status"`
	NetworkMode    string `json:"network_mode"`
	TAC            string `json:"tac"`
	CellID         string `json:"cell_id"`
	DLAMBR         string `json:"dl_ambr"`
	ULAMBR         string `json:"ul_ambr"`
	PublicIP       string `json:"public_ip"`
	PublicIPInfo   string `json:"public_ip_info"`

	// Primary active radio signal
	RAT         string  `json:"rat"`
	Band        string  `json:"band"`
	PCI         string  `json:"pci"`
	ARFCN       string  `json:"arfcn"`
	RSRP        float64 `json:"rsrp"`
	HasRSRP     bool    `json:"has_rsrp"`
	RSRQ        float64 `json:"rsrq"`
	HasRSRQ     bool    `json:"has_rsrq"`
	SINR        float64 `json:"sinr"`
	HasSINR     bool    `json:"has_sinr"`
	RSSI        float64 `json:"rssi"`
	HasRSSI     bool    `json:"has_rssi"`
	CQI         int     `json:"cqi"`
	HasCQI      bool    `json:"has_cqi"`
	QCI         string  `json:"qci"`
	TxPower     string  `json:"tx_power"`
	SignalLevel string  `json:"signal_level"`
	DLBandwidth string  `json:"dl_bandwidth"`
	DLMimo      string  `json:"dl_mimo"`
	DLMod       string  `json:"dl_mod"`

	// Band lock
	LockBandEnable string `json:"lock_band_enable"`
	NRLockBand     string `json:"nr_lock_band"`
	LTELockBand    string `json:"lte_lock_band"`

	// Traffic
	TodayRxBytes    int64 `json:"today_rx_bytes"`
	TodayTxBytes    int64 `json:"today_tx_bytes"`
	TodayTotalBytes int64 `json:"today_total_bytes"`
	MonthRxBytes    int64 `json:"month_rx_bytes"`
	MonthTxBytes    int64 `json:"month_tx_bytes"`
	MonthTotalBytes int64 `json:"month_total_bytes"`
	SpeedRxBytes    int64 `json:"speed_rx_bytes"`
	SpeedTxBytes    int64 `json:"speed_tx_bytes"`

	// CPE Traffic Limits & Billing Reset Day
	TodayLimitEnable bool  `json:"today_limit_enable"`
	TodayLimitBytes  int64 `json:"today_limit_bytes"`
	TodayExceeded    bool  `json:"today_exceeded"`
	MonthLimitEnable bool  `json:"month_limit_enable"`
	MonthLimitBytes  int64 `json:"month_limit_bytes"`
	MonthExceeded    bool  `json:"month_exceeded"`
	MonthStartDay    int   `json:"month_start_day"`

	// Modem, SIM, WAN IPv6, Antenna, LockCell, TimedReboot
	ModemModel      string         `json:"modem_model"`
	ModemSW         string         `json:"modem_sw"`
	SIMSlot         string         `json:"sim_slot"`
	IMEI            string         `json:"imei"`
	IMSI            string         `json:"imsi"`
	ICCID           string         `json:"iccid"`
	PhoneNumber     string         `json:"phone_number"`
	APN             string         `json:"apn"`
	AntennaMode     string         `json:"antenna_mode"`
	LockCellEnable  string         `json:"lock_cell_enable"`
	LockCellPCI     string         `json:"lock_cell_pci"`
	LockCellARFCN   string         `json:"lock_cell_arfcn"`
	TimedRebootEn   bool           `json:"timed_reboot_en"`
	TimedRebootText string         `json:"timed_reboot_text"`
	WANStatus       string         `json:"wan_status"`
	WANIP           string         `json:"wan_ip"`
	WANIPv6         string         `json:"wan_ipv6"`
	WANIPv6Prefix   string         `json:"wan_ipv6_prefix"`
	WANDNS          string         `json:"wan_dns"`
	WANIPv6DNS      string         `json:"wan_ipv6_dns"`
	WiFiBandSteer   bool           `json:"wifi_band_steer"`
	WiFiBands       []WiFiBandInfo `json:"wifi_bands"`

	// Connected LAN / Wi-Fi Hosts
	OnlineHosts  int          `json:"online_hosts"`
	OfflineHosts int          `json:"offline_hosts"`
	Hosts        []HostDevice `json:"hosts"`

	Carriers   []CarrierInfo   `json:"carriers"`
	Neighbours []NeighbourCell `json:"neighbours"`
}

type SMS struct {
	Fingerprint string `json:"fingerprint"`
	CPEID       string `json:"cpe_id"`
	Phone       string `json:"phone"`
	Sender      string `json:"sender"`
	OTPCode     string `json:"otp_code"`
	Content     string `json:"content"`
	Time        string `json:"time"`
	IsRead      bool   `json:"is_read"`
	IsSent      bool   `json:"is_sent"`
}

type Client struct {
	baseURL  string
	http     *http.Client
	crypto   *Crypto
	helper   string
	loggedIn bool

	cachedModel string
	cachedMAC   string

	cachedExtAt    time.Time
	cachedExtRaw   map[string]string
	cachedExtICCID string
	cachedHostsAt  time.Time
	cachedHosts    []HostDevice
	cachedOnline   int
	cachedOffline  int
}

func NewClient(baseURL string) (*Client, error) {
	cr, err := NewCrypto()
	if err != nil {
		return nil, err
	}
	jar, _ := cookiejar.New(nil)
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		http: &http.Client{
			Timeout: 12 * time.Second,
			Jar:     jar,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		crypto: cr,
	}, nil
}

func (c *Client) BaseURL() string { return c.baseURL }

func (c *Client) IsLoggedInFlag() bool { return c.loggedIn }

func (c *Client) ResetSession() {
	jar, _ := cookiejar.New(nil)
	c.http.Jar = jar
	c.loggedIn = false
	c.helper = ""
	c.cachedExtAt = time.Time{}
	c.cachedHostsAt = time.Time{}
}

func (c *Client) RefreshHelper() error {
	req, err := http.NewRequest(http.MethodGet, c.baseURL+"/fh_api/tmp/FHNCAPIS?ajaxmethod=is_encrypt", nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("get is_encrypt: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("is_encrypt HTTP %d", resp.StatusCode)
	}
	var res struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return fmt.Errorf("parse is_encrypt json: %w", err)
	}
	helper, err := c.crypto.DecryptHelper(res.Data)
	if err != nil {
		return err
	}
	c.helper = helper
	return nil
}

func (c *Client) getSessionID() (string, error) {
	resp, err := c.http.Get(c.baseURL + "/fh_api/tmp/FHNCAPIS?ajaxmethod=get_refresh_sessionid")
	if err != nil {
		return "", fmt.Errorf("get_refresh_sessionid: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("get_refresh_sessionid HTTP %d", resp.StatusCode)
	}
	var res struct {
		SessionID string `json:"sessionid"`
	}
	if err := json.Unmarshal(body, &res); err != nil || res.SessionID == "" {
		return "", fmt.Errorf("invalid sessionid response: %s", string(body))
	}
	return res.SessionID, nil
}

func (c *Client) ensureHelper() error {
	if c.helper != "" {
		return nil
	}
	return c.RefreshHelper()
}

func (c *Client) postEncrypted(path, ajaxmethod string, dataObj any, retryHelper bool) (string, error) {
	if err := c.ensureHelper(); err != nil {
		return "", err
	}
	sid, err := c.getSessionID()
	if err != nil {
		return "", err
	}
	payload := struct {
		DataObj    any    `json:"dataObj"`
		AjaxMethod string `json:"ajaxmethod"`
		SessionID  string `json:"sessionid"`
	}{
		DataObj:    dataObj,
		AjaxMethod: ajaxmethod,
		SessionID:  sid,
	}
	rawJSON, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	encBody, err := EncryptPayload(string(rawJSON), sid, c.helper)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequest(http.MethodPost, c.baseURL+path, bytes.NewBufferString(encBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("post %s (%s): %w", path, ajaxmethod, err)
	}
	defer resp.Body.Close()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", err
	}

	if resp.StatusCode == 401 || resp.StatusCode == 403 || (resp.StatusCode >= 300 && resp.StatusCode < 400) {
		c.loggedIn = false
		return "", ErrAuthExpired
	}
	if resp.StatusCode == 400 && retryHelper {
		// CPE may have rebooted and rotated dynamic is_encrypt helper
		c.helper = ""
		return c.postEncrypted(path, ajaxmethod, dataObj, false)
	}
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("post %s (%s) HTTP %d", path, ajaxmethod, resp.StatusCode)
	}

	text := strings.TrimSpace(string(respBytes))
	if text == "" {
		return "", nil
	}
	if strings.Contains(strings.ToLower(text), "<html") || strings.Contains(text, "login.html") {
		c.loggedIn = false
		return "", ErrAuthExpired
	}
	plain, err := DecryptPayload(text, sid, c.helper)
	if err != nil {
		if strings.HasPrefix(text, "{") {
			return text, nil
		}
		return "", fmt.Errorf("decrypt %s (%s): %w", path, ajaxmethod, err)
	}
	return plain, nil
}

func (c *Client) Login(username, password string) error {
	c.ResetSession()
	if err := c.RefreshHelper(); err != nil {
		return err
	}
	resText, err := c.postEncrypted("/fh_api/sign/DO_WEB_LOGIN", "DO_WEB_LOGIN", map[string]string{
		"username": username,
		"password": password,
	}, false)
	if err != nil {
		return err
	}
	var res struct {
		Result int `json:"result"`
	}
	if err := json.Unmarshal([]byte(resText), &res); err != nil {
		return fmt.Errorf("parse login response (%q): %w", resText, err)
	}
	switch res.Result {
	case 0:
		c.loggedIn = true
		return nil
	case 1:
		c.loggedIn = false
		return ErrOtherLoggedIn
	case 2:
		c.loggedIn = false
		return ErrRateLimited
	case 4:
		c.loggedIn = false
		return ErrBadCreds
	default:
		c.loggedIn = false
		return fmt.Errorf("cpe login failed with code %d", res.Result)
	}
}

func (c *Client) Logout() {
	if !c.loggedIn {
		return
	}
	_, _ = c.postEncrypted("/fh_api/sign/DO_WEB_LOGOUT", "DO_WEB_LOGOUT", nil, false)
	c.loggedIn = false
}

func (c *Client) Heartbeat() bool {
	resp, err := c.http.Get(c.baseURL + "/fh_api/tmp/heartbeat")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode >= 300 {
		c.loggedIn = false
		return false
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 128))
	return strings.TrimSpace(string(b)) == "1"
}

func (c *Client) GetBasicDeviceInfo() (model, mac string, err error) {
	txt, err := c.postEncrypted("/fh_api/tmp/FHNCAPIS", "get_device_info", nil, true)
	if err != nil {
		return "", "", err
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(txt), &m); err != nil {
		return "", "", err
	}
	model = asStr(m["model_name"])
	mac = asStr(m["brmac"])
	if model != "" {
		c.cachedModel = model
	}
	if mac != "" {
		c.cachedMAC = mac
	}
	return model, mac, nil
}

func (c *Client) CheckNewSMSFlag() (bool, error) {
	resp, err := c.http.Get(c.baseURL + "/fh_api/tmp/FHAPIS?ajaxmethod=get_header_info")
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 || (resp.StatusCode >= 300 && resp.StatusCode < 400) {
		c.loggedIn = false
		return false, ErrAuthExpired
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return false, err
	}
	txt := strings.TrimSpace(string(b))
	if strings.Contains(strings.ToLower(txt), "<html") || strings.Contains(txt, "login.html") {
		c.loggedIn = false
		return false, ErrAuthExpired
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return false, nil
	}
	v := strings.ToLower(asStr(m["new_sms_flag"]))
	return v == "true" || v == "1", nil
}

func (c *Client) GetXMLNodes(nodes map[string]string) (map[string]string, error) {
	txt, err := c.postEncrypted("/fh_api/tmp/FHAPIS", "get_value_by_xmlnode", nodes, true)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(nodes))
	if txt == "" {
		return out, nil
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(txt), &raw); err != nil {
		return nil, fmt.Errorf("parse xmlnode json: %w", err)
	}
	for k, v := range raw {
		out[k] = asStr(v)
	}
	return out, nil
}

func (c *Client) SetXMLNodes(urls, values map[string]string) error {
	_, err := c.postEncrypted("/fh_api/tmp/FHAPIS", "set_value_by_xmlnode", map[string]any{
		"url":   urls,
		"value": values,
	}, true)
	return err
}

func (c *Client) GetXMLChildNodes(url string, node map[string]string) ([]map[string]string, error) {
	txt, err := c.postEncrypted("/fh_api/tmp/FHAPIS", "get_xml_childnode_value", map[string]any{
		"url":  url,
		"node": node,
	}, true)
	if err != nil {
		return nil, err
	}
	if txt == "" {
		return nil, nil
	}
	var root struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(txt), &root); err != nil {
		return nil, fmt.Errorf("parse childnode json: %w", err)
	}
	out := make([]map[string]string, 0, len(root.Data))
	for _, row := range root.Data {
		m := make(map[string]string, len(row))
		for k, v := range row {
			m[k] = asStr(v)
		}
		out = append(out, m)
	}
	return out, nil
}

func (c *Client) FetchSnapshot() (*Snapshot, map[string]any, error) {
	return c.FetchSnapshotOpts(true)
}

func (c *Client) FetchSnapshotOpts(forceAll bool) (*Snapshot, map[string]any, error) {
	if c.cachedModel == "" {
		_, _, _ = c.GetBasicDeviceInfo()
	}

	raw := make(map[string]any)

	// Group 1: Device + Temp + SIM + Traffic + LockBand
	g1, err := c.GetXMLNodes(map[string]string{
		"ModelName":            "DeviceInfo.ModelName",
		"SerialNumber":         "DeviceInfo.SerialNumber",
		"SoftwareVersion":      "DeviceInfo.SoftwareVersion",
		"HardwareVersion":      "DeviceInfo.HardwareVersion",
		"CPUUsage":             "DeviceInfo.ProcessStatus.CPUUsage",
		"MemoryTotal":          "DeviceInfo.MemoryStatus.Total",
		"MemoryFree":           "DeviceInfo.MemoryStatus.Free",
		"UpTime":               "DeviceInfo.UpTime",
		"Modem5GTemperature":   "X_FH_MobileNetwork.Temperature.Modem5GTemperature",
		"Modem4GTemperature":   "X_FH_MobileNetwork.Temperature.Modem4GTemperature",
		"SIMStatus":            "X_FH_MobileNetwork.SIM.1.SIMStatus",
		"CarrierName":          "X_FH_MobileNetwork.SIM.1.CarrierName",
		"NetworkMode":          "X_FH_MobileNetwork.SIM.1.NetworkMode",
		"RegisterStatus":       "X_FH_MobileNetwork.SIM.1.RegisterStatus",
		"SIMPLMN":              "X_FH_MobileNetwork.SIM.1.plmn",
		"ICCID":                "X_FH_MobileNetwork.SIM.1.ICCID",
		"TodayTotalTxBytes":    "X_FH_MobileNetwork.TrafficStats.TodayTotalTxBytes",
		"TodayTotalRxBytes":    "X_FH_MobileNetwork.TrafficStats.TodayTotalRxBytes",
		"TodayTotalBytes":      "X_FH_MobileNetwork.TrafficStats.TodayTotalBytes",
		"MonthTxBytes":         "X_FH_MobileNetwork.TrafficStats.MonthTxBytes",
		"MonthRxBytes":         "X_FH_MobileNetwork.TrafficStats.MonthRxBytes",
		"MonthTotalBytes":      "X_FH_MobileNetwork.TrafficStats.MonthTotalBytes",
		"SpeedRxBytes":         "X_FH_MobileNetwork.TrafficStats.SpeedRxBytes",
		"SpeedTxBytes":         "X_FH_MobileNetwork.TrafficStats.SpeedTxBytes",
		"TodayThresholdSwitch": "X_FH_MobileNetwork.TrafficStats.TodayThresholdSwitch",
		"TodayThresholdBytes":  "X_FH_MobileNetwork.TrafficStats.TodayThresholdBytes",
		"TodayExcceed":         "X_FH_MobileNetwork.TrafficStats.TodayExcceed",
		"MonthThresholdSwitch": "X_FH_MobileNetwork.TrafficStats.monthThresholdSwitch",
		"MonthThresholdBytes":  "X_FH_MobileNetwork.TrafficStats.MonthThresholdBytes",
		"MonthExcceed":         "X_FH_MobileNetwork.TrafficStats.MonthExcceed",
		"MonthStartDay":        "X_FH_MobileNetwork.TrafficStats.MonthStartDay",
		"LockBandEnable":       "X_FH_MobileNetwork.NetworkSettings.LockBandEnable",
		"NRLockBAND":           "X_FH_MobileNetwork.NetworkSettings.NRLockBAND",
		"LTELockBAND":          "X_FH_MobileNetwork.NetworkSettings.LTELockBAND",
	})
	if err != nil {
		return nil, nil, err
	}
	safeG1 := make(map[string]string, len(g1))
	for k, v := range g1 {
		if k == "ICCID" {
			safeG1[k] = "<masked>"
		} else {
			safeG1[k] = v
		}
	}
	raw["device_sim_traffic"] = safeG1

	// Group 2: RadioSignalParameter + Neighbour Cells
	g2, err := c.GetXMLNodes(map[string]string{
		"TAC":          "X_FH_MobileNetwork.RadioSignalParameter.TAC",
		"PLMN":         "X_FH_MobileNetwork.RadioSignalParameter.PLMN",
		"WorkMode":     "X_FH_MobileNetwork.RadioSignalParameter.WorkMode",
		"DL_AMBR":      "X_FH_MobileNetwork.RadioSignalParameter.DL_AMBR",
		"UL_AMBR":      "X_FH_MobileNetwork.RadioSignalParameter.UL_AMBR",
		"SPN":          "X_FH_MobileNetwork.RadioSignalParameter.SPN",
		"Signal_Level": "X_FH_MobileNetwork.RadioSignalParameter.Signal_Level",
		"NR_Band":      "X_FH_MobileNetwork.RadioSignalParameter.NR_Band",
		"NR_PCI":       "X_FH_MobileNetwork.RadioSignalParameter.NR_PCI",
		"SSB_RSRP":     "X_FH_MobileNetwork.RadioSignalParameter.SSB_RSRP",
		"SSB_RSRQ":     "X_FH_MobileNetwork.RadioSignalParameter.SSB_RSRQ",
		"SSB_SINR":     "X_FH_MobileNetwork.RadioSignalParameter.SSB_SINR",
		"SSB_RSSI":     "X_FH_MobileNetwork.RadioSignalParameter.SSB_RSSI",
		"NR_Power":     "X_FH_MobileNetwork.RadioSignalParameter.NR_Power",
		"NR_CQI":       "X_FH_MobileNetwork.RadioSignalParameter.NR_CQI",
		"NR_QCI":       "X_FH_MobileNetwork.RadioSignalParameter.NR_QCI",
		"NCGI":         "X_FH_MobileNetwork.RadioSignalParameter.NCGI",
		"BAND":         "X_FH_MobileNetwork.RadioSignalParameter.BAND",
		"PCI":          "X_FH_MobileNetwork.RadioSignalParameter.PCI",
		"RSRP":         "X_FH_MobileNetwork.RadioSignalParameter.RSRP",
		"RSRQ":         "X_FH_MobileNetwork.RadioSignalParameter.RSRQ",
		"SINR":         "X_FH_MobileNetwork.RadioSignalParameter.SINR",
		"RSSI":         "X_FH_MobileNetwork.RadioSignalParameter.RSSI",
		"LTE_Power":    "X_FH_MobileNetwork.RadioSignalParameter.LTE_Power",
		"LTE_CQI":      "X_FH_MobileNetwork.RadioSignalParameter.LTE_CQI",
		"QCI":          "X_FH_MobileNetwork.RadioSignalParameter.QCI",
		"ECGI":         "X_FH_MobileNetwork.RadioSignalParameter.ECGI",
		"BAND_NBR":     "X_FH_MobileNetwork.RadioSignalParameter.BAND_NBR",
		"EARFCN_NBR":   "X_FH_MobileNetwork.RadioSignalParameter.EARFCN_NBR",
		"PCI_NBR":      "X_FH_MobileNetwork.RadioSignalParameter.PCI_NBR",
		"RSRP_NBR":     "X_FH_MobileNetwork.RadioSignalParameter.RSRP_NBR",
		"SINR_NBR":     "X_FH_MobileNetwork.RadioSignalParameter.SINR_NBR",
	})
	if err != nil {
		return nil, nil, err
	}
	raw["radio"] = g2

	// Group 3: Carrier Aggregation (PCC + SCC)
	g3, err := c.GetXMLNodes(map[string]string{
		"pccType":         "X_FH_MobileNetwork.NetworkInfo.PCCInfo.pccType",
		"pccBand":         "X_FH_MobileNetwork.NetworkInfo.PCCInfo.pccBand",
		"pccPci":          "X_FH_MobileNetwork.NetworkInfo.PCCInfo.pccPci",
		"pccArfcn":        "X_FH_MobileNetwork.NetworkInfo.PCCInfo.pccArfcn",
		"pccDlBandWidth":  "X_FH_MobileNetwork.NetworkInfo.PCCInfo.pccDlBandWidth",
		"pccUlBandWidth":  "X_FH_MobileNetwork.NetworkInfo.PCCInfo.pccUlBandWidth",
		"pccDlModulation": "X_FH_MobileNetwork.NetworkInfo.PCCInfo.pccDlModulation",
		"pccUlModulation": "X_FH_MobileNetwork.NetworkInfo.PCCInfo.pccUlModulation",
		"pccDlMimo":       "X_FH_MobileNetwork.NetworkInfo.PCCInfo.pccDlMimo",
		"pccUlMimo":       "X_FH_MobileNetwork.NetworkInfo.PCCInfo.pccUlMimo",
		"pccCQI":          "X_FH_MobileNetwork.NetworkInfo.PCCInfo.pccCQI",
		"rank":            "X_FH_MobileNetwork.NetworkInfo.PCCInfo.rank",
		"path_loss":       "X_FH_MobileNetwork.NetworkInfo.PCCInfo.path_loss",
		"sccNumbers":      "X_FH_MobileNetwork.NetworkInfo.SCCInfos.sccNumbers",
		"sccType":         "X_FH_MobileNetwork.NetworkInfo.SCCInfos.sccType",
		"sccState":        "X_FH_MobileNetwork.NetworkInfo.SCCInfos.sccState",
		"sccBand":         "X_FH_MobileNetwork.NetworkInfo.SCCInfos.sccBand",
		"sccPci":          "X_FH_MobileNetwork.NetworkInfo.SCCInfos.sccPci",
		"sccArfcn":        "X_FH_MobileNetwork.NetworkInfo.SCCInfos.sccArfcn",
		"sccDlBandWidth":  "X_FH_MobileNetwork.NetworkInfo.SCCInfos.sccDlBandWidth",
		"sccUlBandWidth":  "X_FH_MobileNetwork.NetworkInfo.SCCInfos.sccUlBandWidth",
		"sccDlMimo":       "X_FH_MobileNetwork.NetworkInfo.SCCInfos.sccDlMimo",
		"sccDlModulation": "X_FH_MobileNetwork.NetworkInfo.SCCInfos.sccDlModulation",
	})
	if err != nil {
		// CA info is optional; don't fail snapshot if firmware omits one field
		g3 = map[string]string{}
	}
	raw["ca"] = g3

	snap := &Snapshot{
		FetchedAt:        time.Now().Unix(),
		ModelName:        firstNonEmpty(g1["ModelName"], c.cachedModel, "LG6851F"),
		HardwareVersion:  g1["HardwareVersion"],
		SoftwareVersion:  g1["SoftwareVersion"],
		SerialNumber:     g1["SerialNumber"],
		MAC:              c.cachedMAC,
		UptimeSec:        parseInt64(g1["UpTime"]),
		CPUUsage:         parseFloat(g1["CPUUsage"]),
		Temp5G:           parseTemp(g1["Modem5GTemperature"]),
		Temp4G:           parseTemp(g1["Modem4GTemperature"]),
		SIMStatus:        g1["SIMStatus"],
		CarrierName:      mapCarrierName(firstNonEmpty(g1["CarrierName"], g2["SPN"]), firstNonEmpty(g2["PLMN"], g1["SIMPLMN"])),
		PLMN:             firstNonEmpty(g2["PLMN"], g1["SIMPLMN"]),
		ICCID:            cleanVal(g1["ICCID"]),
		WorkMode:         firstNonEmpty(g2["WorkMode"], g1["NetworkMode"]),
		RegisterStatus:   g1["RegisterStatus"],
		NetworkMode:      g1["NetworkMode"],
		TAC:              g2["TAC"],
		DLAMBR:           g2["DL_AMBR"],
		ULAMBR:           g2["UL_AMBR"],
		SignalLevel:      g2["Signal_Level"],
		LockBandEnable:   g1["LockBandEnable"],
		NRLockBand:       g1["NRLockBAND"],
		LTELockBand:      g1["LTELockBAND"],
		TodayRxBytes:     parseInt64(g1["TodayTotalRxBytes"]),
		TodayTxBytes:     parseInt64(g1["TodayTotalTxBytes"]),
		TodayTotalBytes:  parseInt64(g1["TodayTotalBytes"]),
		MonthRxBytes:     parseInt64(g1["MonthRxBytes"]),
		MonthTxBytes:     parseInt64(g1["MonthTxBytes"]),
		MonthTotalBytes:  parseInt64(g1["MonthTotalBytes"]),
		SpeedRxBytes:     parseInt64(g1["SpeedRxBytes"]),
		SpeedTxBytes:     parseInt64(g1["SpeedTxBytes"]),
		TodayLimitEnable: strings.TrimSpace(g1["TodayThresholdSwitch"]) == "1",
		TodayLimitBytes:  parseBytesInt64(g1["TodayThresholdBytes"]),
		TodayExceeded:    strings.TrimSpace(g1["TodayExcceed"]) == "1",
		MonthLimitEnable: strings.TrimSpace(g1["MonthThresholdSwitch"]) == "1",
		MonthLimitBytes:  parseBytesInt64(g1["MonthThresholdBytes"]),
		MonthExceeded:    strings.TrimSpace(g1["MonthExcceed"]) == "1",
		MonthStartDay:    int(parseInt64(g1["MonthStartDay"])),
	}
	if snap.TodayTotalBytes == 0 {
		snap.TodayTotalBytes = snap.TodayRxBytes + snap.TodayTxBytes
	}
	if snap.MonthTotalBytes == 0 {
		snap.MonthTotalBytes = snap.MonthRxBytes + snap.MonthTxBytes
	}

	memTot := parseFloat(g1["MemoryTotal"])
	memFree := parseFloat(g1["MemoryFree"])
	if memTot > 0 {
		snap.MemPercent = ((memTot - memFree) / memTot) * 100
	}

	// Choose primary 5G NR signal when present, fallback to LTE
	nrBand := cleanVal(g2["NR_Band"])
	nrRSRP, hasNRRSRP := parseFloatOK(g2["SSB_RSRP"])
	if nrBand != "" || hasNRRSRP {
		snap.RAT = "5G NR"
		snap.Band = normalizeBand(nrBand, true)
		snap.PCI = cleanVal(g2["NR_PCI"])
		snap.CellID = cleanVal(g2["NCGI"])
		if hasNRRSRP {
			snap.RSRP, snap.HasRSRP = nrRSRP, true
		}
		if v, ok := parseFloatOK(g2["SSB_RSRQ"]); ok {
			snap.RSRQ, snap.HasRSRQ = v, true
		}
		if v, ok := parseFloatOK(g2["SSB_SINR"]); ok {
			snap.SINR, snap.HasSINR = v, true
		}
		if v, ok := parseFloatOK(g2["SSB_RSSI"]); ok {
			snap.RSSI, snap.HasRSSI = v, true
		}
		if v, ok := parseIntOK(g2["NR_CQI"]); ok {
			snap.CQI, snap.HasCQI = v, true
		}
		snap.QCI = cleanVal(g2["NR_QCI"])
		snap.TxPower = cleanVal(g2["NR_Power"])
	} else {
		snap.RAT = "4G LTE"
		snap.Band = normalizeBand(cleanVal(g2["BAND"]), false)
		snap.PCI = cleanVal(g2["PCI"])
		snap.CellID = cleanVal(g2["ECGI"])
		if v, ok := parseFloatOK(g2["RSRP"]); ok {
			snap.RSRP, snap.HasRSRP = v, true
		}
		if v, ok := parseFloatOK(g2["RSRQ"]); ok {
			snap.RSRQ, snap.HasRSRQ = v, true
		}
		if v, ok := parseFloatOK(g2["SINR"]); ok {
			snap.SINR, snap.HasSINR = v, true
		}
		if v, ok := parseFloatOK(g2["RSSI"]); ok {
			snap.RSSI, snap.HasRSSI = v, true
		}
		if v, ok := parseIntOK(g2["LTE_CQI"]); ok {
			snap.CQI, snap.HasCQI = v, true
		}
		snap.QCI = cleanVal(g2["QCI"])
		snap.TxPower = cleanVal(g2["LTE_Power"])
	}

	// Carrier Aggregation (PCC + SCCs)
	if cleanVal(g3["pccBand"]) != "" || cleanVal(g3["pccType"]) != "" {
		isNR := strings.Contains(strings.ToUpper(g3["pccType"]), "NR") || snap.RAT == "5G NR"
		pcc := CarrierInfo{
			Role:         "主载波 (PCC)",
			Type:         firstNonEmpty(cleanVal(g3["pccType"]), "NR PCC"),
			State:        "activated",
			Band:         normalizeBand(cleanVal(g3["pccBand"]), isNR),
			PCI:          cleanVal(g3["pccPci"]),
			ARFCN:        cleanVal(g3["pccArfcn"]),
			DLBandwidth:  cleanVal(g3["pccDlBandWidth"]),
			ULBandwidth:  cleanVal(g3["pccUlBandWidth"]),
			DLMimo:       cleanVal(g3["pccDlMimo"]),
			ULMimo:       cleanVal(g3["pccUlMimo"]),
			DLModulation: cleanVal(g3["pccDlModulation"]),
			ULModulation: cleanVal(g3["pccUlModulation"]),
			CQI:          cleanVal(g3["pccCQI"]),
			Rank:         cleanVal(g3["rank"]),
			PathLoss:     cleanVal(g3["path_loss"]),
		}
		snap.Carriers = append(snap.Carriers, pcc)
		if snap.ARFCN == "" {
			snap.ARFCN = pcc.ARFCN
		}
		snap.DLBandwidth = pcc.DLBandwidth
		snap.DLMimo = pcc.DLMimo
		snap.DLMod = pcc.DLModulation
		if !snap.HasCQI {
			if v, ok := parseIntOK(pcc.CQI); ok {
				snap.CQI, snap.HasCQI = v, true
			}
		}
	}
	// Parse SCCs (may be single or delimited list)
	sccBands := splitList(g3["sccBand"])
	sccTypes := splitList(g3["sccType"])
	sccStates := splitList(g3["sccState"])
	sccPCIs := splitList(g3["sccPci"])
	sccArfcns := splitList(g3["sccArfcn"])
	sccDLBWs := splitList(g3["sccDlBandWidth"])
	sccULBWs := splitList(g3["sccUlBandWidth"])
	sccDLMimos := splitList(g3["sccDlMimo"])
	sccDLMods := splitList(g3["sccDlModulation"])
	for i := 0; i < len(sccBands); i++ {
		if cleanVal(sccBands[i]) == "" {
			continue
		}
		st := idxStr(sccTypes, i)
		isNR := strings.Contains(strings.ToUpper(st), "NR")
		snap.Carriers = append(snap.Carriers, CarrierInfo{
			Role:         fmt.Sprintf("辅载波 %d (SCC)", i+1),
			Type:         firstNonEmpty(st, "SCC"),
			State:        firstNonEmpty(idxStr(sccStates, i), "-"),
			Band:         normalizeBand(sccBands[i], isNR),
			PCI:          idxStr(sccPCIs, i),
			ARFCN:        idxStr(sccArfcns, i),
			DLBandwidth:  idxStr(sccDLBWs, i),
			ULBandwidth:  idxStr(sccULBWs, i),
			DLMimo:       idxStr(sccDLMimos, i),
			DLModulation: idxStr(sccDLMods, i),
		})
	}

	// Parse Neighbour Cells
	nbBands := splitList(g2["BAND_NBR"])
	nbArfcns := splitList(g2["EARFCN_NBR"])
	nbPCIs := splitList(g2["PCI_NBR"])
	nbRSRPs := splitList(g2["RSRP_NBR"])
	nbSINRs := splitList(g2["SINR_NBR"])
	maxNb := maxInts(len(nbBands), len(nbPCIs), len(nbArfcns))
	for i := 0; i < maxNb; i++ {
		b := cleanVal(idxStr(nbBands, i))
		p := cleanVal(idxStr(nbPCIs, i))
		a := cleanVal(idxStr(nbArfcns, i))
		if b == "" && p == "" {
			continue
		}
		rsrpStr := cleanVal(idxStr(nbRSRPs, i))
		sinrStr := cleanVal(idxStr(nbSINRs, i))
		rsrpV, _ := parseFloatOK(rsrpStr)
		sinrV, _ := parseFloatOK(sinrStr)
		snap.Neighbours = append(snap.Neighbours, NeighbourCell{
			Band:   b,
			ARFCN:  a,
			PCI:    p,
			RSRP:   rsrpStr,
			SINR:   sinrStr,
			RSRPNo: rsrpV,
			SINRNo: sinrV,
		})
	}
	// If main ARFCN still empty, match from neighbour cell with same Band & PCI
	if snap.ARFCN == "" && snap.PCI != "" {
		for _, nb := range snap.Neighbours {
			if nb.PCI == snap.PCI && strings.EqualFold(nb.Band, snap.Band) {
				snap.ARFCN = nb.ARFCN
				break
			}
		}
	}

	// Group 4: Modem, SIM, WAN IPv6, Wi-Fi, Antenna, LockCell, TimedReboot (cached 3m unless forced or SIM changed)
	var g4 map[string]string
	var err4 error
	needExt := forceAll || len(c.cachedExtRaw) == 0 || time.Since(c.cachedExtAt) >= 3*time.Minute || (snap.ICCID != "" && snap.ICCID != c.cachedExtICCID)
	if needExt {
		g4, err4 = c.GetXMLNodes(map[string]string{
			"ModemModel":      "DeviceInfo.ModemModel",
			"ModemSW":         "DeviceInfo.MobileModuleSoftwareVersion",
			"SimSlot":         "X_FH_MobileNetwork.NetworkSettings.X_FH_SIM_Slot",
			"Antenna":         "X_FH_MobileNetwork.NetworkSettings.AntennaOutterSwitch",
			"IMEI":            "X_FH_MobileNetwork.SIM.1.IMEI",
			"IMSI":            "X_FH_MobileNetwork.SIM.1.IMSI",
			"ICCID":           "X_FH_MobileNetwork.SIM.1.ICCID",
			"PhoneNumber":     "X_FH_MobileNetwork.SIM.1.PhoneNumber",
			"APN1":            "X_FH_MobileNetwork.ConfigurationManagement.Management.1.APN",
			"LockCellEnable":  "X_FH_MobileNetwork.LockCellList.LockEnable",
			"LockCellNRARFCN": "X_FH_MobileNetwork.LockCellList.NRARFCN",
			"LockCellNRPCI":   "X_FH_MobileNetwork.LockCellList.PCI",
			"TimedRebootEn":   "DeviceInfo.TimedReboot.1.enable",
			"TimedRebootTime": "DeviceInfo.TimedReboot.1.time",
			"TimedRebootDays": "DeviceInfo.TimedReboot.1.week_of_day",
			"WifiBandSteer":   "WiFi.WifiBandSteering.Enable",
			"SSID1":           "WiFi.SSID.1.SSID",
			"SSID1En":         "WiFi.SSID.1.Enable",
			"SSID5":           "WiFi.SSID.5.SSID",
			"SSID5En":         "WiFi.SSID.5.Enable",
			"Radio1En":        "WiFi.Radio.1.Enable",
			"Radio1BW":        "WiFi.Radio.1.OperatingChannelBandwidth",
			"Radio1Ch":        "WiFi.Radio.1.Channel",
			"Radio2En":        "WiFi.Radio.2.Enable",
			"Radio2BW":        "WiFi.Radio.2.OperatingChannelBandwidth",
			"Radio2Ch":        "WiFi.Radio.2.Channel",
			"WAN1Status":      "WANDevice.1.WANConnectionDevice.1.WANIPConnection.1.ConnectionStatus",
			"WAN1IP":          "WANDevice.1.WANConnectionDevice.1.WANIPConnection.1.ExternalIPAddress",
			"WAN1IPv6":        "WANDevice.1.WANConnectionDevice.1.WANIPConnection.1.X_FH_IPv6IPAddress",
			"WAN1IPv6Prefix":  "WANDevice.1.WANConnectionDevice.1.WANIPConnection.1.X_FH_IPv6Prefix",
			"WAN1DNS":         "WANDevice.1.WANConnectionDevice.1.WANIPConnection.1.DNSServers",
			"WAN1IPv6DNS":     "WANDevice.1.WANConnectionDevice.1.WANIPConnection.1.X_FH_IPv6DNSServers",
		})
		if err4 == nil {
			c.cachedExtRaw = g4
			c.cachedExtAt = time.Now()
			if ic := cleanVal(g4["ICCID"]); ic != "" {
				c.cachedExtICCID = ic
			} else if snap.ICCID != "" {
				c.cachedExtICCID = snap.ICCID
			}
		}
	} else {
		g4 = c.cachedExtRaw
	}
	if err4 == nil && len(g4) > 0 {
		snap.ModemModel = cleanVal(g4["ModemModel"])
		snap.ModemSW = cleanVal(g4["ModemSW"])
		snap.SIMSlot = mapSimSlot(g4["SimSlot"])
		snap.IMEI = cleanVal(g4["IMEI"])
		snap.IMSI = cleanVal(g4["IMSI"])
		snap.ICCID = cleanVal(g4["ICCID"])
		snap.PhoneNumber = cleanVal(g4["PhoneNumber"])
		snap.APN = cleanVal(g4["APN1"])
		if g4["Antenna"] == "1" {
			snap.AntennaMode = "外置天线"
		} else if g4["Antenna"] == "0" {
			snap.AntennaMode = "内置天线"
		}
		snap.LockCellEnable = g4["LockCellEnable"]
		snap.LockCellARFCN = cleanVal(g4["LockCellNRARFCN"])
		snap.LockCellPCI = cleanVal(g4["LockCellNRPCI"])
		snap.TimedRebootEn = g4["TimedRebootEn"] == "1"
		snap.TimedRebootText = formatTimedReboot(snap.TimedRebootEn, g4["TimedRebootDays"], g4["TimedRebootTime"])
		snap.WANStatus = cleanVal(g4["WAN1Status"])
		snap.WANIP = cleanVal(g4["WAN1IP"])
		snap.WANIPv6 = cleanVal(g4["WAN1IPv6"])
		snap.WANIPv6Prefix = cleanVal(g4["WAN1IPv6Prefix"])
		snap.WANDNS = cleanVal(g4["WAN1DNS"])
		snap.WANIPv6DNS = cleanVal(g4["WAN1IPv6DNS"])
		snap.WiFiBandSteer = g4["WifiBandSteer"] == "1"
		radio1On := g4["Radio1En"] == "1" || (g4["Radio1En"] == "" && g4["SSID1En"] == "1")
		radio2On := g4["Radio2En"] == "1" || (g4["Radio2En"] == "" && g4["SSID5En"] == "1")
		if cleanVal(g4["SSID1"]) != "" {
			snap.WiFiBands = append(snap.WiFiBands, WiFiBandInfo{
				Band:      "2.4G",
				SSID:      cleanVal(g4["SSID1"]),
				Enabled:   radio1On && g4["SSID1En"] != "0",
				Bandwidth: cleanVal(g4["Radio1BW"]),
				Channel:   cleanVal(g4["Radio1Ch"]),
			})
		}
		if cleanVal(g4["SSID5"]) != "" {
			snap.WiFiBands = append(snap.WiFiBands, WiFiBandInfo{
				Band:      "5G",
				SSID:      cleanVal(g4["SSID5"]),
				Enabled:   radio2On && g4["SSID5En"] != "0",
				Bandwidth: cleanVal(g4["Radio2BW"]),
				Channel:   cleanVal(g4["Radio2Ch"]),
			})
		}
		// Keep non-sensitive fields in raw debug
		safeG4 := make(map[string]string, len(g4))
		for k, v := range g4 {
			if k == "IMEI" || k == "IMSI" || k == "ICCID" || k == "PhoneNumber" {
				safeG4[k] = "<masked>"
			} else {
				safeG4[k] = v
			}
		}
		raw["extended"] = safeG4
	}

	// Group 5: Connected LAN & Wi-Fi Hosts (cached 60s unless forced)
	needHosts := forceAll || c.cachedHostsAt.IsZero() || time.Since(c.cachedHostsAt) >= 60*time.Second
	if !needHosts {
		snap.Hosts = c.cachedHosts
		snap.OnlineHosts = c.cachedOnline
		snap.OfflineHosts = c.cachedOffline
		raw["hosts_count"] = len(c.cachedHosts)
	} else {
		hostRows, err5 := c.GetXMLChildNodes("LANDevice.1.Hosts.Host.", map[string]string{
			"HostName":        "HostName",
			"DevName":         "DevName",
			"MACAddress":      "MACAddress",
			"IPAddress":       "IPAddress",
			"IPv6Address":     "IPv6Address",
			"Active":          "Active",
			"UpSpeed":         "UpSpeed",
			"DownSpeed":       "DownSpeed",
			"ConnectionType":  "ConnectionType",
			"Port":            "Port",
			"OnlineTime":      "OnlineTime",
			"Layer2Interface": "Layer2Interface",
		})
		if err5 == nil {
			hosts := make([]HostDevice, 0, len(hostRows))
			for _, row := range hostRows {
				mac := strings.ToUpper(cleanVal(row["MACAddress"]))
				if mac == "" {
					continue
				}
				active := row["Active"] == "1"
				devName := cleanVal(row["DevName"])
				hostName := cleanVal(row["HostName"])
				if strings.EqualFold(hostName, "unknown") {
					hostName = ""
				}
				dispName := firstNonEmpty(devName, hostName, mac)
				aType, aText := parseHostAccess(row["ConnectionType"], row["Layer2Interface"], row["Port"])
				hd := HostDevice{
					Index:      int(parseInt64(row["child_node_idx"])),
					Name:       dispName,
					HostName:   hostName,
					DevName:    devName,
					MAC:        mac,
					IP:         cleanVal(row["IPAddress"]),
					IPv6:       cleanVal(row["IPv6Address"]),
					Active:     active,
					AccessType: aType,
					AccessText: aText,
					Port:       cleanVal(row["Port"]),
					UpSpeed:    parseInt64(row["UpSpeed"]),
					DownSpeed:  parseInt64(row["DownSpeed"]),
					OnlineSec:  parseInt64(row["OnlineTime"]),
				}
				if active {
					snap.OnlineHosts++
				} else {
					snap.OfflineHosts++
				}
				hosts = append(hosts, hd)
			}
			sort.Slice(hosts, func(i, j int) bool {
				if hosts[i].Active != hosts[j].Active {
					return hosts[i].Active
				}
				if hosts[i].DownSpeed+hosts[i].UpSpeed != hosts[j].DownSpeed+hosts[j].UpSpeed {
					return hosts[i].DownSpeed+hosts[i].UpSpeed > hosts[j].DownSpeed+hosts[j].UpSpeed
				}
				if hosts[i].OnlineSec != hosts[j].OnlineSec {
					return hosts[i].OnlineSec > hosts[j].OnlineSec
				}
				return hosts[i].Name < hosts[j].Name
			})
			snap.Hosts = hosts
			c.cachedHosts = hosts
			c.cachedOnline = snap.OnlineHosts
			c.cachedOffline = snap.OfflineHosts
			c.cachedHostsAt = time.Now()
			raw["hosts_count"] = len(hosts)
		}
	}

	return snap, raw, nil
}

func (c *Client) GetSMSList() ([]SMS, any, error) {
	txt, err := c.postEncrypted("/fh_api/tmp/FHAPIS", "get_sms_data", nil, true)
	if err != nil {
		return nil, nil, err
	}
	if txt == "" {
		return nil, nil, nil
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(txt), &root); err != nil {
		return nil, nil, fmt.Errorf("parse sms json: %w", err)
	}
	var list []SMS
	for _, sessVal := range root {
		sessMap, ok := sessVal.(map[string]any)
		if !ok {
			continue
		}
		phone := asStr(sessMap["session_phone"])
		for _, itemVal := range sessMap {
			itemMap, ok := itemVal.(map[string]any)
			if !ok {
				continue
			}
			if _, hasContent := itemMap["msg_content"]; !hasContent {
				continue
			}
			content := asStr(itemMap["msg_content"])
			smsTime := asStr(itemMap["time"])
			cpeID := asStr(itemMap["childnode"])
			isRead := asStr(itemMap["isOpened"]) == "1"
			isSent := strings.EqualFold(asStr(itemMap["rcvorsend"]), "send")
			sender := ExtractSender(content, phone)
			otp := ""
			if !isSent {
				otp = ExtractOTP(content)
			}
			fp := smsFingerprint(phone, smsTime, content, isSent)
			list = append(list, SMS{
				Fingerprint: fp,
				CPEID:       cpeID,
				Phone:       phone,
				Sender:      sender,
				OTPCode:     otp,
				Content:     content,
				Time:        smsTime,
				IsRead:      isRead,
				IsSent:      isSent,
			})
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Time != list[j].Time {
			return list[i].Time > list[j].Time
		}
		return list[i].CPEID > list[j].CPEID
	})
	return list, root, nil
}

func (c *Client) MarkSMSRead(cpeID string) error {
	if cpeID == "" {
		return nil
	}
	key := "smsIsopend" + cpeID
	return c.SetXMLNodes(
		map[string]string{key: "InternetGatewayDevice.X_FH_MobileNetwork.SMS_Recv.SMS_RecvMsg." + cpeID + ".isOpened"},
		map[string]string{key: "1"},
	)
}

func (c *Client) ReconnectCellular() error {
	// Toggle airplane mode briefly so modem drops and re-registers cleanly with a fresh CGNAT IP
	if err := c.SetXMLNodes(
		map[string]string{"airplan_on": "InternetGatewayDevice.X_FH_MobileNetwork.NetworkSettings.airplan_on"},
		map[string]string{"airplan_on": "1"},
	); err != nil {
		return fmt.Errorf("enable airplane mode: %w", err)
	}
	time.Sleep(3 * time.Second)
	if err := c.SetXMLNodes(
		map[string]string{"airplan_on": "InternetGatewayDevice.X_FH_MobileNetwork.NetworkSettings.airplan_on"},
		map[string]string{"airplan_on": "0"},
	); err != nil {
		return fmt.Errorf("disable airplane mode: %w", err)
	}
	return nil
}

func (c *Client) SendSMS(phone, content string) error {
	phone = strings.TrimSpace(phone)
	content = strings.TrimSpace(content)
	if phone == "" || content == "" {
		return errors.New("收件号码和短信内容不能为空")
	}
	schema := "GSM_8BIT"
	for _, r := range content {
		if r >= 1000 {
			schema = "GSM_UCS2"
			break
		}
	}
	txt, err := c.postEncrypted("/fh_api/tmp/FHAPIS", "send_msg", map[string]string{
		"recv_number":   phone,
		"encode_schema": schema,
		"content":       content,
	}, true)
	if err != nil {
		return err
	}
	if txt != "" {
		var res struct {
			Result any `json:"result"`
		}
		if err := json.Unmarshal([]byte(txt), &res); err == nil && res.Result != nil {
			rStr := asStr(res.Result)
			if rStr != "" && rStr != "0" && strings.ToLower(rStr) != "true" {
				return fmt.Errorf("CPE 返回发送失败 (result=%s)", rStr)
			}
		}
	}
	return nil
}

func (c *Client) RebootCPE() error {
	_, _ = c.postEncrypted("/fh_api/tmp/FHAPIS", "do_cmd_web", map[string]string{"key": "RECORD_MESSAGE_WEB"}, true)
	_, err := c.postEncrypted("/fh_api/tmp/FHAPIS", "do_cmd_web", map[string]string{"key": "REBOOT_WEB"}, true)
	if err != nil {
		return fmt.Errorf("reboot cpe: %w", err)
	}
	c.ResetSession()
	return nil
}

func (c *Client) CalibrateMonthTraffic(usedBytes int64) error {
	if usedBytes < 0 {
		usedBytes = 0
	}
	txt, err := c.postEncrypted("/fh_api/tmp/FHAPIS", "traffic_clear_calibration", map[string]string{
		"action":         "calibration",
		"calibrationVal": strconv.FormatInt(usedBytes, 10),
	}, true)
	if err != nil {
		return fmt.Errorf("calibrate month traffic: %w", err)
	}
	if txt != "" {
		var res struct {
			Success any `json:"success"`
		}
		if err := json.Unmarshal([]byte(txt), &res); err == nil && res.Success != nil {
			s := strings.ToLower(strings.TrimSpace(asStr(res.Success)))
			if s != "" && s != "true" && s != "0" && s != "1" {
				return fmt.Errorf("CPE 流量校准返回异常 (success=%s)", s)
			}
		}
	}
	return nil
}

func (c *Client) SaveTrafficToFlash() error {
	_, err := c.postEncrypted("/fh_api/tmp/FHAPIS", "do_cmd_web", map[string]string{"key": "RECORD_MESSAGE_WEB"}, true)
	if err != nil {
		return fmt.Errorf("save traffic to flash: %w", err)
	}
	return nil
}

func (c *Client) SetTrafficLimits(monthStartDay *int, monthEnable *bool, monthLimitBytes *int64, todayEnable *bool, todayLimitBytes *int64) error {
	urls := map[string]string{}
	vals := map[string]string{}
	if monthStartDay != nil {
		d := *monthStartDay
		if d < 1 || d > 28 {
			return fmt.Errorf("结算起始日须在 1–28 之间")
		}
		urls["MonthStartDay"] = "X_FH_MobileNetwork.TrafficStats.MonthStartDay"
		vals["MonthStartDay"] = strconv.Itoa(d)
	}
	if monthEnable != nil {
		urls["MonthTrafficSwitch"] = "X_FH_MobileNetwork.TrafficStats.monthThresholdSwitch"
		if *monthEnable {
			vals["MonthTrafficSwitch"] = "1"
		} else {
			vals["MonthTrafficSwitch"] = "0"
		}
	}
	if monthLimitBytes != nil {
		v := *monthLimitBytes
		if v < 0 {
			v = 0
		}
		urls["MonthTrafficInput"] = "X_FH_MobileNetwork.TrafficStats.MonthThresholdBytes"
		vals["MonthTrafficInput"] = strconv.FormatInt(v, 10)
	}
	if todayEnable != nil {
		urls["DayTrafficSwitch"] = "X_FH_MobileNetwork.TrafficStats.TodayThresholdSwitch"
		if *todayEnable {
			vals["DayTrafficSwitch"] = "1"
		} else {
			vals["DayTrafficSwitch"] = "0"
		}
	}
	if todayLimitBytes != nil {
		v := *todayLimitBytes
		if v < 0 {
			v = 0
		}
		urls["DayTrafficInput"] = "X_FH_MobileNetwork.TrafficStats.TodayThresholdBytes"
		vals["DayTrafficInput"] = strconv.FormatInt(v, 10)
	}
	if len(urls) == 0 {
		return nil
	}
	return c.SetXMLNodes(urls, vals)
}

func parseBytesInt64(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil && f >= 0 {
		return int64(math.Round(f))
	}
	return 0
}

func parseHostAccess(connType, l2, port string) (string, string) {
	low := strings.ToLower(l2)
	if strings.Contains(low, "wlanconfiguration.") {
		idxStr := l2[strings.LastIndex(l2, ".")+1:]
		idx := parseInt64(idxStr)
		if idx >= 5 {
			return "wifi5", "5G Wi-Fi"
		}
		return "wifi24", "2.4G Wi-Fi"
	}
	if strings.Contains(low, "lanethernetinterfaceconfig.") {
		idxStr := l2[strings.LastIndex(l2, ".")+1:]
		if idxStr != "" {
			return "wired", "有线 LAN" + idxStr
		}
		return "wired", "有线"
	}
	if connType == "1" {
		return "wifi", "Wi-Fi"
	}
	if port != "" && port != "0" {
		return "wired", "有线 LAN" + port
	}
	return "wired", "有线"
}

func mapSimSlot(v string) string {
	switch strings.TrimSpace(v) {
	case "0", "1":
		return "实体 SIM 卡"
	case "2":
		return "内置 eSIM"
	default:
		return "实体 SIM 卡"
	}
}

func formatTimedReboot(en bool, days, t string) string {
	if !en {
		return "未开启"
	}
	dayMap := map[string]string{
		"Monday": "周一", "Tuesday": "周二", "Wednesday": "周三",
		"Thursday": "周四", "Friday": "周五", "Saturday": "周六", "Sunday": "周日",
		"Everyday": "每天", "All": "每天",
	}
	var out []string
	for _, d := range splitList(days) {
		if cn, ok := dayMap[d]; ok {
			out = append(out, cn)
		} else if d != "" {
			out = append(out, d)
		}
	}
	if len(out) == 7 {
		return "每天 " + t
	}
	if len(out) == 0 {
		return "已开启 " + t
	}
	return "每" + strings.Join(out, "、") + " " + t
}

func smsFingerprint(phone, smsTime, content string, isSent bool) string {
	dir := "recv"
	if isSent {
		dir = "send"
	}
	h := sha256.Sum256([]byte(dir + "|" + strings.TrimSpace(phone) + "|" + strings.TrimSpace(smsTime) + "|" + strings.TrimSpace(content)))
	return hex.EncodeToString(h[:16])
}

func asStr(v any) string {
	if v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

func cleanVal(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || s == "-" || s == "--" || strings.EqualFold(s, "null") || strings.EqualFold(s, "none") || strings.EqualFold(s, "N/A") {
		return ""
	}
	return s
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if c := cleanVal(v); c != "" {
			return c
		}
	}
	return ""
}

var reNum = regexp.MustCompile(`[-+]?\d+(?:\.\d+)?`)

func parseFloatOK(s string) (float64, bool) {
	s = cleanVal(s)
	if s == "" {
		return 0, false
	}
	m := reNum.FindString(s)
	if m == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(m, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func parseFloat(s string) float64 {
	v, _ := parseFloatOK(s)
	return v
}

func parseIntOK(s string) (int, bool) {
	v, ok := parseFloatOK(s)
	if !ok {
		return 0, false
	}
	return int(v), true
}

func parseInt64(s string) int64 {
	v, _ := parseFloatOK(s)
	return int64(v)
}

func parseTemp(s string) float64 {
	v, ok := parseFloatOK(s)
	if !ok {
		return 0
	}
	if v > 200 {
		return v / 1000.0
	}
	return v
}

func normalizeBand(b string, isNR bool) string {
	b = cleanVal(b)
	if b == "" {
		return ""
	}
	up := strings.ToUpper(b)
	if strings.HasPrefix(up, "N") || strings.HasPrefix(up, "B") {
		return up
	}
	if isNR {
		return "N" + up
	}
	return "B" + up
}

func mapCarrierName(name, plmn string) string {
	name = cleanVal(name)
	plmn = cleanVal(plmn)
	if name != "" {
		up := strings.ToUpper(name)
		if strings.Contains(up, "CMCC") || strings.Contains(up, "CHINA MOBILE") {
			return "中国移动"
		}
		if strings.Contains(up, "CTCC") || strings.Contains(up, "CHINA TELECOM") || strings.Contains(up, "CHN-CT") {
			return "中国电信"
		}
		if strings.Contains(up, "CUCC") || strings.Contains(up, "CHINA UNICOM") {
			return "中国联通"
		}
		return name
	}
	switch plmn {
	case "46000", "46002", "46004", "46007", "46008":
		return "中国移动"
	case "46001", "46006", "46009":
		return "中国联通"
	case "46003", "46005", "46011":
		return "中国电信"
	case "46015":
		return "中国广电"
	}
	if plmn != "" {
		return plmn
	}
	return "未知运营商"
}

func splitList(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	sep := ","
	if strings.Contains(s, ";") {
		sep = ";"
	} else if !strings.Contains(s, ",") && strings.Contains(s, " ") {
		return strings.Fields(s)
	}
	parts := strings.Split(s, sep)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

func idxStr(arr []string, i int) string {
	if i < 0 || i >= len(arr) {
		return ""
	}
	return arr[i]
}

func maxInts(vals ...int) int {
	m := 0
	for _, v := range vals {
		if v > m {
			m = v
		}
	}
	return m
}
