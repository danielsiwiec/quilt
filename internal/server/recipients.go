package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
)

// Address changes invalidate the opaque ID used by any outstanding preview.
// Suppress imported addresses only in Quilt. The source remains read-only.
func (s *Server) attachRecipients(ctx context.Context, cfg *mailSettings) error {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM hidden_recipients")
	if err != nil {
		return err
	}
	hidden := map[string]bool{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		hidden[id] = true
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	original := cfg.Devices
	cfg.Devices = nil
	own := map[string]bool{}
	rows, err = s.db.QueryContext(ctx, "SELECT name,platform,address FROM recipients ORDER BY name COLLATE NOCASE")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		d := mailTarget{local: true}
		if err = rows.Scan(&d.Name, &d.Platform, &d.Address); err != nil {
			return err
		}
		own[strings.ToLower(d.Address)] = true
		cfg.Devices = append(cfg.Devices, d)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	local := cfg.Devices
	cfg.Devices = nil
	for _, d := range original {
		if own[strings.ToLower(d.Address)] {
			continue
		}
		preview := d.preview()
		if hidden[preview.ID] {
			cfg.hidden = append(cfg.hidden, preview)
		} else {
			cfg.Devices = append(cfg.Devices, d)
		}
	}
	cfg.Devices = append(cfg.Devices, local...)
	return nil
}

func (s *Server) recipientVisibility(w http.ResponseWriter, r *http.Request) {
	var req struct{ Visible *bool }
	if !decode(w, r, &req) {
		return
	}
	if req.Visible == nil {
		result(w, ErrInvalid)
		return
	}
	if !s.sending.TryLock() {
		http.Error(w, "Wait for email delivery", 409)
		return
	}
	defer s.sending.Unlock()
	id := r.PathValue("id")
	ctx := r.Context()
	if *req.Visible {
		_, err := s.db.ExecContext(ctx, "DELETE FROM hidden_recipients WHERE id=?", id)
		result(w, err)
		return
	}
	cfg, err := s.mailSettings(ctx)
	if err != nil {
		http.Error(w, "Mail settings unavailable", 503)
		return
	}
	if !slices.ContainsFunc(cfg.Devices, func(d mailTarget) bool { return !d.local && d.preview().ID == id }) {
		result(w, ErrMissing)
		return
	}
	_, err = s.db.ExecContext(ctx, "INSERT OR IGNORE INTO hidden_recipients(id) VALUES(?)", id)
	result(w, err)
}

func (s *Server) editRecipient(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var d mailTarget
	if r.Method != http.MethodDelete {
		if !decode(w, r, &d) {
			return
		}
		d.Name, d.Address = strings.TrimSpace(d.Name), strings.TrimSpace(d.Address)
		if !validLabel(d.Name) || strings.Contains(d.Name, "@") || !slices.Contains([]string{"Kindle", "Kobo", "PocketBook", "Custom"}, d.Platform) {
			result(w, ErrInvalid)
			return
		}
	}
	if !s.sending.TryLock() {
		http.Error(w, "Wait for email delivery", 409)
		return
	}
	defer s.sending.Unlock()
	ctx := r.Context()
	if id != "" {
		var address string
		err := s.db.QueryRowContext(ctx, "SELECT address FROM recipients WHERE id=?", id).Scan(&address)
		if errors.Is(err, sql.ErrNoRows) {
			result(w, ErrMissing)
			return
		}
		if err != nil {
			result(w, err)
			return
		}
		if r.Method == http.MethodDelete {
			_, err = s.db.ExecContext(ctx, "DELETE FROM recipients WHERE id=?", id)
			result(w, err)
			return
		}
		if d.Address == "" {
			d.Address = address
		}
	}
	if len(d.Address) > 254 || !validAddress(d.Address) {
		result(w, ErrInvalid)
		return
	}
	d.local = true
	cfg, err := s.mailSettings(ctx)
	if err != nil {
		http.Error(w, "Mail settings unavailable", 503)
		return
	}
	for _, other := range cfg.Devices {
		if other.preview().ID != id && strings.EqualFold(d.Address, other.Address) {
			http.Error(w, "This address is already saved", 409)
			return
		}
	}
	next := d.preview()
	if id == "" {
		_, err = s.db.ExecContext(ctx, "INSERT INTO recipients(id,name,platform,address) VALUES(?,?,?,?)", next.ID, d.Name, d.Platform, d.Address)
	} else {
		_, err = s.db.ExecContext(ctx, "UPDATE recipients SET id=?,name=?,platform=?,address=? WHERE id=?", next.ID, d.Name, d.Platform, d.Address, id)
	}
	if err != nil {
		result(w, err)
		return
	}
	jsonResponse(w, next)
}
