package auth

import (
	"sync"
	"time"
)

const (
	// limiterKeys bounds the memory under a scan from many addresses or with
	// many user names.
	limiterKeys = 1024
	// maxTrusted bounds the remembered successful logins.
	maxTrusted = 256
	// pendingWait is the advised wait while other attempts of the same client
	// are still being verified.
	pendingWait = 5 * time.Second
)

// Limiter blocks a client after too many failed logins within a window, and an
// account after more failures from any number of clients. An attempt counts from
// Begin, before the password is verified, so parallel requests cannot slip past
// the limit while the first ones are still being checked.
//
// The account limit does not apply to a client that has logged in to the account
// since the service started: guessing from elsewhere must not lock the owner out.
type Limiter struct {
	Max        int // failures per client
	MaxAccount int // failures per account from all clients
	Window     time.Duration
	Now        func() time.Time

	mu       sync.Mutex
	clients  map[string]*attempts
	accounts map[string]*attempts
	trusted  map[loginKey]struct{}
}

type loginKey struct{ client, account string }

// attempts are the recent failures of one key and the attempts still running.
type attempts struct {
	fails   []time.Time
	pending int
}

func NewLimiter() *Limiter {
	return &Limiter{Max: 5, MaxAccount: 20, Window: 5 * time.Minute, Now: time.Now,
		clients: map[string]*attempts{}, accounts: map[string]*attempts{}, trusted: map[loginKey]struct{}{}}
}

// Attempt is one login attempt let through by Begin; exactly one of Succeed,
// Fail and Cancel ends it, later calls do nothing.
type Attempt struct {
	l     *Limiter
	key   loginKey
	ended bool
}

// Begin reserves an attempt. When the client or the account is blocked it
// returns nil and how long to wait.
func (l *Limiter) Begin(client, account string) (*Attempt, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	key := loginKey{client, account}
	if wait, blocked := l.blockedLocked(l.clients, client, l.Max, now); blocked {
		return nil, wait
	}
	if _, ok := l.trusted[key]; !ok {
		if wait, blocked := l.blockedLocked(l.accounts, account, l.MaxAccount, now); blocked {
			return nil, wait
		}
	}
	l.getLocked(l.clients, client, now).pending++
	l.getLocked(l.accounts, account, now).pending++
	return &Attempt{l: l, key: key}, 0
}

// Succeed clears the failures of the client. Those of the account stay: they may
// come from somebody else.
func (a *Attempt) Succeed() {
	a.end(func(l *Limiter, _ time.Time) {
		if c := l.clients[a.key.client]; c != nil {
			c.fails = nil
		}
		if len(l.trusted) >= maxTrusted {
			for k := range l.trusted {
				delete(l.trusted, k)
				break
			}
		}
		l.trusted[a.key] = struct{}{}
	})
}

// Fail counts a wrong password.
func (a *Attempt) Fail() {
	a.end(func(l *Limiter, now time.Time) {
		c, u := l.clients[a.key.client], l.accounts[a.key.account]
		c.fails, u.fails = append(c.fails, now), append(u.fails, now)
	})
}

// Cancel ends an attempt whose password was not checked.
func (a *Attempt) Cancel() { a.end(func(*Limiter, time.Time) {}) }

func (a *Attempt) end(f func(l *Limiter, now time.Time)) {
	l := a.l
	l.mu.Lock()
	defer l.mu.Unlock()
	if a.ended {
		return
	}
	a.ended = true
	now := l.Now()
	f(l, now)
	l.clients[a.key.client].pending--
	l.accounts[a.key.account].pending--
	l.pruneLocked(l.clients, a.key.client, now)
	l.pruneLocked(l.accounts, a.key.account, now)
}

// BlockedCount is the number of clients blocked right now.
func (l *Limiter) BlockedCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	n := 0
	for k := range l.clients {
		if a := l.pruneLocked(l.clients, k, now); a != nil && len(a.fails) >= l.Max {
			n++
		}
	}
	return n
}

func (l *Limiter) blockedLocked(m map[string]*attempts, key string, limit int, now time.Time) (time.Duration, bool) {
	a := l.pruneLocked(m, key, now)
	if a == nil || len(a.fails)+a.pending < limit {
		return 0, false
	}
	if len(a.fails) < limit {
		return pendingWait, true
	}
	// The window slides: free again when only limit-1 failures are left in it.
	return a.fails[len(a.fails)-limit].Add(l.Window).Sub(now), true
}

// getLocked returns the entry of key. A map that grew too big loses its expired
// entries first.
func (l *Limiter) getLocked(m map[string]*attempts, key string, now time.Time) *attempts {
	if a := m[key]; a != nil {
		return a
	}
	if len(m) >= limiterKeys {
		for k := range m {
			l.pruneLocked(m, k, now)
		}
	}
	a := &attempts{}
	m[key] = a
	return a
}

// pruneLocked drops the failures older than the window and an entry with
// nothing left (then it returns nil).
func (l *Limiter) pruneLocked(m map[string]*attempts, key string, now time.Time) *attempts {
	a := m[key]
	if a == nil {
		return nil
	}
	i := 0
	for i < len(a.fails) && now.Sub(a.fails[i]) >= l.Window {
		i++
	}
	a.fails = a.fails[i:]
	if len(a.fails) == 0 && a.pending == 0 {
		delete(m, key)
		return nil
	}
	return a
}
