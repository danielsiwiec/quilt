package server

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	mail "github.com/wneessen/go-mail"
	"kavita/internal/catalog"
)

type sendRequest struct {
	RequestID string   `json:"requestId"`
	DeviceID  string   `json:"deviceId"`
	ItemIDs   []string `json:"itemIds"`
}

type mailActivity struct {
	DeviceID string   `json:"deviceId"`
	ItemIDs  []string `json:"itemIds"`
	Status   string   `json:"status"`
	Created  int64    `json:"created"`
}

func (s *Server) emailDevices(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cfg, err := s.mailSettings(r.Context())
	list := make([]devicePreview, 0, len(cfg.Devices))
	for _, d := range cfg.Devices {
		list = append(list, d.preview())
	}
	history := []mailActivity{}
	rows, queryErr := s.db.QueryContext(r.Context(), `SELECT device,items,status,created FROM mail_history ORDER BY created DESC,rowid DESC LIMIT 5`)
	if queryErr == nil {
		defer rows.Close()
		for rows.Next() {
			var h mailActivity
			var items []byte
			if rows.Scan(&h.DeviceID, &items, &h.Status, &h.Created) == nil && json.Unmarshal(items, &h.ItemIDs) == nil {
				history = append(history, h)
			}
		}
	}
	jsonResponse(w, map[string]any{"configured": err == nil, "devices": list, "hidden": cfg.hidden, "sizeLimit": cfg.SizeLimit, "history": history})
}

func sendResult(w http.ResponseWriter, status string) {
	code := http.StatusUnprocessableEntity
	switch status {
	case "accepted":
		code = 200
	case "invalid":
		code = 400
	case "unavailable":
		code = 503
	case "busy", "changed", "recent", "sending":
		code = 409
	case "failed", "unknown", "connection":
		code = 502
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	jsonResponse(w, map[string]string{"status": status})
}

func (s *Server) sendToDevice(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var req sendRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if typ != "application/json" || dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF ||
		len(req.ItemIDs) < 1 || len(req.ItemIDs) > 100 || len(req.RequestID) != 32 || len(req.DeviceID) != 32 {
		sendResult(w, "invalid")
		return
	}
	if _, err := hex.DecodeString(req.RequestID); err != nil {
		sendResult(w, "invalid")
		return
	}

	// Only one email may be in flight on this single-reader server. Remember
	// each confirmed operation across reloads. Never retry SMTP on its own.
	if !s.sending.TryLock() {
		sendResult(w, "busy")
		return
	}
	defer s.sending.Unlock()
	ids := slices.Clone(req.ItemIDs)
	slices.Sort(ids)
	if slices.Contains(ids, "") || len(slices.Compact(ids)) != len(req.ItemIDs) {
		sendResult(w, "invalid")
		return
	}
	raw, _ := json.Marshal(ids)
	var status, device, items string
	err := s.db.QueryRow(`SELECT status,device,items FROM mail_history WHERE id=?`, req.RequestID).Scan(&status, &device, &items)
	if err == nil {
		if device != req.DeviceID || items != string(raw) {
			status = "invalid"
		}
		sendResult(w, status)
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		sendResult(w, "unavailable")
		return
	}
	cfg, err := s.mailSettings(r.Context())
	if err != nil {
		sendResult(w, "unavailable")
		return
	}
	idx := slices.IndexFunc(cfg.Devices, func(d mailTarget) bool { return d.preview().ID == req.DeviceID })
	if idx < 0 {
		sendResult(w, "changed")
		return
	}
	target := cfg.Devices[idx]
	var recent bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM mail_history WHERE device=? AND items=?
        AND status IN ('accepted','unknown') AND created>unixepoch()-60)`, req.DeviceID, string(raw)).Scan(&recent); err != nil {
		sendResult(w, "unavailable")
		return
	}
	if recent {
		sendResult(w, "recent")
		return
	}

	files := make([]catalog.Item, 0, len(ids))
	for _, id := range req.ItemIDs {
		b, ok := s.get(id)
		if !ok || b.File == "" {
			sendResult(w, "changed")
			return
		}
		files = append(files, b)
	}
	msg, closeFiles, status := cfg.message(target, files, req.RequestID)
	defer closeFiles()
	if status != "" {
		sendResult(w, status)
		return
	}
	if _, err = s.db.Exec(`INSERT INTO mail_history(id,device,items,status,created) VALUES(?,?,?,'sending',unixepoch())`,
		req.RequestID, req.DeviceID, string(raw)); err != nil {
		sendResult(w, "unavailable")
		return
	}
	// A locked phone or dismissed sheet should not interrupt a confirmed send.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 75*time.Second)
	defer cancel()
	status = cfg.deliver(ctx, msg)
	if _, err = s.db.Exec("UPDATE mail_history SET status=? WHERE id=?", status, req.RequestID); err != nil {
		sendResult(w, "unknown")
		return
	}
	sendResult(w, status)
}

// Attach the original files directly on the server. The client supplies only
// opaque IDs, never an address, a file path, a subject or arbitrary content.
func (cfg mailSettings) message(target mailTarget, books []catalog.Item, id string) (*mail.Msg, func(), string) {
	var open []*os.File
	closeFiles := func() {
		for _, f := range open {
			f.Close()
		}
	}
	msg := mail.NewMsg(mail.WithNoDefaultUserAgent())
	if msg.FromFormat(cfg.SenderName, cfg.From) != nil || msg.To(target.Address) != nil {
		return nil, closeFiles, "unavailable"
	}
	_, domain, _ := strings.Cut(cfg.From, "@")
	msg.SetMessageIDWithValue(id + "@" + domain)
	msg.SetDate()
	msg.Subject("Books from Quilt")
	msg.SetBodyString(mail.TypeTextPlain, "Your selections from Quilt are attached.")
	var size int64
	for _, b := range books {
		mimeType := mediaTypes[b.Format]
		if mimeType == "" || (target.Platform == "Kindle" && b.Format != "epub" && b.Format != "pdf") {
			return nil, closeFiles, "unsupported"
		}
		name := filepath.Base(b.File)
		info, err := os.Lstat(b.File)
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() != b.Bytes ||
			info.ModTime().Unix() != b.Modified || strings.ContainsAny(name, "\r\n") || !strings.EqualFold(filepath.Ext(name), "."+b.Format) {
			return nil, closeFiles, "changed"
		}
		if info.Size() >= cfg.SizeLimit-size {
			return nil, closeFiles, "too_large"
		}
		size += info.Size()
		file, err := os.Open(b.File)
		if err != nil {
			return nil, closeFiles, "changed"
		}
		open = append(open, file)
		current, err := file.Stat()
		if err != nil || !os.SameFile(info, current) || current.Size() != info.Size() {
			return nil, closeFiles, "changed"
		}
		msg.AttachReadSeeker(name, io.NewSectionReader(file, 0, info.Size()), mail.WithFileContentType(mail.ContentType(mimeType)))
	}
	return msg, closeFiles, ""
}

func (cfg mailSettings) deliver(ctx context.Context, msg *mail.Msg) string {
	options := []mail.Option{mail.WithPort(cfg.Port), mail.WithTimeout(60 * time.Second)}
	switch {
	case !cfg.TLS:
		options = append(options, mail.WithTLSPolicy(mail.NoTLS))
	case cfg.Port == 465:
		options = append(options, mail.WithSSL())
	default:
		options = append(options, mail.WithTLSPolicy(mail.TLSMandatory))
	}
	if cfg.Username != "" {
		options = append(options, mail.WithUsername(cfg.Username), mail.WithPassword(cfg.Password),
			mail.WithOpportunisticSMTPAuth(mail.SMTPAuthPlain, mail.SMTPAuthLogin))
	}
	client, err := mail.NewClient(cfg.Host, options...)
	if err != nil {
		return "unavailable"
	}
	if err = client.DialWithContext(ctx); err != nil {
		return "connection"
	}
	defer client.Close()
	// A failed QUIT / RSET after DATA was accepted must not lead to a retry.
	if err = client.Send(msg); err != nil {
		var problem *mail.SendError
		if errors.As(err, &problem) {
			if problem.Reason == mail.ErrSMTPReset {
				return "accepted"
			}
			if problem.Reason == mail.ErrSMTPDataClose && problem.ErrorCode() == 0 {
				return "unknown"
			}
		}
		return "failed"
	}
	return "accepted"
}
