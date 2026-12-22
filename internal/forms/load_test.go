package forms

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A few addresses that ask for tokens all the time must not keep them from the visitors of the site.
func TestTokensAreNotLimitedForTheSite(t *testing.T) {
	f := newFx(t)
	ask := func(remote string) int {
		return f.do(http.MethodGet, pathToken, "", func(r *http.Request) { r.RemoteAddr = remote }).Code
	}
	refused := 0
	for i := range 20 * maxStaticBurst {
		if ask("203.0.113."+itoa(1+i%10)+":1") == http.StatusTooManyRequests {
			refused++
		}
	}
	if refused != 10*maxStaticBurst {
		t.Errorf("refused %d", refused)
	}
	if code := ask("198.51.100.7:1"); code != http.StatusOK {
		t.Errorf("a visitor got %d", code)
	}
}

// A refused sender gets the answer at once, also when the rest of its message never comes.
func TestRefusalDoesNotWaitForTheBody(t *testing.T) {
	f := newFx(t)
	srv := httptest.NewServer(f.svc.Handler())
	defer srv.Close()
	for i := range maxAddressBurst + 1 {
		c, err := net.Dial("tcp", srv.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		body := "a=%zz" // refused as it is read, so that no place stays taken
		size := len(body)
		if i == maxAddressBurst {
			body, size = "name=", 5000
		}
		fmt.Fprintf(c, "POST %s HTTP/1.1\r\nHost: %s\r\nAccept: application/json\r\nContent-Type: application/x-www-form-urlencoded\r\nContent-Length: %d\r\n\r\n%s", pathForm, testHost, size, body)
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		res, err := http.ReadResponse(bufio.NewReader(c), nil)
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		res.Body.Close()
		if i == maxAddressBurst && res.StatusCode != http.StatusTooManyRequests {
			t.Errorf("got %d", res.StatusCode)
		}
	}
}
