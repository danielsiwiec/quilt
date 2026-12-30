package devices

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"time"

	"kavita/internal/catalog"
)

// ImportReaders explicitly transfers only this user's existing OPDS and
// KOReader credentials. Do not copy the image-only key, Kobo Sync or other
// user keys. A durable receipt is independent of the revocable links.
func ImportReaders(db *sql.DB, cfg catalog.Config) error {
	if err := initDevices(db); err != nil {
		return err
	}
	user := cfg.UserID
	if user == 0 {
		user = 1
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("CREATE TABLE IF NOT EXISTS imported_readers (user_id INTEGER PRIMARY KEY, imported INTEGER NOT NULL)"); err != nil {
		return err
	}
	var done bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM imported_readers WHERE user_id=?)", user).Scan(&done); err != nil || done {
		return err
	}
	source, err := catalog.OpenLegacy(cfg.Legacy)
	if err != nil {
		return err
	}
	defer source.Close()
	rows, err := source.Query(`SELECT Key, lower(Name) FROM AppUserAuthKey
  WHERE AppUserId=? AND ((Provider=1 AND lower(Name)='opds') OR (Provider=0 AND lower(Name)='koreader'))
   AND ExpiresAtUtc IS NULL`, user)
	if err != nil {
		return err
	}
	defer rows.Close()
	now := time.Now().Unix()
	count := 0
	for rows.Next() {
		var token, name string
		if err = rows.Scan(&token, &name); err != nil {
			return err
		}
		if !keyFormat.MatchString(token) {
			return errors.New("unsupported Kavita reader key format")
		}
		label := "Kavita OPDS"
		if name == "koreader" {
			label = "Kavita KOReader"
		}
		sum := sha256.Sum256([]byte(token))
		if _, err = tx.Exec(`INSERT INTO device_links(id,name,digest,created) VALUES(?,?,?,?)
   ON CONFLICT(digest) DO NOTHING`, "kavita-"+rand.Text(), label, sum[:], now); err != nil {
			return err
		}
		count++
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if count == 0 {
		return errors.New("no eligible non-expiring Kavita reader keys found")
	}
	if _, err = tx.Exec("INSERT INTO imported_readers VALUES(?,?)", user, now); err != nil {
		return err
	}
	return tx.Commit()
}
