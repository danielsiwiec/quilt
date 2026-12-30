package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/mail"
	"os"
	"strconv"
	"strings"

	"kavita/internal/catalog"
)

type mailSettings struct {
	Host, Username, Password, From, SenderName string
	Port                                       int
	TLS                                        bool
	SizeLimit                                  int64
	Devices                                    []mailTarget
	hidden                                     []devicePreview
}

type mailTarget struct {
	Name, Platform, Address string
	local                   bool
}

// Only this projection crosses the HTTP boundary. Including the address in
// the opaque ID prevents a stale preview sending to a newly edited address.
type devicePreview struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Platform    string `json:"platform"`
	AddressHint string `json:"addressHint"`
	Editable    bool   `json:"editable,omitempty"`
}

func (d mailTarget) preview() devicePreview {
	sum := sha256.Sum256([]byte(d.Name + "\x00" + d.Platform + "\x00" + d.Address))
	local, domain, _ := strings.Cut(d.Address, "@")
	prefix := ""
	if r := []rune(local); len(r) > 1 {
		prefix = string(r[:1])
	}
	return devicePreview{hex.EncodeToString(sum[:16]), d.Name, d.Platform, prefix + "•••@" + domain, d.local}
}

func validAddress(addr string) bool {
	a, err := mail.ParseAddress(addr)
	return err == nil && a.Address == addr && strings.Count(addr, "@") == 1 && !strings.ContainsAny(addr, "\r\n")
}

var errMailConfig = errors.New("email configuration unavailable")

func (s *Server) mailSettings(ctx context.Context) (mailSettings, error) {
	var cfg mailSettings
	switch s.config.MailConfig {
	case "", "off":
		return cfg, errMailConfig
	default:
		data, err := os.ReadFile(s.config.MailConfig)
		if err != nil || json.Unmarshal(data, &cfg) != nil {
			return mailSettings{}, errMailConfig
		}
	}
	return s.normalizeMail(ctx, cfg)
}
func (s *Server) normalizeMail(ctx context.Context, cfg mailSettings) (mailSettings, error) {
	if cfg.SizeLimit == 0 {
		cfg.SizeLimit = 25 << 20
	}
	if cfg.Host == "" || cfg.Port < 1 || cfg.Port > 65535 || cfg.SizeLimit < 1 || !validAddress(cfg.From) ||
		strings.ContainsAny(cfg.SenderName, "\r\n") || (cfg.Username == "") != (cfg.Password == "") ||
		(!cfg.TLS && cfg.Username != "") {
		return mailSettings{}, errMailConfig
	}
	targets := cfg.Devices[:0]
	seen := map[string]bool{}
	for _, d := range cfg.Devices {
		if !validAddress(d.Address) || seen[d.Address] {
			continue
		}
		seen[d.Address] = true
		switch strings.ToLower(d.Platform) {
		case "kindle":
			d.Platform = "Kindle"
		case "pocketbook":
			d.Platform = "PocketBook"
		case "kobo":
			d.Platform = "Kobo"
		default:
			d.Platform = "Custom"
		}
		if d.Name == "" || strings.Contains(d.Name, "@") {
			d.Name = d.Platform
		}
		targets = append(targets, d)
	}
	cfg.Devices = targets
	if err := s.attachRecipients(ctx, &cfg); err != nil {
		return mailSettings{}, errMailConfig
	}
	return cfg, nil
}

func (cfg *mailSettings) readLegacy(ctx context.Context, source catalog.Config) error {
	db, err := catalog.OpenLegacy(source.Legacy)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT "Key",coalesce(Value,'') FROM ServerSetting WHERE "Key" BETWEEN 28 AND 35`)
	if err != nil {
		return err
	}
	defer rows.Close()
	values := map[int]string{}
	for rows.Next() {
		var k int
		var v string
		if err := rows.Scan(&k, &v); err != nil {
			return err
		}
		values[k] = v
	}
	if err := rows.Err(); err != nil {
		return err
	}
	cfg.From, cfg.SenderName, cfg.Username, cfg.Password, cfg.Host = values[28], values[29], values[30], values[31], values[32]
	if cfg.Port, err = strconv.Atoi(values[33]); err != nil {
		return err
	}
	if cfg.TLS, err = strconv.ParseBool(values[34]); err != nil {
		return err
	}
	if cfg.SizeLimit, err = strconv.ParseInt(values[35], 10, 64); err != nil || cfg.SizeLimit <= 0 {
		return errMailConfig
	}
	user := source.UserID
	if user == 0 {
		user = 1
	}
	rows, err = tx.QueryContext(ctx, `SELECT coalesce(Name,''),coalesce(EmailAddress,''),Platform
        FROM Device WHERE AppUserId=? AND EmailAddress IS NOT NULL ORDER BY LastUsedUtc DESC,Id`, user)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var d mailTarget
		var platform int
		if err := rows.Scan(&d.Name, &d.Address, &platform); err != nil {
			return err
		}
		d.Platform = map[int]string{0: "Custom", 1: "PocketBook", 2: "Kindle", 3: "Kobo"}[platform]
		cfg.Devices = append(cfg.Devices, d)
	}
	return rows.Err()
}
