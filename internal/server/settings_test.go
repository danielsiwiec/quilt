package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kavita/internal/catalog"
	"kavita/internal/hardcover"
)

func TestExistingPersonalKeyAfterRename(t *testing.T) {
	s, h := fixture(t, Config{Data: t.TempDir()})
	const suffix = "exampleLegacyKeyForTests"
	const secret = "dog_" + suffix
	digest := sha256.Sum256([]byte(secret))
	if _, err := s.db.Exec("INSERT INTO api_keys(id,name,digest,download,progress,created) VALUES('prior','My app',?,0,0,1)", digest[:]); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/library"
	request(t, h, "GET", path, "", 200, "Authorization", "Bearer "+secret)
	request(t, h, "GET", path, "", 401, "Authorization", "Bearer quilt_"+suffix)
	request(t, h, "GET", "/api/v1/items/test/file", "", 403, "Authorization", "Bearer "+secret)
	request(t, h, "DELETE", "/api/settings/keys/prior", "", 204)
	denied := request(t, h, "GET", path, "", 401, "Authorization", "Bearer "+secret)
	if denied.Header().Get("WWW-Authenticate") != `Bearer realm="Quilt"` {
		t.Fatal("unexpected API authentication realm")
	}
}

func TestKeyScopesRevocationAndPrivateResponses(t *testing.T) {
	s, h := fixture(t, Config{Data: t.TempDir()})
	const path = "/api/settings/keys"
	request(t, h, "POST", path, `{"name":" x\n y"}`, 400)
	request(t, h, "POST", path, `{"name":" " }`, 400)
	request(t, h, "POST", path, `{"name":"unexpected"}`, 403, "Sec-Fetch-Site", "cross-site")
	request(t, h, "GET", "/api/v1/library", "", 401)
	request(t, h, "GET", "/api/v1/library", "", 401, "Authorization", "Bearer dog_invalid")
	type Created struct {
		Key   appKey
		Token string
	}
	create := func(body string) Created {
		r := request(t, h, "POST", path, body, 200)
		var c Created
		if json.Unmarshal(r.Body.Bytes(), &c) != nil || !strings.HasPrefix(c.Token, "quilt_") || len(c.Token) < 26 || c.Key.ID == "" || !strings.Contains(r.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("missing one-time access key or cache protection")
		}
		var hash []byte
		if err := s.db.QueryRow("SELECT digest FROM api_keys WHERE id=?", c.Key.ID).Scan(&hash); err != nil || len(hash) != 32 || bytes.Contains(hash, []byte(c.Token)) {
			t.Fatal("expected only the token digest")
		}
		return c
	}
	read := create(`{"name":"  Android tracker  "}`)
	file := create(`{"name":"Downloads only","download":true}`)
	write := create(`{"name":"Update position","progress":true}`)
	req := func(key Created, method, path, body string, status int) string {
		r := request(t, h, method, "/api/v1"+path, body, status, "Authorization", "Bearer "+key.Token)
		if r.Header().Get("Vary") != "Authorization" || !strings.Contains(r.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("private responses must vary by app")
		}
		return r.Body.String()
	}
	rows := req(read, "GET", "/library", "", 200)
	for _, hidden := range []string{"notes", "An imported note", s.config.Data, "test.pdf", "private", read.Token} {
		if strings.Contains(rows, hidden) {
			t.Fatal("private data in the API library")
		}
	}
	if !strings.Contains(rows, "A real book") {
		t.Fatal("missing catalog")
	}
	req(read, "GET", "/items/test", "", 200)
	req(read, "GET", "/items/unknown", "", 404)
	req(read, "GET", "/items/test/file", "", 403)
	if req(file, "GET", "/items/test/file", "", 200) != "0123456789" {
		t.Fatal("download mismatch")
	}
	const p = "/items/test/progress"
	const position = `{"page":50,"fraction":0.25}`
	req(read, "PUT", p, position, 403)
	req(file, "PUT", p, position, 403)
	req(write, "GET", "/items/test/file", "", 403)
	for _, bad := range []string{`{}`, `{"page":1}`, `{"page":0,"fraction":0.5}`, `{"page":201,"fraction":0.5}`, `{"page":1,"fraction":2}`} {
		req(write, "PUT", p, bad, 400)
	}
	req(write, "PUT", p, position, 204)
	req(write, "PUT", p, `{"page":2,"fraction":0.01,"updated":10}`, 409)
	if !strings.Contains(req(read, "GET", p, "", 200), `"fraction":0.25`) || s.Items()[0].State.Progress.Page != 50 {
		t.Fatal("shared position missing")
	}
	req(write, "GET", "/settings/keys", "", 404)
	var apps []appKey
	list := request(t, h, "GET", path, "", 200)
	if json.Unmarshal(list.Body.Bytes(), &apps) != nil || len(apps) != 3 || apps[2].Name != "Android tracker" || apps[2].LastUsed == 0 || strings.Contains(list.Body.String(), "quilt_") || strings.Contains(list.Body.String(), "digest") {
		t.Fatal("invalid list of apps")
	}
	request(t, h, "DELETE", path+"/"+read.Key.ID, "", 204)
	req(read, "GET", "/library", "", 401)
	req(write, "GET", "/library", "", 200)
}

func TestPersonalRecipientsAndVisibility(t *testing.T) {
	s, h, cfg, send := mailFixture(t, 1)
	const path = "/api/settings/recipients"
	before, err := os.ReadFile(s.config.MailConfig)
	if err != nil {
		t.Fatal(err)
	}
	type devices struct{ Devices, Hidden []devicePreview }
	list := func() devices {
		var d devices
		r := request(t, h, "GET", "/api/email/devices", "", 200)
		if strings.Contains(r.Body.String(), "personal@") || strings.Contains(r.Body.String(), "localreader@") || json.Unmarshal(r.Body.Bytes(), &d) != nil {
			t.Fatal("full address in device picker or invalid response")
		}
		return d
	}
	old := list().Devices[0]
	if old.Editable || old.ID != cfg.Devices[0].preview().ID {
		t.Fatal("imported recipient must remain read-only")
	}
	request(t, h, "DELETE", path+"/"+old.ID, "", 404)
	request(t, h, "PUT", path+"/"+old.ID+"/visibility", `{"visible":false}`, 204)
	if d := list(); len(d.Devices) != 0 || len(d.Hidden) != 1 || d.Hidden[0].ID != old.ID {
		t.Fatal("failed to hide recipient")
	}
	stale := func(id string) {
		send.DeviceID = id
		data, _ := json.Marshal(send)
		r := request(t, h, "POST", "/api/email/send", string(data), 409)
		if !strings.Contains(r.Body.String(), "changed") {
			t.Fatal("expected a stale preview")
		}
	}
	stale(old.ID)
	request(t, h, "PUT", path+"/"+old.ID+"/visibility", `{"visible":true}`, 204)
	if len(list().Devices) != 1 {
		t.Fatal("failed to restore")
	}
	request(t, h, "POST", path, `{"name":"Other","platform":"Kindle","address":"PERSONAL@example.com"}`, 409)
	for _, bad := range []string{`{"name":"A","platform":"Custom","address":"invalid"}`, `{"name":"a@b","platform":"Kobo","address":"a@example.com"}`, `{"name":"A","platform":"Invalid","address":"a@example.com"}`} {
		request(t, h, "POST", path, bad, 400)
	}
	request(t, h, "POST", path, `{"name":"Private","platform":"Kobo","address":"localreader@example.com"}`, 200)
	d := list()
	if len(d.Devices) != 2 || !d.Devices[1].Editable {
		t.Fatal("missing local recipient")
	}
	saved := d.Devices[1]
	request(t, h, "PUT", path+"/"+saved.ID+"/visibility", `{"visible":false}`, 404)
	request(t, h, "PUT", path+"/"+saved.ID, `{"name":"Pocket","platform":"PocketBook","address":""}`, 200)
	changed := list().Devices[1]
	if changed.ID == saved.ID || changed.AddressHint != saved.AddressHint || changed.Name != "Pocket" {
		t.Fatal("edit did not preserve the address or expire the preview")
	}
	stale(saved.ID)
	request(t, h, "DELETE", path+"/"+changed.ID, "", 204)
	stale(changed.ID)
	if len(list().Devices) != 1 {
		t.Fatal("recipient was not deleted")
	}
	after, err := os.ReadFile(s.config.MailConfig)
	if err != nil || !bytes.Equal(after, before) {
		t.Fatal("source settings changed")
	}
}

func TestImportGoodreadsOnlyUnstartedBooks(t *testing.T) {
	s, h := fixture(t, Config{Data: t.TempDir()})
	items := []catalog.Item{
		{ID: "a", Kind: "book", Pages: 15, Genres: []string{"Fiction"}},
		{ID: "b", Kind: "book", Pages: 22},
		{ID: "c", Kind: "book"},
		{ID: "d", Kind: "book", State: catalog.State{Progress: catalog.Progress{Page: 5, Fraction: .25, Updated: 33}}},
		{ID: "e", Kind: "comic"},
	}
	if err := s.publish(catalog.Library{Items: items}); err != nil {
		t.Fatal(err)
	}
	const path = "/api/settings/goodreads/import"
	for _, bad := range []string{
		`{"changes":[]}`,
		`{"changes":[{"id":"a","shelf":"read"},{"id":"b","shelf":"other"}]}`,
		`{"changes":[{"id":"a","shelf":"read"},{"id":"a","shelf":"to-read"}]}`,
		`{"changes":[{"id":"a","shelf":"read"},{"id":"e","shelf":"read"}]}`,
		`{"changes":[{"id":"missing","shelf":"read"}]}`,
	} {
		request(t, h, "POST", path, bad, 400)
	}
	if s.Items()[0].State.Progress.Page != 0 {
		t.Fatal("partial import committed")
	}
	const payload = `{"changes":[{"id":"a","shelf":"read"},{"id":"b","shelf":"currently-reading"},{"id":"c","shelf":"to-read"},{"id":"d","shelf":"read"}]}`
	if r := request(t, h, "POST", path, payload, 200); !strings.Contains(r.Body.String(), `"applied":3`) {
		t.Fatal("wrong import count")
	}
	if r := request(t, h, "POST", path, payload, 200); !strings.Contains(r.Body.String(), `"applied":0`) {
		t.Fatal("import not idempotent")
	}
	check := func() {
		got := s.Items()
		if got[0].State.Progress.Fraction != 1 || got[0].State.Progress.Page != 15 || got[1].State.Progress.Page != 1 || !got[2].State.Wanted || got[3].State.Progress.Fraction != .25 || got[0].Genres[0] != "Fiction" {
			t.Fatal("shelves, progress or tags incorrect")
		}
	}
	check()
	reset := s.Items()
	for i := range 3 {
		reset[i].State = catalog.State{}
	}
	if err := s.publish(catalog.Library{Items: reset}); err != nil {
		t.Fatal(err)
	}
	check()
	request(t, h, "POST", "/api/settings/goodreads/preview", `{"profile":-44}`, 400)
	request(t, h, "POST", "/api/settings/goodreads/preview", `{"profile":"https://example.com"}`, 400)
}

func TestHardcoverPreferencesArePrivateAndOptIn(t *testing.T) {
	const path = "/api/settings/hardcover"
	s, h := fixture(t, Config{Data: t.TempDir()})
	status := func(method, body string) map[string]any {
		r := request(t, h, method, path, body, 200)
		var v map[string]any
		if strings.Contains(r.Body.String(), "secret-value") || !strings.Contains(r.Header().Get("Cache-Control"), "no-store") || json.Unmarshal(r.Body.Bytes(), &v) != nil {
			t.Fatal("settings were not private")
		}
		return v
	}
	if v := status("GET", ""); v["source"] != "none" || v["auto"] != false || v["progress"] != false || v["highlights"] != false {
		t.Fatal("unexpected exports enabled")
	}
	request(t, h, "PUT", path, `{"progress":true}`, 400)
	request(t, h, "PUT", path, `{"highlights":true}`, 400)
	request(t, h, "POST", path+"/refresh", "", 409)
	request(t, h, "PUT", path, `{"token":"invalid token"}`, 400)
	if err := s.saveHardcover(hardcoverOptions{Token: "secret-value", Account: 12, Auto: true}); err != nil {
		t.Fatal(err)
	}
	if v := status("GET", ""); v["source"] != "quilt" || v["canExport"] != true || v["progress"] != false {
		t.Fatal("new key should not enable sharing")
	}
	info, err := os.Stat(filepath.Join(s.config.Data, "hardcover.json"))
	if err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("private permissions required")
	}
	request(t, h, "PUT", path, `{"highlights":true}`, 400)
	status("PUT", `{"progress":true,"auto":false}`)
	if v := status("PUT", `{"highlights":true}`); v["highlights"] != true || v["auto"] != false {
		t.Fatal("settings not persisted")
	}
	if v := status("PUT", `{"removeToken":true}`); v["canExport"] != false || v["highlights"] != false || v["progress"] != false {
		t.Fatal("key removal must also stop sharing")
	}
	if err := s.export(t.Context(), hardcover.Sync); err != nil {
		t.Fatal(err)
	}
}
