package forms

import (
	"bufio"
	"context"
	"encoding/base64"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/mail"
)

type capturedMail struct {
	rcpt []string
	data string
}

type fakeSMTP struct {
	ln            net.Listener
	mu            sync.Mutex
	msgs          []capturedMail
	mode          func(attempt int) string // accept | transient | unknown | reject-marker
	attempts      int
	rejectMarker  string
	mailFromFault bool
	mailFromCalls int
}

func startFakeSMTP(t *testing.T, mode func(attempt int) string) *fakeSMTP {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &fakeSMTP{ln: ln, mode: mode}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.handle(conn)
		}
	}()
	return s
}

func (s *fakeSMTP) nextMode() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.attempts++
	mode := "accept"
	if s.mode != nil {
		mode = s.mode(s.attempts)
	}
	return mode
}

func (s *fakeSMTP) handle(conn net.Conn) {
	defer conn.Close()
	br := bufio.NewReader(conn)
	wr := func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }
	wr("220 fake")
	var rcpts []string
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return
		}
		u := strings.ToUpper(strings.TrimRight(line, "\r\n"))
		switch {
		case strings.HasPrefix(u, "EHLO"):
			wr("250 fake")
		case strings.HasPrefix(u, "MAIL FROM"):
			s.mu.Lock()
			s.mailFromCalls++
			fault := s.mailFromFault
			s.mu.Unlock()
			if fault {
				wr("554 5.7.1 account disabled")
				return
			}
			wr("250 ok")
		case strings.HasPrefix(u, "RCPT TO:"):
			addr := strings.TrimSpace(strings.TrimPrefix(u, "RCPT TO:"))
			addr = strings.TrimSuffix(strings.TrimPrefix(addr, "<"), ">")
			if strings.HasPrefix(addr, "GONE") {
				wr("550 no such user")
				continue
			}
			rcpts = append(rcpts, strings.ToLower(addr))
			wr("250 ok")
		case u == "DATA":
			mode := s.nextMode()
			if mode == "transient" {
				wr("451 temporary failure")
				return
			}
			wr("354 go ahead")
			var data strings.Builder
			for {
				l, err := br.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" || l == ".\n" {
					break
				}
				data.WriteString(l)
			}
			if mode == "reject-marker" {
				text, _ := decodeMailParts(data.String())
				if s.rejectMarker != "" && strings.Contains(text, s.rejectMarker) {
					wr("554 5.7.1 message content rejected")
					return
				}
			}
			if mode == "unknown" {
				// Handed over but no reply: the client cannot know whether it was accepted.
				s.mu.Lock()
				s.msgs = append(s.msgs, capturedMail{rcpt: append([]string(nil), rcpts...), data: data.String()})
				s.mu.Unlock()
				return
			}
			s.mu.Lock()
			s.msgs = append(s.msgs, capturedMail{rcpt: append([]string(nil), rcpts...), data: data.String()})
			s.mu.Unlock()
			wr("250 queued")
		case u == "QUIT":
			wr("221 bye")
			return
		default:
			wr("500 unknown")
		}
	}
}

func (s *fakeSMTP) setMailFromFault(fault bool) {
	s.mu.Lock()
	s.mailFromFault = fault
	s.mu.Unlock()
}

func (s *fakeSMTP) mailFromAttempts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mailFromCalls
}

func (s *fakeSMTP) snapshot() []capturedMail {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]capturedMail, len(s.msgs))
	copy(out, s.msgs)
	return out
}

func (s *fakeSMTP) port() int { return s.ln.Addr().(*net.TCPAddr).Port }

func (f *fx) withMail(t *testing.T, mode func(attempt int) string) (*mail.Service, *fakeSMTP) {
	t.Helper()
	smtp := startFakeSMTP(t, mode)
	m := mail.NewService(f.main, f.box, jobs.NewRunner(f.main.W, f.main.R, testLogger(t)), f.svc.cats,
		"panel.example.com", "https://panel.example.com", time.UTC, testLogger(t))
	f.svc.mailer = m
	st, err := m.LoadSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	st.Primary = mail.ProviderSMTP
	st.FallbackEnabled = false
	st.SMTP = mail.SMTPConfig{Host: "127.0.0.1", Port: smtp.port(), TLS: mail.TLSNone, From: "ZeroStack <no-reply@example.com>"}
	if _, err := m.UpdateSettings(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	return m, smtp
}

func (f *fx) addWaiting(t *testing.T, fields []Field) int64 {
	t.Helper()
	if fields == nil {
		fields = []Field{{Name: "message", Value: "hello"}}
	}
	enc, size, err := f.svc.encryptFields(testSite, fields)
	if err != nil {
		t.Fatal(err)
	}
	now := f.now.UnixMilli()
	msg := Message{
		SiteID: testSite, ReceivedAt: now, State: StateWaiting, NextAt: now,
		Size: int64(size), TextHash: f.svc.hashText(fieldText(fields)),
	}
	id, err := f.store.insertMessage(context.Background(), &msg, enc)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *fx) msgState(id int64) (string, int, int64, string) {
	var state, lastErr string
	var attempts int
	var nextAt int64
	if err := f.store.R.QueryRow(`SELECT state, attempts, next_at, last_error FROM form_messages WHERE id = ?`, id).
		Scan(&state, &attempts, &nextAt, &lastErr); err != nil {
		f.t.Fatal(err)
	}
	return state, attempts, nextAt, lastErr
}

func decodeMailParts(raw string) (text, html string) {
	lines := strings.Split(raw, "\r\n")
	current := ""
	collecting := false
	var buf strings.Builder
	flush := func() {
		if buf.Len() == 0 {
			return
		}
		clean := strings.Map(func(r rune) rune {
			if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, buf.String())
		if dec, err := base64.StdEncoding.DecodeString(clean); err == nil {
			if strings.Contains(current, "text/plain") {
				text += string(dec)
			} else if strings.Contains(current, "text/html") {
				html += string(dec)
			}
		}
		buf.Reset()
	}
	for _, line := range lines {
		if strings.HasPrefix(line, "Content-Type:") {
			flush()
			current = line
			collecting = false
			continue
		}
		if strings.HasPrefix(strings.ToLower(line), "content-transfer-encoding:") {
			continue
		}
		if line == "" || strings.HasPrefix(line, "--") {
			if collecting {
				flush()
				collecting = false
			}
			continue
		}
		if current != "" {
			collecting = true
			buf.WriteString(line)
			buf.WriteString("\r\n")
		}
	}
	flush()
	return text, html
}

func TestDeliverDueBatchesFieldsAndSender(t *testing.T) {
	f := newFx(t)
	_, smtp := f.withMail(t, nil)
	for i := 1; i <= 25; i++ {
		f.addWaiting(t, []Field{
			{Name: "name", Value: fmt.Sprintf("Person %d", i)},
			{Name: "email", Value: "visitor@example.com"},
			{Name: "message", Value: fmt.Sprintf("hello %d https://www.example.com/%d", i, i)},
		})
	}
	n, err := f.svc.DeliverDue(context.Background())
	if err != nil || n != 25 {
		t.Fatalf("DeliverDue: %d %v", n, err)
	}
	mails := smtp.snapshot()
	if len(mails) != 2 {
		t.Fatalf("mails = %d, want 2 batches", len(mails))
	}
	first, second := mails[0], mails[1]
	if len(first.rcpt) != 1 || first.rcpt[0] != "owner@example.com" {
		t.Fatalf("first recipients: %v", first.rcpt)
	}
	header, _, _ := strings.Cut(first.data, "\r\n\r\n")
	if !strings.Contains(header, "no-reply@example.com") || !strings.Contains(header, "Test Site") {
		t.Fatalf("sender header: %q", header)
	}
	if !strings.Contains(strings.ToLower(header), "subject: new message from test site") {
		t.Fatalf("subject header: %q", header)
	}
	if strings.Contains(header, "visitor@example.com") {
		t.Fatalf("visitor address leaked into headers: %q", header)
	}
	text1, html1 := decodeMailParts(first.data)
	text2, _ := decodeMailParts(second.data)
	for i := 1; i <= 20; i++ {
		if !strings.Contains(text1, fmt.Sprintf("hello %d ", i)) {
			t.Fatalf("first batch missing message %d", i)
		}
	}
	if strings.Contains(text1, "hello 21 ") {
		t.Fatal("first batch has more than 20 messages")
	}
	for i := 21; i <= 25; i++ {
		if !strings.Contains(text2, fmt.Sprintf("hello %d ", i)) {
			t.Fatalf("second batch missing message %d", i)
		}
	}
	if !strings.Contains(text1, "visitor@example.com") || !strings.Contains(text1, "https://www.example.com/1") {
		t.Fatalf("plain text body missing fields: %q", text1)
	}
	if strings.Contains(html1, `href="https`) || strings.Contains(html1, "<a ") {
		t.Fatalf("HTML body made a link clickable: %q", html1)
	}
	if !strings.Contains(html1, "https://www.example.com/1") {
		t.Fatalf("HTML body missing escaped link text: %q", html1)
	}
	var sent int
	_ = f.store.R.QueryRow(`SELECT count(*) FROM form_messages WHERE state = 'sent' AND sent_at IS NOT NULL`).Scan(&sent)
	if sent != 25 {
		t.Fatalf("sent rows = %d", sent)
	}
	var logRows int
	_ = f.store.R.QueryRow(`SELECT count(*) FROM form_mail_log`).Scan(&logRows)
	if logRows != 2 {
		t.Fatalf("mail log rows = %d, want 2", logRows)
	}
}

func TestDeliveryRetriesThenSucceedsAndExhausts(t *testing.T) {
	f := newFx(t)
	_, smtp := f.withMail(t, func(attempt int) string {
		if attempt == 1 {
			return "transient"
		}
		return "accept"
	})
	id := f.addWaiting(t, nil)
	n, err := f.svc.DeliverDue(context.Background())
	if err != nil || n != 0 {
		t.Fatalf("first: %d %v", n, err)
	}
	state, attempts, nextAt, lastErr := f.msgState(id)
	if state != StateWaiting || attempts != 1 || nextAt != f.now.Add(time.Minute).UnixMilli() || lastErr == "" {
		t.Fatalf("after first failure: state=%s attempts=%d next=%d err=%q", state, attempts, nextAt, lastErr)
	}
	if len(smtp.snapshot()) != 0 {
		t.Fatal("transient attempt was captured as accepted")
	}
	f.advance(59 * time.Second)
	if n, _ := f.svc.DeliverDue(context.Background()); n != 0 {
		t.Fatalf("early retry sent %d", n)
	}
	f.advance(time.Second)
	n, err = f.svc.DeliverDue(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("retry: %d %v", n, err)
	}
	state, attempts, _, _ = f.msgState(id)
	if state != StateSent || attempts != 2 || len(smtp.snapshot()) != 1 {
		t.Fatalf("after retry: state=%s attempts=%d mails=%d", state, attempts, len(smtp.snapshot()))
	}

	// Always failing from now on: after the last retry delay the message is failed.
	f2 := newFx(t)
	_, _ = f2.withMail(t, func(int) string { return "transient" })
	id2 := f2.addWaiting(t, nil)
	for i := range len(retryDelays) + 1 {
		_, _ = f2.svc.DeliverDue(context.Background())
		state, attempts, _, _ := f2.msgState(id2)
		if i < len(retryDelays) {
			if state != StateWaiting || attempts != i+1 {
				t.Fatalf("attempt %d: state=%s attempts=%d", i+1, state, attempts)
			}
			f2.advance(retryDelays[i])
		} else if state != StateFailed || attempts != len(retryDelays)+1 {
			t.Fatalf("exhausted: state=%s attempts=%d", state, attempts)
		}
	}
}

func TestDeliveryUnknownNotRepeated(t *testing.T) {
	f := newFx(t)
	_, smtp := f.withMail(t, func(int) string { return "unknown" })
	id := f.addWaiting(t, nil)
	if n, err := f.svc.DeliverDue(context.Background()); err != nil || n != 0 {
		t.Fatalf("first: %d %v", n, err)
	}
	state, attempts, _, lastErr := f.msgState(id)
	if state != StateFailed || attempts != 1 || !strings.Contains(lastErr, "outcome unknown") {
		t.Fatalf("unknown outcome: state=%s attempts=%d err=%q", state, attempts, lastErr)
	}
	f.advance(25 * time.Hour)
	if n, _ := f.svc.DeliverDue(context.Background()); n != 0 {
		t.Fatalf("unknown outcome was repeated: sent %d", n)
	}
	if len(smtp.snapshot()) != 1 {
		t.Fatalf("provider handed %d messages, want 1", len(smtp.snapshot()))
	}
	// The panel may explicitly send it again.
	view, err := f.svc.ResendMessage(context.Background(), testSite, id)
	if err != nil || view.State != StateWaiting {
		t.Fatalf("resend: %+v %v", view, err)
	}
}

func TestDeliveryWaitsOnTrialAndRespectsSiteBucket(t *testing.T) {
	f := newFx(t)
	_, smtp := f.withMail(t, nil)
	f.svc.onTrial = func() bool { return true }
	id := f.addWaiting(t, nil)
	if n, _ := f.svc.DeliverDue(context.Background()); n != 0 {
		t.Fatalf("sent while on trial: %d", n)
	}
	if state, _, _, _ := f.msgState(id); state != StateWaiting || len(smtp.snapshot()) != 0 {
		t.Fatalf("trial state=%s mails=%d", state, len(smtp.snapshot()))
	}
	f.svc.onTrial = nil
	f.settings(`{"mails_per_hour":1}`)
	for i := 0; i < 49; i++ {
		f.addWaiting(t, nil)
	}
	// 50 messages = 20 + 20 + 10; with 1 mail/hour the bucket allows one first mail.
	if n, _ := f.svc.DeliverDue(context.Background()); n != 20 {
		t.Fatalf("first bucket mail sent %d messages, want 20", n)
	}
	if n, _ := f.svc.DeliverDue(context.Background()); n != 0 || len(smtp.snapshot()) != 1 {
		t.Fatalf("second mail inside the hour: n=%d mails=%d", n, len(smtp.snapshot()))
	}
	f.advance(30 * time.Minute)
	if n, _ := f.svc.DeliverDue(context.Background()); n != 0 {
		t.Fatalf("bucket refilled too early: %d", n)
	}
	f.advance(30 * time.Minute)
	if n, _ := f.svc.DeliverDue(context.Background()); n != 20 {
		t.Fatalf("after one hour: sent %d, want 20", n)
	}
	if len(smtp.snapshot()) != 2 {
		t.Fatalf("mails=%d", len(smtp.snapshot()))
	}
}

func TestDeliveryLeavesReservedShareForReminders(t *testing.T) {
	f := newFx(t)
	m, smtp := f.withMail(t, nil)
	st, err := m.LoadSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	st.FormMailsPerHour = 5 // 20% reserved = 1; forms may send at most 4 an hour
	if _, err := m.UpdateSettings(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		if _, err := f.store.W.Exec(`INSERT INTO form_mail_log (site_id, sent_at, recipients) VALUES (?, ?, 1)`,
			testSite, f.now.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	f.addWaiting(t, nil)
	if n, _ := f.svc.DeliverDue(context.Background()); n != 0 || len(smtp.snapshot()) != 0 {
		t.Fatalf("forms used the reserved share: sent=%d mails=%d", n, len(smtp.snapshot()))
	}
	f.advance(time.Hour + time.Second)
	if n, _ := f.svc.DeliverDue(context.Background()); n != 1 {
		t.Fatalf("after the hour: sent %d", n)
	}
}

func TestDeliveryWipesTextWhenRetentionIsZero(t *testing.T) {
	f := newFx(t)
	_, _ = f.withMail(t, nil)
	f.settings(`{"retention_days":0}`)
	id := f.addWaiting(t, []Field{{Name: "message", Value: "secret text"}})
	if n, _ := f.svc.DeliverDue(context.Background()); n != 1 {
		t.Fatalf("sent %d", n)
	}
	var size int64
	var enc []byte
	if err := f.store.R.QueryRow(`SELECT size, fields_enc FROM form_messages WHERE id = ?`, id).Scan(&size, &enc); err != nil {
		t.Fatal(err)
	}
	if size != 0 || len(enc) != 0 {
		t.Fatalf("text not deleted after sending: size=%d enc=%d", size, len(enc))
	}
}

func TestPruneRespectsRetentionAndMinimums(t *testing.T) {
	f := newFx(t)
	f.settings(`{"retention_days":7}`)
	old := f.now.AddDate(0, 0, -8).UnixMilli()
	recent := f.now.AddDate(0, 0, -3).UnixMilli()
	// An old sent message loses its text; old waiting is deleted; recent waiting stays.
	if _, err := f.store.W.Exec(`INSERT INTO form_messages (site_id, received_at, state, sent_at, fields_enc, size, text_hash, ip_hash, page)
		VALUES (?, ?, 'sent', ?, x'0102', 2, 'h', 'ip', '/p')`, testSite, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.W.Exec(`INSERT INTO form_messages (site_id, received_at, state, fields_enc, size, ip_hash) VALUES (?, ?, 'waiting', x'01', 1, 'ip')`, testSite, old); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.W.Exec(`INSERT INTO form_messages (site_id, received_at, state, fields_enc, size, ip_hash) VALUES (?, ?, 'waiting', x'01', 1, 'ip')`, testSite, recent); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.W.Exec(`INSERT INTO form_ip_salts (day, salt, created_at) VALUES (?, x'01', ?)`, dayKey(f.now.AddDate(0, 0, -1), time.UTC), old); err != nil {
		t.Fatal(err)
	}
	stats, err := f.svc.Prune(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stats.Wiped != 1 || stats.Deleted != 1 {
		t.Fatalf("stats: %+v", stats)
	}
	var size int64
	if err := f.store.R.QueryRow(`SELECT size FROM form_messages WHERE state = 'sent'`).Scan(&size); err != nil || size != 0 {
		t.Fatalf("sent text not wiped: size=%d err=%v", size, err)
	}
	var waiting int
	_ = f.store.R.QueryRow(`SELECT count(*) FROM form_messages WHERE state = 'waiting'`).Scan(&waiting)
	if waiting != 1 {
		t.Fatalf("waiting rows = %d, want 1", waiting)
	}
	var salts int
	_ = f.store.R.QueryRow(`SELECT count(*) FROM form_ip_salts`).Scan(&salts)
	if salts != 0 {
		t.Fatalf("old salts kept: %d", salts)
	}
}

func TestQuarantineReportOnceADay(t *testing.T) {
	f := newFx(t)
	m, smtp := f.withMail(t, nil)
	st, err := m.LoadSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	st.Recipients = []string{"admin@example.com"}
	if _, err := m.UpdateSettings(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	now := f.now.UnixMilli()
	for i := 0; i < quarantineFillPerHour; i++ {
		if _, err := f.store.W.Exec(`INSERT INTO form_messages (site_id, received_at, state, reason, fields_enc, size, ip_hash)
			VALUES (?, ?, 'quarantine', 'links', x'', 1, 'ip')`, testSite, now+int64(i)); err != nil {
			t.Fatal(err)
		}
	}
	sent, err := f.svc.SendQuarantineReport(context.Background())
	if err != nil || !sent {
		t.Fatalf("first report: sent=%v err=%v", sent, err)
	}
	if len(smtp.snapshot()) != 1 {
		t.Fatalf("mails = %d", len(smtp.snapshot()))
	}
	if text, _ := decodeMailParts(smtp.snapshot()[0].data); !strings.Contains(text, "Test Site") || !strings.Contains(text, "20 in one hour") {
		t.Fatalf("report body: %q", text)
	}
	sent, err = f.svc.SendQuarantineReport(context.Background())
	if err != nil || sent {
		t.Fatalf("second report same day: sent=%v err=%v", sent, err)
	}
	if len(smtp.snapshot()) != 1 {
		t.Fatalf("reported twice: mails = %d", len(smtp.snapshot()))
	}
}

func TestRejectedCombinedMailIsRetriedPerMessage(t *testing.T) {
	f := newFx(t)
	_, smtp := f.withMail(t, func(int) string { return "reject-marker" })
	smtp.rejectMarker = "POISON"
	poison := f.addWaiting(t, []Field{{Name: "message", Value: "buy now POISON"}})
	good1 := f.addWaiting(t, []Field{{Name: "message", Value: "question one"}})
	good2 := f.addWaiting(t, []Field{{Name: "message", Value: "question two"}})
	ctx := context.Background()
	if n, err := f.svc.DeliverDue(ctx); err != nil || n != 0 {
		t.Fatalf("combined attempt: sent=%d err=%v", n, err)
	}
	if len(smtp.snapshot()) != 0 {
		t.Fatal("combined rejected mail was accepted")
	}
	for range len(retryDelays) + 2 {
		f.advance(13 * time.Hour)
		if _, err := f.svc.DeliverDue(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []int64{good1, good2} {
		if state, _, _, lastErr := f.msgState(id); state != StateSent {
			t.Errorf("genuine message %d state=%s last_error=%q", id, state, lastErr)
		}
	}
	if state, _, _, _ := f.msgState(poison); state != StateFailed {
		t.Errorf("rejected message state=%s, want failed", state)
	}
	accepted := ""
	for _, m := range smtp.snapshot() {
		text, _ := decodeMailParts(m.data)
		accepted += text + "\n"
	}
	if !strings.Contains(accepted, "question one") || !strings.Contains(accepted, "question two") || strings.Contains(accepted, "POISON") {
		t.Fatalf("accepted mails: %q", accepted)
	}
}

func TestProviderFaultKeepsCombinedBatchTogetherThenRepairs(t *testing.T) {
	f := newFx(t)
	_, smtp := f.withMail(t, nil)
	smtp.setMailFromFault(true)
	ids := make([]int64, 0, batchMaxMessages)
	for i := 1; i <= batchMaxMessages; i++ {
		ids = append(ids, f.addWaiting(t, []Field{{Name: "message", Value: fmt.Sprintf("question %d", i)}}))
	}
	ctx := context.Background()
	if n, err := f.svc.DeliverDue(ctx); err != nil || n != 0 {
		t.Fatalf("faulted combined attempt: sent=%d err=%v", n, err)
	}
	if got := smtp.mailFromAttempts(); got != 1 {
		t.Fatalf("faulted combined attempt used %d mail transactions, want 1", got)
	}
	for _, id := range ids {
		state, attempts, nextAt, _ := f.msgState(id)
		if state != StateWaiting || attempts != 1 || nextAt == 0 {
			t.Fatalf("message %d after fault: state=%s attempts=%d next_at=%d", id, state, attempts, nextAt)
		}
	}
	// After the account is repaired the waiting batch goes out as one mail again.
	smtp.setMailFromFault(false)
	f.advance(2 * time.Minute)
	if n, err := f.svc.DeliverDue(ctx); err != nil || n != len(ids) {
		t.Fatalf("repaired delivery: sent=%d err=%v", n, err)
	}
	if got := smtp.mailFromAttempts(); got != 2 {
		t.Fatalf("repaired delivery used %d mail transactions in total, want 2", got)
	}
	if mails := smtp.snapshot(); len(mails) != 1 {
		t.Fatalf("accepted mails = %d, want 1 combined mail", len(mails))
	}
	for _, id := range ids {
		if state, _, _, lastErr := f.msgState(id); state != StateSent {
			t.Errorf("message %d state=%s last_error=%q, want sent", id, state, lastErr)
		}
	}
}

func TestProviderFaultOnLastAttemptFailsBatchTogether(t *testing.T) {
	f := newFx(t)
	_, smtp := f.withMail(t, nil)
	smtp.setMailFromFault(true)
	ids := []int64{
		f.addWaiting(t, []Field{{Name: "message", Value: "question one"}}),
		f.addWaiting(t, []Field{{Name: "message", Value: "question two"}}),
		f.addWaiting(t, []Field{{Name: "message", Value: "question three"}}),
	}
	ctx := context.Background()
	for i := 0; i <= len(retryDelays); i++ {
		if n, err := f.svc.DeliverDue(ctx); err != nil || n != 0 {
			t.Fatalf("attempt %d: sent=%d err=%v", i+1, n, err)
		}
		if got := smtp.mailFromAttempts(); got != i+1 {
			t.Fatalf("attempt %d used %d mail transactions, want %d", i+1, got, i+1)
		}
		want := StateWaiting
		if i == len(retryDelays) {
			want = StateFailed
		}
		for _, id := range ids {
			state, attempts, _, _ := f.msgState(id)
			if state != want || attempts != i+1 {
				t.Fatalf("message %d after attempt %d: state=%s attempts=%d, want %s/%d", id, i+1, state, attempts, want, i+1)
			}
		}
		if i < len(retryDelays) {
			f.advance(retryDelays[i])
		}
	}
	if len(smtp.snapshot()) != 0 {
		t.Fatalf("accepted mails = %d, want 0", len(smtp.snapshot()))
	}
}
