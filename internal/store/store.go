package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type SMSRecord struct {
	ID          int64  `json:"id"`
	Fingerprint string `json:"fingerprint"`
	CPEID       string `json:"cpe_id"`
	Phone       string `json:"phone"`
	Sender      string `json:"sender"`
	OTPCode     string `json:"otp_code"`
	Content     string `json:"content"`
	SMSTime     string `json:"sms_time"`
	ReceivedAt  int64  `json:"received_at"`
	IsSent      bool   `json:"is_sent"`
	Pushed      int    `json:"pushed"` // 0=pending, 1=pushed, 2=archived_baseline, -1=failed
	PushTitle   string `json:"push_title"`
	PushError   string `json:"push_error"`
}

type RFSample struct {
	TS       int64   `json:"ts"`
	WorkMode string  `json:"work_mode"`
	Band     string  `json:"band"`
	PCI      string  `json:"pci"`
	RSRP     float64 `json:"rsrp"`
	SINR     float64 `json:"sinr"`
	RSRQ     float64 `json:"rsrq"`
	CQI      int     `json:"cqi"`
	Temp5G   float64 `json:"temp_5g"`
	PublicIP string  `json:"public_ip"`
}

type SMSStats struct {
	Total       int `json:"total"`
	OTPCount    int `json:"otp_count"`
	NoticeCount int `json:"notice_count"`
	SentCount   int `json:"sent_count"`
	TodayOTP    int `json:"today_otp"`
}

type Store struct {
	db *sql.DB
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, fmt.Errorf("mkdir db dir: %w", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`
		PRAGMA journal_mode = WAL;
		PRAGMA synchronous = NORMAL;
		PRAGMA busy_timeout = 5000;
		CREATE TABLE IF NOT EXISTS sms_messages (
			id          INTEGER PRIMARY KEY AUTOINCREMENT,
			fingerprint TEXT UNIQUE NOT NULL,
			cpe_id      TEXT NOT NULL DEFAULT '',
			phone       TEXT NOT NULL DEFAULT '',
			sender      TEXT NOT NULL DEFAULT '',
			otp_code    TEXT NOT NULL DEFAULT '',
			content     TEXT NOT NULL DEFAULT '',
			sms_time    TEXT NOT NULL DEFAULT '',
			received_at INTEGER NOT NULL DEFAULT 0,
			is_sent     INTEGER NOT NULL DEFAULT 0,
			pushed      INTEGER NOT NULL DEFAULT 0,
			push_title  TEXT NOT NULL DEFAULT '',
			push_error  TEXT NOT NULL DEFAULT ''
		);
		CREATE INDEX IF NOT EXISTS idx_sms_time ON sms_messages(sms_time DESC, id DESC);
		CREATE TABLE IF NOT EXISTS rf_samples (
			ts        INTEGER PRIMARY KEY,
			work_mode TEXT NOT NULL DEFAULT '',
			band      TEXT NOT NULL DEFAULT '',
			pci       TEXT NOT NULL DEFAULT '',
			rsrp      REAL NOT NULL DEFAULT 0,
			sinr      REAL NOT NULL DEFAULT 0,
			rsrq      REAL NOT NULL DEFAULT 0,
			cqi       INTEGER NOT NULL DEFAULT 0,
			temp_5g   REAL NOT NULL DEFAULT 0,
			public_ip TEXT NOT NULL DEFAULT ''
		);
		CREATE TABLE IF NOT EXISTS kv_meta (
			k TEXT PRIMARY KEY,
			v TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS sim_profiles (
			iccid               TEXT PRIMARY KEY,
			profile_id          TEXT UNIQUE NOT NULL,
			alias               TEXT NOT NULL DEFAULT '',
			phone_number        TEXT NOT NULL DEFAULT '',
			carrier_name        TEXT NOT NULL DEFAULT '',
			plmn                TEXT NOT NULL DEFAULT '',
			monthly_quota_bytes INTEGER NOT NULL DEFAULT 0,
			reserve_bytes       INTEGER NOT NULL DEFAULT 1073741824,
			month_start_day     INTEGER NOT NULL DEFAULT 1,
			cycle_key           TEXT NOT NULL DEFAULT '',
			used_bytes          INTEGER NOT NULL DEFAULT 0,
			last_cpe_month_tot  INTEGER NOT NULL DEFAULT -1,
			calibrated_at       INTEGER NOT NULL DEFAULT 0,
			calibrated_note     TEXT NOT NULL DEFAULT '',
			dismissed_sms_id    INTEGER NOT NULL DEFAULT 0,
			last_seen_at        INTEGER NOT NULL DEFAULT 0,
			created_at          INTEGER NOT NULL DEFAULT 0
		);
	`); err != nil {
		db.Close()
		return nil, fmt.Errorf("init schema: %w", err)
	}
	if err := ensureSIMProfileColumns(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate sim_profiles: %w", err)
	}
	_ = os.Chmod(path, 0o600)
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) GetMeta(k string) string {
	var v string
	_ = s.db.QueryRow(`SELECT v FROM kv_meta WHERE k = ?`, k).Scan(&v)
	return v
}

func (s *Store) SetMeta(k, v string) error {
	_, err := s.db.Exec(`INSERT INTO kv_meta(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v = excluded.v`, k, v)
	return err
}

func (s *Store) DeleteMeta(k string) error {
	_, err := s.db.Exec(`DELETE FROM kv_meta WHERE k = ?`, k)
	return err
}

// InsertSMSIfNew inserts a new SMS record and returns (inserted=true, rowID).
func (s *Store) InsertSMSIfNew(rec SMSRecord) (bool, int64, error) {
	isSent := 0
	if rec.IsSent {
		isSent = 1
	}
	if rec.ReceivedAt == 0 {
		rec.ReceivedAt = time.Now().Unix()
	}
	res, err := s.db.Exec(`
		INSERT OR IGNORE INTO sms_messages
		(fingerprint, cpe_id, phone, sender, otp_code, content, sms_time, received_at, is_sent, pushed, push_title, push_error)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.Fingerprint, rec.CPEID, rec.Phone, rec.Sender, rec.OTPCode, rec.Content,
		rec.SMSTime, rec.ReceivedAt, isSent, rec.Pushed, rec.PushTitle, rec.PushError,
	)
	if err != nil {
		return false, 0, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return false, 0, nil
	}
	id, _ := res.LastInsertId()
	return true, id, nil
}

func (s *Store) UpdateSMSPushStatus(fingerprint string, pushed int, pushTitle, pushErr string) error {
	_, err := s.db.Exec(`
		UPDATE sms_messages SET pushed = ?, push_title = ?, push_error = ?
		WHERE fingerprint = ?`,
		pushed, pushTitle, pushErr, fingerprint,
	)
	return err
}

func (s *Store) ListSMSPage(filter, q string, page, pageSize int) ([]SMSRecord, int, error) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 10
	}
	var conds []string
	var args []any
	switch filter {
	case "sent":
		conds = append(conds, "is_sent = 1")
	case "otp":
		conds = append(conds, "is_sent = 0", "otp_code != ''")
	case "notice":
		conds = append(conds, "is_sent = 0", "otp_code = ''")
	default:
		conds = append(conds, "is_sent = 0")
	}
	q = strings.TrimSpace(q)
	if q != "" {
		like := "%" + q + "%"
		conds = append(conds, "(sender LIKE ? OR phone LIKE ? OR content LIKE ? OR otp_code LIKE ?)")
		args = append(args, like, like, like, like)
	}
	where := strings.Join(conds, " AND ")

	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sms_messages WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * pageSize
	qArgs := append(append([]any{}, args...), pageSize, offset)
	query := `SELECT id, fingerprint, cpe_id, phone, sender, otp_code, content, sms_time, received_at, is_sent, pushed, push_title, push_error
	          FROM sms_messages WHERE ` + where + ` ORDER BY sms_time DESC, id DESC LIMIT ? OFFSET ?`
	rows, err := s.db.Query(query, qArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]SMSRecord, 0, pageSize)
	for rows.Next() {
		var r SMSRecord
		var isSent int
		if err := rows.Scan(&r.ID, &r.Fingerprint, &r.CPEID, &r.Phone, &r.Sender, &r.OTPCode, &r.Content, &r.SMSTime, &r.ReceivedAt, &isSent, &r.Pushed, &r.PushTitle, &r.PushError); err != nil {
			return nil, 0, err
		}
		r.IsSent = isSent == 1
		out = append(out, r)
	}
	return out, total, nil
}

func (s *Store) ReextractAllSMS(fn func(content, phone string) (sender, otp, title string)) error {
	rows, err := s.db.Query(`SELECT id, phone, content FROM sms_messages WHERE is_sent = 0`)
	if err != nil {
		return err
	}
	type item struct {
		id      int64
		phone   string
		content string
	}
	var all []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.phone, &it.content); err != nil {
			rows.Close()
			return err
		}
		all = append(all, it)
	}
	rows.Close()

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`UPDATE sms_messages SET sender = ?, otp_code = ?, push_title = ? WHERE id = ?`)
	if err != nil {
		tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, it := range all {
		sender, otp, title := fn(it.content, it.phone)
		if _, err := stmt.Exec(sender, otp, title, it.id); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) LatestOTP() (*SMSRecord, error) {
	var r SMSRecord
	var isSent int
	err := s.db.QueryRow(`
		SELECT id, fingerprint, cpe_id, phone, sender, otp_code, content, sms_time, received_at, is_sent, pushed, push_title, push_error
		FROM sms_messages WHERE is_sent = 0 AND otp_code != ''
		ORDER BY sms_time DESC, id DESC LIMIT 1`).
		Scan(&r.ID, &r.Fingerprint, &r.CPEID, &r.Phone, &r.Sender, &r.OTPCode, &r.Content, &r.SMSTime, &r.ReceivedAt, &isSent, &r.Pushed, &r.PushTitle, &r.PushError)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.IsSent = isSent == 1
	return &r, nil
}

func (s *Store) SMSStats() SMSStats {
	var st SMSStats
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM sms_messages WHERE is_sent = 0`).Scan(&st.Total)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM sms_messages WHERE is_sent = 0 AND otp_code != ''`).Scan(&st.OTPCount)
	st.NoticeCount = st.Total - st.OTPCount
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM sms_messages WHERE is_sent = 1`).Scan(&st.SentCount)
	now := time.Now()
	todayDash := now.Format("2006-01-02") + "%"
	todaySlash := now.Format("2006/01/02") + "%"
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM sms_messages WHERE is_sent = 0 AND otp_code != '' AND (sms_time LIKE ? OR sms_time LIKE ? OR (sms_time = '' AND received_at >= ?))`,
		todayDash, todaySlash, todayStart).Scan(&st.TodayOTP)
	return st
}

func (s *Store) InsertRFSample(sample RFSample) error {
	if sample.TS == 0 {
		sample.TS = time.Now().Unix()
	}
	_, err := s.db.Exec(`
		INSERT OR REPLACE INTO rf_samples (ts, work_mode, band, pci, rsrp, sinr, rsrq, cqi, temp_5g, public_ip)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sample.TS, sample.WorkMode, sample.Band, sample.PCI, sample.RSRP, sample.SINR, sample.RSRQ, sample.CQI, sample.Temp5G, sample.PublicIP,
	)
	return err
}

func (s *Store) PruneRFSamples(keepDays int) {
	if keepDays <= 0 {
		keepDays = 7
	}
	cutoff := time.Now().Add(-time.Duration(keepDays) * 24 * time.Hour).Unix()
	_, _ = s.db.Exec(`DELETE FROM rf_samples WHERE ts < ?`, cutoff)
}

func (s *Store) ListRFSamples(sinceUnix int64, maxPoints int) ([]RFSample, error) {
	rows, err := s.db.Query(`
		SELECT ts, work_mode, band, pci, rsrp, sinr, rsrq, cqi, temp_5g, public_ip
		FROM rf_samples WHERE ts >= ? ORDER BY ts ASC`, sinceUnix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	all := make([]RFSample, 0, 128)
	for rows.Next() {
		var r RFSample
		if err := rows.Scan(&r.TS, &r.WorkMode, &r.Band, &r.PCI, &r.RSRP, &r.SINR, &r.RSRQ, &r.CQI, &r.Temp5G, &r.PublicIP); err != nil {
			return nil, err
		}
		all = append(all, r)
	}
	if maxPoints > 0 && len(all) > maxPoints {
		step := float64(len(all)-1) / float64(maxPoints-1)
		ds := make([]RFSample, 0, maxPoints)
		for i := 0; i < maxPoints; i++ {
			idx := int(float64(i) * step)
			if idx >= len(all) {
				idx = len(all) - 1
			}
			ds = append(ds, all[idx])
		}
		return ds, nil
	}
	return all, nil
}
