package server

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/mail"
	"net/textproto"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kavita/internal/catalog"
)

// A loopback-only SMTP sink. All addresses are reserved test names. It never
// forwards a message, looks up a domain or uses the user's mail configuration.
func smtpSink(t *testing.T, reply string) (int, <-chan []byte) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan []byte, 4)
	stopped := make(chan struct{})
	t.Cleanup(func() { ln.Close(); <-stopped })
	go func() {
		defer close(stopped)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			func() {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(5 * time.Second))
				r := textproto.NewReader(bufio.NewReader(conn))
				fmt.Fprint(conn, "220 test ESMTP\r\n")
				for {
					line, err := r.ReadLine()
					if err != nil {
						return
					}
					switch strings.Split(line, " ")[0] {
					case "EHLO":
						fmt.Fprint(conn, "250-test\r\n250 8BITMIME\r\n")
					case "DATA":
						fmt.Fprint(conn, "354 send\r\n")
						msg, err := r.ReadDotBytes()
						if err != nil {
							return
						}
						out <- msg
						if reply == "" {
							return
						}
						fmt.Fprint(conn, reply+"\r\n")
					case "QUIT":
						fmt.Fprint(conn, "221 bye\r\n")
						return
					default:
						fmt.Fprint(conn, "250 ok\r\n")
					}
				}
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, out
}

func mailFixture(t *testing.T, port int) (*Server, http.Handler, mailSettings, sendRequest) {
	t.Helper()
	d := t.TempDir()
	path := filepath.Join(d, "mail.json")
	cfg := mailSettings{From: "library@example.org", SenderName: "Kavita", Host: "127.0.0.1", Port: port, SizeLimit: 100,
		Devices: []mailTarget{{Name: "Reader", Platform: "Kindle", Address: "personal@example.com"}}}
	v, _ := json.Marshal(cfg)
	if err := os.WriteFile(path, v, 0600); err != nil {
		t.Fatal(err)
	}
	s, h := fixture(t, Config{Data: d, MailConfig: path})
	first := s.Items()[0]
	info, _ := os.Stat(first.File)
	first.Bytes, first.Modified = info.Size(), info.ModTime().Unix()
	second := catalog.Item{ID: "epub", Kind: "book", Format: "epub", Title: "Second", File: filepath.Join(d, "Książka 1.epub")}
	if err := os.WriteFile(second.File, []byte("book bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	info, _ = os.Stat(second.File)
	second.Bytes, second.Modified = info.Size(), info.ModTime().Unix()
	comic := catalog.Item{ID: "comic", Kind: "comic", File: filepath.Join(d, "a.cbz"), Format: "cbz"}
	if err := s.publish(catalog.Library{Items: []catalog.Item{first, second, comic}}); err != nil {
		t.Fatal(err)
	}
	return s, h, cfg, sendRequest{strings.Repeat("1", 32), cfg.Devices[0].preview().ID, []string{"test", "epub"}}
}

func TestEmailSend(t *testing.T) {
	port, out := smtpSink(t, "250 accepted")
	s, h, _, req := mailFixture(t, port)
	body, _ := json.Marshal(req)
	w := request(t, h, "POST", "/api/email/send", string(body), 200)
	if !strings.Contains(w.Body.String(), "accepted") {
		t.Fatal(w.Body.String())
	}
	var msg *mail.Message
	select {
	case b := <-out:
		var err error
		msg, err = mail.ReadMessage(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("no message")
	}
	to, err := msg.Header.AddressList("To")
	if err != nil || len(to) != 1 || to[0].Address != "personal@example.com" ||
		msg.Header.Get("Subject") != "Books from Quilt" ||
		msg.Header.Get("Message-ID") != "<"+req.RequestID+"@example.org>" {
		t.Fatal(msg.Header)
	}
	_, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	parts := multipart.NewReader(msg.Body, params["boundary"])
	got := map[string]string{}
	for {
		p, err := parts.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if p.FileName() == "" {
			continue
		}
		name, _ := new(mime.WordDecoder).DecodeHeader(p.FileName())
		kind, _, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
		data, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, p))
		if err != nil {
			t.Fatal(err)
		}
		got[name] = kind + ":" + string(data)
	}
	if got["test.pdf"] != "application/pdf:0123456789" || got["Książka 1.epub"] != "application/epub+zip:book bytes" || len(got) != 2 {
		t.Fatalf("attachments: %v", got)
	}
	request(t, h, "POST", "/api/email/send", string(body), 200)
	req.RequestID = strings.Repeat("2", 32)
	req.ItemIDs = []string{"epub", "test"}
	body, _ = json.Marshal(req)
	request(t, h, "POST", "/api/email/send", string(body), 409)
	if len(out) > 0 {
		t.Fatal("duplicate message")
	}
	w = request(t, h, "GET", "/api/email/devices", "", 200)
	if strings.Contains(w.Body.String(), "personal@") || !strings.Contains(w.Body.String(), "accepted") ||
		strings.Contains(w.Body.String(), "example.org") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("unexpected preview")
	}
	s.Close()
	reopened, err := Open(s.config)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	h, _, err = reopened.Handlers()
	if err != nil {
		t.Fatal(err)
	}
	req.RequestID = strings.Repeat("1", 32)
	body, _ = json.Marshal(req)
	request(t, h, "POST", "/api/email/send", string(body), 200)
	if len(out) > 0 {
		t.Fatal("duplicate after restart")
	}
}

func TestEmailBoundaries(t *testing.T) {
	port, out := smtpSink(t, "250 accepted")
	s, h, cfg, req := mailFixture(t, port)
	post := func(want int, ids ...string) string {
		req.ItemIDs = ids
		b, _ := json.Marshal(req)
		return request(t, h, "POST", "/api/email/send", string(b), want).Body.String()
	}
	post(400)
	post(400, "test", "test")
	post(409, "/etc/passwd")
	post(422, "comic")
	req.DeviceID = strings.Repeat("e", 32)
	post(409, "test")
	req.DeviceID = cfg.Devices[0].preview().ID
	request(t, h, "POST", "/api/email/send", `{"email":"arbitrary@example.com"}`, 400)
	raw, _ := json.Marshal(req)
	request(t, h, "POST", "/api/email/send", string(raw), 403, "Sec-Fetch-Site", "cross-site")
	request(t, h, "POST", "/api/email/send", string(raw), 400, "Content-Type", "text/plain")
	request(t, h, "POST", "/api/email/send", strings.TrimSuffix(string(raw), "}")+`,"address":"evil@example.net"}`, 400)
	save := func() {
		raw, _ := json.Marshal(cfg)
		if err := os.WriteFile(s.config.MailConfig, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg.SizeLimit = 20
	save()
	if !strings.Contains(post(422, "test", "epub"), "too_large") {
		t.Error("limit not enforced")
	}
	cfg.Devices[0].Address = "changed@example.com"
	save()
	post(409, "test")
	cfg.Devices[0].Address = "personal@example.com"
	save()
	os.WriteFile(s.Items()[0].File, []byte("different size"), 0600)
	post(409, "test")
	cfg.Username, cfg.Password = "user", "secret"
	save()
	post(503, "epub")
	cfg.TLS = true
	save()
	if !strings.Contains(post(502, "epub"), "connection") {
		t.Fatal("accepted server without STARTTLS")
	}
	if len(out) > 0 {
		t.Fatal("unexpected message")
	}
}

func TestEmailFailureStatus(t *testing.T) {
	for _, tc := range []struct{ reply, status string }{{"550 refused personal@example.com", "failed"}, {"", "unknown"}} {
		t.Run(tc.status, func(t *testing.T) {
			port, _ := smtpSink(t, tc.reply)
			_, h, _, req := mailFixture(t, port)
			body, _ := json.Marshal(req)
			w := request(t, h, "POST", "/api/email/send", string(body), 502)
			if !strings.Contains(w.Body.String(), tc.status) || strings.Contains(w.Body.String(), "personal@") {
				t.Fatal(w.Body.String())
			}
		})
	}
}

func TestLegacyDeviceScope(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite3", filepath.Join(dir, "kavita.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE Device(Id,Name,EmailAddress,Platform,AppUserId,LastUsedUtc);
      INSERT INTO Device VALUES(1,'Other','another@example.org',3,1,1),(2,'Reader','test@kindle.com',2,3,2);
      CREATE TABLE ServerSetting(Key,Value);
      INSERT INTO ServerSetting VALUES(28,'library@example.org'),(29,'My name'),(30,'login'),(31,'private'),(32,'example.org'),(33,'587'),(34,'True'),(35,'26214400');`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	s, h := fixture(t, Config{Data: t.TempDir(), Catalog: catalog.Config{Legacy: dir, UserID: 3}, MailConfig: "legacy"})
	targets, err := s.importMail(t.Context())
	if err != nil || len(targets) != 1 {
		t.Fatal(err)
	}
	if err = s.storeImport(t.Context(), catalog.Library{}, targets); err != nil {
		t.Fatal(err)
	}
	s.config.MailConfig = filepath.Join(s.config.Data, "mail.json")
	if err = os.Remove(filepath.Join(dir, "kavita.db")); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.mailSettings(t.Context())
	if err != nil || len(cfg.Devices) != 1 || !cfg.Devices[0].local || !cfg.TLS || cfg.Port != 587 || cfg.SizeLimit != 25<<20 || cfg.Devices[0].Platform != "Kindle" {
		t.Fatal("read settings", err)
	}
	w := request(t, h, "GET", "/api/email/devices", "", 200)
	for _, s := range []string{"Other", "another", "test@", "example.org", "My name", "login", "private"} {
		if strings.Contains(w.Body.String(), s) {
			t.Fatalf("exposed %s", s)
		}
	}
}
