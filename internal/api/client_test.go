package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestSlowServerGetsOneWaitingNotice(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("slow") == "1" {
			time.Sleep(150 * time.Millisecond)
		}
		w.Write([]byte(`{"status":"pending"}`))
	}))
	defer srv.Close()

	var notice lockedBuffer
	c := NewClient(srv.URL, "")
	c.SlowNotice, c.SlowAfter = &notice, 50*time.Millisecond

	if _, err := c.PollCLILogin("x?slow=0"); err != nil {
		t.Fatal(err)
	}
	if notice.String() != "" {
		t.Fatalf("fast request printed a notice: %q", notice.String())
	}
	for i := 0; i < 2; i++ {
		if _, err := c.PollCLILogin("x?slow=1"); err != nil {
			t.Fatal(err)
		}
	}
	if got := notice.String(); strings.Count(got, "Waiting for ") != 1 || !strings.Contains(got, "starting up") {
		t.Fatalf("want one waiting notice, got %q", got)
	}
}
