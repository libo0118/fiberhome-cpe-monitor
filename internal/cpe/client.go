package cpe

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	Band   string `json:"band"`
	ARFCN  string `json:"arfcn"`
	PCI    string `json:"pci"`
	RSRP   string `json:"rsrp"`
	SINR   string `json:"sinr"`
	RSRPNo float64 `json:"rsrp_num"`
	SINRNo float64 `json:"sinr_num"`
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

func (c *Client) FetchSnapshot() (*Snapshot, map[string]any, error) {
	if c.cachedModel == "" {
		_, _, _ = c.GetBasicDeviceInfo()
	}

	raw := make(map[string]any)

	// Group 1: Device + Temp + SIM + Traffic + LockBand
	g1, err := c.GetXMLNodes(map[string]string{
		"ModelName":          "DeviceInfo.ModelName",
		"SerialNumber":       "DeviceInfo.SerialNumber",
		"SoftwareVersion":    "DeviceInfo.SoftwareVersion",
		"HardwareVersion":    "DeviceInfo.HardwareVersion",
		"CPUUsage":           "DeviceInfo.ProcessStatus.CPUUsage",
		"MemoryTotal":        "DeviceInfo.MemoryStatus.Total",
		"MemoryFree":         "DeviceInfo.MemoryStatus.Free",
		"UpTime":             "DeviceInfo.UpTime",
		"Modem5GTemperature": "X_FH_MobileNetwork.Temperature.Modem5GTemperature",
		"Modem4GTemperature": "X_FH_MobileNetwork.Temperature.Modem4GTemperature",
		"SIMStatus":          "X_FH_MobileNetwork.SIM.1.SIMStatus",
		"CarrierName":        "X_FH_MobileNetwork.SIM.1.CarrierName",
		"NetworkMode":        "X_FH_MobileNetwork.SIM.1.NetworkMode",
		"RegisterStatus":     "X_FH_MobileNetwork.SIM.1.RegisterStatus",
		"SIMPLMN":            "X_FH_MobileNetwork.SIM.1.plmn",
		"TodayTotalTxBytes":  "X_FH_MobileNetwork.TrafficStats.TodayTotalTxBytes",
		"TodayTotalRxBytes":  "X_FH_MobileNetwork.TrafficStats.TodayTotalRxBytes",
		"TodayTotalBytes":    "X_FH_MobileNetwork.TrafficStats.TodayTotalBytes",
		"MonthTxBytes":       "X_FH_MobileNetwork.TrafficStats.MonthTxBytes",
		"MonthRxBytes":       "X_FH_MobileNetwork.TrafficStats.MonthRxBytes",
		"MonthTotalBytes":    "X_FH_MobileNetwork.TrafficStats.MonthTotalBytes",
		"SpeedRxBytes":       "X_FH_MobileNetwork.TrafficStats.SpeedRxBytes",
		"SpeedTxBytes":       "X_FH_MobileNetwork.TrafficStats.SpeedTxBytes",
		"LockBandEnable":     "X_FH_MobileNetwork.NetworkSettings.LockBandEnable",
		"NRLockBAND":         "X_FH_MobileNetwork.NetworkSettings.NRLockBAND",
		"LTELockBAND":        "X_FH_MobileNetwork.NetworkSettings.LTELockBAND",
	})
	if err != nil {
		return nil, nil, err
	}
	raw["device_sim_traffic"] = g1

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
		FetchedAt:       time.Now().Unix(),
		ModelName:       firstNonEmpty(g1["ModelName"], c.cachedModel, "LG6851F"),
		HardwareVersion: g1["HardwareVersion"],
		SoftwareVersion: g1["SoftwareVersion"],
		SerialNumber:    g1["SerialNumber"],
		MAC:             c.cachedMAC,
		UptimeSec:       parseInt64(g1["UpTime"]),
		CPUUsage:        parseFloat(g1["CPUUsage"]),
		Temp5G:          parseTemp(g1["Modem5GTemperature"]),
		Temp4G:          parseTemp(g1["Modem4GTemperature"]),
		SIMStatus:       g1["SIMStatus"],
		CarrierName:     mapCarrierName(firstNonEmpty(g1["CarrierName"], g2["SPN"]), firstNonEmpty(g2["PLMN"], g1["SIMPLMN"])),
		PLMN:            firstNonEmpty(g2["PLMN"], g1["SIMPLMN"]),
		WorkMode:        firstNonEmpty(g2["WorkMode"], g1["NetworkMode"]),
		RegisterStatus:  g1["RegisterStatus"],
		NetworkMode:     g1["NetworkMode"],
		TAC:             g2["TAC"],
		DLAMBR:          g2["DL_AMBR"],
		ULAMBR:          g2["UL_AMBR"],
		SignalLevel:     g2["Signal_Level"],
		LockBandEnable:  g1["LockBandEnable"],
		NRLockBand:      g1["NRLockBAND"],
		LTELockBand:     g1["LTELockBAND"],
		TodayRxBytes:    parseInt64(g1["TodayTotalRxBytes"]),
		TodayTxBytes:    parseInt64(g1["TodayTotalTxBytes"]),
		TodayTotalBytes: parseInt64(g1["TodayTotalBytes"]),
		MonthRxBytes:    parseInt64(g1["MonthRxBytes"]),
		MonthTxBytes:    parseInt64(g1["MonthTxBytes"]),
		MonthTotalBytes: parseInt64(g1["MonthTotalBytes"]),
		SpeedRxBytes:    parseInt64(g1["SpeedRxBytes"]),
		SpeedTxBytes:    parseInt64(g1["SpeedTxBytes"]),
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
