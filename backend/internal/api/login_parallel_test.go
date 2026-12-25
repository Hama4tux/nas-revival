package api

import (
	"net/http"
	"sync"
	"testing"
)

// Parallel attempts must not slip past the limiter while the first ones are
// still being verified: at most Limiter.Max passwords are checked.
func TestParallelLoginsCannotBypassTheLimiter(t *testing.T) {
	h := newServer(t)
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		codes = map[int]int{}
	)
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := login(t, h, "wrong")
			mu.Lock()
			codes[rec.Code]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if n := codes[http.StatusUnauthorized]; n == 0 || n > 5 {
		t.Fatalf("%d passwords verified, want 1–5; codes %v", n, codes)
	}
	if rec := login(t, h, "secret"); codes[http.StatusUnauthorized] == 5 && rec.Code != http.StatusTooManyRequests {
		t.Fatalf("after the burst = %d", rec.Code)
	}
}
