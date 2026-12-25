// Package auth implements the web login: argon2id password verification
// against the NAS accounts (ADR 0004) and the recovery administrator file,
// in-memory sessions and a per-client failed-login limiter.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/argon2"
)

// argon2id parameters sized for a 256 MiB ARMv5 device: 16 MiB per hash, and
// Verify allows only one hash at a time so parallel logins cannot exhaust RAM.
const (
	argonTime    = 3
	argonMemory  = 16 * 1024
	argonThreads = 1
	argonKeyLen  = 32
	saltLen      = 16
)

var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	// ErrBusy: too many passwords are waiting for verification (or the client
	// gave up waiting); nothing was checked.
	ErrBusy = errors.New("password verification busy")
)

// maxVerifyQueue is how many verifications may run or wait at once. One hash
// takes seconds on the NAS, a longer queue would only pile up requests.
const maxVerifyQueue = 8

// Credentials is the on-disk administrator record.
type Credentials struct {
	Username string `json:"username"`
	Hash     string `json:"hash"`
}

func HashPassword(password string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

type argonHash struct {
	memory  uint32
	time    uint32
	threads uint8
	salt    []byte
	key     []byte
}

func parseHash(h string) (argonHash, error) {
	var a argonHash
	parts := strings.Split(h, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return a, errors.New("unsupported hash format")
	}
	var v int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &v); err != nil || v != argon2.Version {
		return a, errors.New("unsupported argon2 version")
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &a.memory, &a.time, &a.threads); err != nil {
		return a, errors.New("bad argon2 parameters")
	}
	// Refuse parameters that would exhaust the device if the file were tampered with.
	if a.memory == 0 || a.memory > 64*1024 || a.time == 0 || a.time > 10 || a.threads == 0 {
		return a, errors.New("argon2 parameters out of range")
	}
	var err error
	enc := base64.RawStdEncoding
	if a.salt, err = enc.DecodeString(parts[4]); err != nil {
		return a, errors.New("bad salt")
	}
	if a.key, err = enc.DecodeString(parts[5]); err != nil || len(a.key) == 0 {
		return a, errors.New("bad key")
	}
	return a, nil
}

// LoadCredentials reads the administrator file. It must not be readable by others.
func LoadCredentials(path string) (Credentials, error) {
	var c Credentials
	st, err := os.Stat(path)
	if err != nil {
		return c, err
	}
	if st.Mode().Perm()&0o077 != 0 {
		return c, fmt.Errorf("%s must not be accessible by group or others (mode %v)", path, st.Mode().Perm())
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("parse %s: %w", path, err)
	}
	if c.Username == "" {
		return c, fmt.Errorf("%s: empty username", path)
	}
	if _, err := parseHash(c.Hash); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// SaveCredentials writes the file atomically with mode 0600.
func SaveCredentials(path string, c Credentials) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".admin-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// HashLookup returns the stored argon2id hash of a username that may log in.
type HashLookup func(username string) (hash string, ok bool)

// Verifier checks a username/password pair against stored credentials.
type Verifier struct {
	lookup HashLookup
	dummy  argonHash
	queue  chan struct{} // running and waiting verifications
	sem    chan struct{} // the running one
}

// NewVerifier accepts exactly one account (tests, single-administrator mode).
func NewVerifier(c Credentials) (*Verifier, error) {
	if _, err := parseHash(c.Hash); err != nil {
		return nil, err
	}
	return NewLookupVerifier(func(u string) (string, bool) {
		if subtle.ConstantTimeCompare([]byte(u), []byte(c.Username)) == 1 {
			return c.Hash, true
		}
		return "", false
	})
}

// NewLookupVerifier checks passwords against the hashes lookup returns.
func NewLookupVerifier(lookup HashLookup) (*Verifier, error) {
	// A dummy hash keeps the timing of unknown usernames equal to wrong passwords.
	dummy, err := HashPassword("dummy-password-for-timing")
	if err != nil {
		return nil, err
	}
	d, _ := parseHash(dummy)
	return &Verifier{lookup: lookup, dummy: d, queue: make(chan struct{}, maxVerifyQueue), sem: make(chan struct{}, 1)}, nil
}

// Verify returns nil, ErrInvalidCredentials, or ErrBusy when the password was
// not checked at all.
func (v *Verifier) Verify(ctx context.Context, username, password string) error {
	select {
	case v.queue <- struct{}{}:
		defer func() { <-v.queue }()
	default:
		return ErrBusy
	}
	select {
	case v.sem <- struct{}{}:
		defer func() { <-v.sem }()
	case <-ctx.Done():
		return ErrBusy
	}
	stored, ok := v.lookup(username)
	h, err := parseHash(stored)
	if !ok || err != nil {
		h, ok = v.dummy, false
	}
	key := argon2.IDKey([]byte(password), h.salt, h.time, h.memory, h.threads, uint32(len(h.key)))
	if subtle.ConstantTimeCompare(key, h.key) == 1 && ok {
		return nil
	}
	return ErrInvalidCredentials
}
