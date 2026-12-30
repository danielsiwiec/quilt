package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"kavita/internal/catalog"
)

// Seed the initial reading positions once, after comparing Quilt and Kavita
// timestamps. Subsequent catalog scans must never revive progress from Kavita,
// including for books explicitly reset or first opened after the switch.
func (s *Server) progressSeeded() (bool, error) {
	if !s.config.PrimaryProgress {
		return false, nil
	}
	if _, err := s.db.Exec("CREATE TABLE IF NOT EXISTS progress_cutover (id INTEGER PRIMARY KEY CHECK(id=1), created INTEGER NOT NULL)"); err != nil {
		return false, err
	}
	var created int64
	err := s.db.QueryRow("SELECT created FROM progress_cutover WHERE id=1").Scan(&created)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

func (s *Server) seedProgress(items []catalog.Item) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, b := range items {
		p := b.State.Progress
		if p == (catalog.Progress{}) {
			continue
		}
		body, err := json.Marshal(p)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(`INSERT INTO reading(id,progress) VALUES(?,?)
   ON CONFLICT(id) DO UPDATE SET progress=excluded.progress`, b.ID, string(body)); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("INSERT INTO progress_cutover VALUES(1,?)", time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}
