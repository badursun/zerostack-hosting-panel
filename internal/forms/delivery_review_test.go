package forms

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/mail"
)

func TestOneGoneAddressDoesNotStopTheOthers(t *testing.T) {
	f := newFx(t)
	_, smtp := f.withMail(t, nil)
	f.settings(`{"recipients":["gone@example.com","here@example.com"]}`)
	id := f.addWaiting(t, nil)
	if n, err := f.svc.DeliverDue(context.Background()); err != nil || n != 1 {
		t.Fatalf("sent %d %v", n, err)
	}
	if got := smtp.snapshot(); len(got) != 1 || !slices.Equal(got[0].rcpt, []string{"here@example.com"}) {
		t.Fatalf("mails %+v", got)
	}
	if state, _, _, lastErr := f.msgState(id); state != StateSent || !strings.Contains(lastErr, "gone@example.com") {
		t.Errorf("state %s, note %q", state, lastErr)
	}
	f.settings(`{"recipients":["gone@example.com"]}`)
	id = f.addWaiting(t, nil)
	if n, _ := f.svc.DeliverDue(context.Background()); n != 0 {
		t.Error("sent although nobody took it")
	}
	if state, _, _, _ := f.msgState(id); state != StateWaiting {
		t.Errorf("state %s", state)
	}
}

// What failed together is sent again as the same mail, also when newer messages wait by then.
func TestRetryIsTheSameMail(t *testing.T) {
	f := newFx(t)
	_, smtp := f.withMail(t, func(attempt int) string {
		if attempt == 1 {
			return "transient"
		}
		return "accept"
	})
	f.addWaiting(t, []Field{{Name: "message", Value: "first"}})
	f.addWaiting(t, []Field{{Name: "message", Value: "second"}})
	if n, _ := f.svc.DeliverDue(context.Background()); n != 0 {
		t.Fatal("sent")
	}
	f.advance(retryDelays[0])
	f.addWaiting(t, []Field{{Name: "message", Value: "third"}})
	if n, err := f.svc.DeliverDue(context.Background()); err != nil || n != 3 {
		t.Fatalf("sent %d %v", n, err)
	}
	mails := smtp.snapshot()
	if len(mails) != 2 {
		t.Fatalf("%d mails", len(mails))
	}
	text, _ := decodeMailParts(mails[0].data)
	if !strings.Contains(text, "first") || !strings.Contains(text, "second") || strings.Contains(text, "third") {
		t.Errorf("retried mail: %q", text)
	}
	a := []Message{{ID: 1}, {ID: 2}}
	key := batchKey("s", a, []string{"a@example.com"}, "x", "y")
	if key != batchKey("s", a, []string{"a@example.com"}, "x", "y") || key == batchKey("s", a[:1], []string{"a@example.com"}, "x", "y") ||
		key == batchKey("s", a, []string{"a@example.com"}, "x", "z") {
		t.Error("the key does not follow the mail")
	}
}

// The panel stops, or the person who pressed "test" closes the page, while the mail is on its way.
func TestDeliveryIsNotCutOff(t *testing.T) {
	f := newFx(t)
	onWay, goOn := make(chan struct{}), make(chan struct{})
	_, smtp := f.withMail(t, func(int) string { close(onWay); <-goOn; return "accept" })
	id := f.addWaiting(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _, _ = f.svc.DeliverDue(ctx) }()
	<-onWay
	cancel()
	stopped := make(chan struct{})
	go func() { f.svc.Stop(); close(stopped) }()
	select {
	case <-stopped:
		t.Error("did not wait for the mail")
	case <-time.After(50 * time.Millisecond):
	}
	close(goOn)
	<-done
	<-stopped
	if state, _, _, lastErr := f.msgState(id); state != StateSent || len(smtp.snapshot()) != 1 {
		t.Errorf("state %s %q", state, lastErr)
	}
	f.addWaiting(t, nil)
	if n, _ := f.svc.DeliverDue(context.Background()); n != 0 {
		t.Error("sent after the stop")
	}
}

func TestSendAgainTwiceSendsOnce(t *testing.T) {
	f := newFx(t)
	_, _ = f.withMail(t, func(int) string { return "unknown" })
	id := f.addWaiting(t, nil)
	_, _ = f.svc.DeliverDue(context.Background())
	if _, err := f.svc.ResendMessage(context.Background(), testSite, id); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.markSending(context.Background(), []Message{{ID: id}}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.ResendMessage(context.Background(), testSite, id); err == nil {
		t.Error("a message on its way was queued again")
	}
}

func TestSmallMailLimitStillSends(t *testing.T) {
	for _, limit := range []int{1, 3, 60} {
		if !formMailAllowed(mail.Settings{FormMailsPerHour: limit, FormMailsPerDay: limit}, 0, 0, 0, 0) {
			t.Errorf("limit %s sends nothing", fmt.Sprint(limit))
		}
	}
}
