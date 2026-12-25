package auth

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func testLimiter() (*Limiter, *time.Time) {
	now := time.Date(2026, 11, 25, 0, 0, 0, 0, time.UTC)
	l := NewLimiter()
	l.Now = func() time.Time { return now }
	return l, &now
}

func begin(t *testing.T, l *Limiter, client, account string) *Attempt {
	t.Helper()
	a, wait := l.Begin(client, account)
	if a == nil {
		t.Fatalf("%s/%s blocked for %v", client, account, wait)
	}
	return a
}

func TestLimiterBlocksClient(t *testing.T) {
	l, now := testLimiter()
	for i := 0; i < 5; i++ {
		begin(t, l, "a", "admin").Fail()
		*now = now.Add(time.Second)
	}
	a, wait := l.Begin("a", "admin")
	if a != nil || wait != 5*time.Minute-5*time.Second {
		t.Fatalf("attempt=%v wait=%v", a, wait)
	}
	begin(t, l, "b", "admin").Fail() // another client is not blocked
	if n := l.BlockedCount(); n != 1 {
		t.Fatalf("blocked count %d", n)
	}
	*now = now.Add(wait)
	begin(t, l, "a", "admin").Succeed() // the window has slid
	if len(l.clients) != 1 {            // only b's failure is left
		t.Fatalf("success must clear the client: %v", l.clients)
	}
	*now = now.Add(10 * time.Minute)
	if l.BlockedCount(); len(l.clients) != 0 {
		t.Fatal("expired entries must go")
	}
}

func TestLimiterCountsRunningAttempts(t *testing.T) {
	l, _ := testLimiter()
	var running []*Attempt
	for i := 0; i < 5; i++ {
		running = append(running, begin(t, l, "a", "admin"))
	}
	if a, wait := l.Begin("a", "admin"); a != nil || wait != pendingWait {
		t.Fatalf("attempt=%v wait=%v", a, wait)
	}
	running[0].Cancel()
	running[0].Cancel() // ends only once
	running[0].Fail()
	last := begin(t, l, "a", "admin")
	if a, _ := l.Begin("a", "admin"); a != nil {
		t.Fatal("a cancelled attempt must free exactly one place")
	}
	for _, a := range append(running[1:], last) {
		a.Cancel()
	}
	if len(l.clients)+len(l.accounts) != 0 {
		t.Fatal("cancelled attempts must leave nothing behind")
	}
}

func TestLimiterAccountFromManyClients(t *testing.T) {
	l, now := testLimiter()
	begin(t, l, "home", "admin").Succeed()
	for i := 0; i < 20; i++ {
		begin(t, l, fmt.Sprintf("10.0.0.%d", i), "admin").Fail()
	}
	if a, wait := l.Begin("10.0.1.1", "admin"); a != nil || wait != l.Window {
		t.Fatalf("attempt=%v wait=%v", a, wait)
	}
	begin(t, l, "10.0.1.1", "jana").Cancel() // other accounts work
	for i := 0; i < 5; i++ {
		begin(t, l, "home", "admin").Fail() // the owner's computer is not locked out
	}
	if a, _ := l.Begin("home", "admin"); a != nil {
		t.Fatal("the client limit still applies to it")
	}
	*now = now.Add(l.Window)
	begin(t, l, "10.0.1.1", "admin").Cancel()
}

func TestLimiterBoundsMemory(t *testing.T) {
	l, now := testLimiter()
	for i := 0; i < 3*limiterKeys; i++ {
		begin(t, l, fmt.Sprint("c", i), fmt.Sprint("u", i)).Fail()
		*now = now.Add(time.Second)
	}
	if len(l.clients) > limiterKeys || len(l.accounts) > limiterKeys {
		t.Fatalf("%d clients, %d accounts", len(l.clients), len(l.accounts))
	}
	for i := 0; i < 2*maxTrusted; i++ {
		begin(t, l, fmt.Sprint("t", i), "admin").Succeed()
	}
	if len(l.trusted) > maxTrusted {
		t.Fatalf("%d trusted", len(l.trusted))
	}
}

func TestVerifierQueueIsBounded(t *testing.T) {
	h, _ := HashPassword("secret")
	v, _ := NewVerifier(Credentials{Username: "admin", Hash: h})
	v.sem <- struct{}{} // a verification is running
	ctx, cancel := context.WithCancel(context.Background())
	res := make(chan error, maxVerifyQueue)
	for i := 0; i < maxVerifyQueue; i++ {
		go func() { res <- v.Verify(ctx, "admin", "secret") }()
	}
	for len(v.queue) < maxVerifyQueue {
		time.Sleep(time.Millisecond)
	}
	if err := v.Verify(context.Background(), "admin", "secret"); !errors.Is(err, ErrBusy) {
		t.Fatalf("full queue: %v", err)
	}
	cancel() // clients gave up
	for i := 0; i < maxVerifyQueue; i++ {
		if err := <-res; !errors.Is(err, ErrBusy) {
			t.Fatalf("cancelled: %v", err)
		}
	}
	<-v.sem
	if err := v.Verify(context.Background(), "admin", "secret"); err != nil {
		t.Fatal(err)
	}
}
