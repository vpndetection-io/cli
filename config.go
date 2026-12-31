package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// gConfig is the loaded config, read once at startup by init.
var gConfig Config

// Config is everything the CLI remembers between runs.
//
// Sessions are named credentials rather than one token, so a machine that talks
// to more than one organization, or to more than one deployment of the API,
// does not have to re-authenticate to switch. Exactly one is active at a time.
type Config struct {
	// Version of this file's shape, so a future change can migrate rather than
	// guess.
	Version int `json:"version"`

	// Active names the session in use. Empty means unauthenticated, which is a
	// working state: the API answers a lookup with no key at all.
	Active string `json:"active"`

	// Sessions are the stored credentials, keyed by name.
	Sessions map[string]*Session `json:"sessions"`

	// CacheEnabled controls the on-disk lookup cache.
	CacheEnabled bool `json:"cache_enabled"`

	// CacheTTL is how long a cached answer stays good, as a duration string.
	CacheTTL string `json:"cache_ttl"`

	// Format is the default output format for a single lookup.
	Format string `json:"format"`

	// Concurrency and Retries default what the client is built with.
	Concurrency int `json:"concurrency"`
	Retries     int `json:"retries"`
}

// Session is one stored credential.
type Session struct {
	// Key is the API key. Stored in plain text in a 0600 file, the same way
	// every CLI credential on a developer machine is; the alternative is a
	// keyring this would have to carry per platform.
	Key string `json:"key"`

	// BaseURL is the API this session's key was stored for, which is what lets
	// a session on another deployment sit beside a production one. Empty only
	// for one stored before 2.3.0, which did not always say: the default API's,
	// or VPNDETECTION_BASE_URL's.
	BaseURL string `json:"base_url,omitempty"`

	Created  time.Time `json:"created"`
	LastUsed time.Time `json:"last_used,omitempty"`

	// RefreshToken is present only for a session created by `login` in a
	// browser. It is NOT used for lookups - the API key above is - and exists
	// so `logout` can revoke server-side instead of only deleting this file,
	// which is the difference between signing out and forgetting.
	RefreshToken string `json:"refresh_token,omitempty"`

	// APIKeyID names which key this session holds, so the console's key list
	// and this machine can be matched up without ever comparing secrets.
	APIKeyID string `json:"apikey_id,omitempty"`
}

const (
	configVersion      = 1
	defaultSession     = "default"
	defaultCacheTTL    = "1h"
	defaultFormat      = "pretty"
	defaultConcurrency = 8
	defaultRetries     = 2
)

// NewConfig is the config a first run gets.
func NewConfig() Config {
	return Config{
		Version:      configVersion,
		Sessions:     map[string]*Session{},
		CacheEnabled: true,
		CacheTTL:     defaultCacheTTL,
		Format:       defaultFormat,
		Concurrency:  defaultConcurrency,
		Retries:      defaultRetries,
	}
}

// ConfigDir is where the config and cache live, created if missing.
//
// 0700 because the config file holds API keys; a 0755 directory would leave
// them listable by every other account on a shared machine.
func ConfigDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "vpndetection")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// ConfigPath is the config file.
func ConfigPath() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// LoadConfig reads the config, creating a default one if there is none.
//
// A file that cannot be parsed is NOT silently replaced: it holds credentials
// the user cannot get back, and overwriting it to recover from a stray edit
// would lose them. The error names the path so it can be fixed by hand.
func LoadConfig() (Config, error) {
	path, err := ConfigPath()
	if err != nil {
		return Config{}, err
	}
	cfg, err := readConfig(path)
	if os.IsNotExist(err) {
		cfg = NewConfig()
		return cfg, SaveConfig(cfg)
	}
	return cfg, err
}

// readConfig parses the config file at path.
func readConfig(path string) (Config, error) {
	return readConfigFile(path, whenFree)
}

// readConfigFile parses the config file at path, running the read through attempt.
func readConfigFile(path string, attempt func(func() error) error) (Config, error) {
	if err := private(path); err != nil {
		return Config{}, err
	}
	var data []byte
	err := attempt(func() error {
		var err error
		data, err = os.ReadFile(path)
		return err
	})
	if err != nil {
		return Config{}, err
	}
	cfg := NewConfig()
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("%s is not valid JSON: %w", path, err)
	}
	if cfg.Sessions == nil {
		cfg.Sessions = map[string]*Session{}
	}
	return cfg, nil
}

// private refuses a config file other accounts can open, or one in a directory
// they can write, the way ssh refuses a private key: a session's base URL is
// where every key this machine uses is sent, so whoever can edit the file can
// collect them. This CLI writes 0600 inside 0700, so a wider mode was set from
// outside. Windows keeps no such bits.
func private(path string) error {
	st, err := os.Stat(path)
	if err != nil || runtime.GOOS == "windows" {
		return err
	}
	if perm := st.Mode().Perm(); perm&0o077 != 0 {
		return fmt.Errorf("%s is open to other accounts (mode %04o); run `chmod 600 %s`", path, perm, path)
	}
	dir := filepath.Dir(path)
	dst, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if perm := dst.Mode().Perm(); perm&0o022 != 0 {
		return fmt.Errorf("%s is writable by other accounts (mode %04o); run `chmod 700 %s`", dir, perm, dir)
	}
	return nil
}

// SaveConfig writes the config back, readable only by its owner.
//
// It never replaces a file LoadConfig could not read: init carries on without
// one, and the next login or setting saved over it would lose every key in it.
func SaveConfig(cfg Config) error {
	return saveConfig(cfg, whenFree)
}

// saveConfig writes cfg using attempt for the file read and final rename.
// Explicit changes retry briefly on Windows while another process holds the
// file; best-effort stamps pass a single attempt so a read-only file never
// stalls every lookup.
func saveConfig(cfg Config, attempt func(func() error) error) error {
	path, err := ConfigPath()
	if err != nil {
		return err
	}
	if _, err := readConfigFile(path, attempt); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("nothing was saved: %w", err)
	}
	cfg.Version = configVersion
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	// Written to a file of its own and renamed, so an interrupted write cannot
	// leave a truncated file - which here means losing every stored key - and
	// two processes saving at once cannot interleave into one. CreateTemp makes
	// it 0600.
	tmp, err := os.CreateTemp(filepath.Dir(path), "config-*.tmp")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = attempt(func() error { return os.Rename(tmp.Name(), path) })
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// SessionNames are the stored sessions, sorted.
func (c Config) SessionNames() []string {
	names := make([]string, 0, len(c.Sessions))
	for name := range c.Sessions {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// ActiveSession is the session in use, or nil when running unauthenticated.
//
// Precedence is --session, then VPNDETECTION_SESSION, then whatever the config
// says is active. The flag wins so a one-off command can borrow another
// credential without changing anything on disk.
func (c Config) ActiveSession() *Session {
	name := c.ActiveSessionName()
	if name == "" {
		return nil
	}
	return c.Sessions[name]
}

// ActiveSessionName resolves which session name is in play.
func (c Config) ActiveSessionName() string {
	if fSession != "" {
		return fSession
	}
	if env := os.Getenv("VPNDETECTION_SESSION"); env != "" {
		return env
	}
	return c.Active
}

// ResolveKey is the API key to present, and where it came from.
//
// The order is deliberate: an explicit flag, --key or --session, beats the
// environment, which beats stored state, and no key at all is a valid answer
// rather than an error - a lookup needs none. A command that genuinely requires
// one says so itself, with a message naming how to get one.
//
// A key given for one run is trimmed, as login trims what it stores: it goes
// out as a header value, and the CR a key file saved on Windows leaves behind
// fails as a network error, retried, rather than as a bad key.
func (c Config) ResolveKey() (key string, source string) {
	if key := strings.TrimSpace(fKey); key != "" {
		return key, "--key"
	}
	if s := c.Sessions[fSession]; s != nil && s.Key != "" {
		return s.Key, "session " + fSession
	}
	if key := strings.TrimSpace(os.Getenv("VPNDETECTION_API_KEY")); key != "" {
		return key, "VPNDETECTION_API_KEY"
	}
	if s := c.ActiveSession(); s != nil && s.Key != "" {
		return s.Key, "session " + c.ActiveSessionName()
	}
	return "", "unauthenticated"
}

// checkNamedSession refuses a --session that names nothing stored, which would
// otherwise look up on another credential, or on none, without a word. --key
// needs no session: `login --key` names the one it is about to store.
func (c Config) checkNamedSession() error {
	if fSession == "" || c.Sessions[fSession] != nil || strings.TrimSpace(fKey) != "" {
		return nil
	}
	return fmt.Errorf("no session named %q; `%s session list` shows what there is", fSession, progBase)
}

// ResolveBaseURL is the API a lookup goes to. An empty string means the SDK
// default.
//
// The active session's API is only for its own key, never for one from --key or
// the environment, which would hand that key to another host. A session
// --session names lends its API to any key, since both were asked for by name.
func (c Config) ResolveBaseURL() string {
	name := c.ActiveSessionName()
	if key, _ := c.ResolveKey(); key != "" && (c.Sessions[name] == nil || c.Sessions[name].Key != key) {
		name = fSession
	}
	return c.sessionBaseURL(name)
}

// sessionBaseURL is the API the named session's key is used at, whatever key
// this run has: where to sign in to it, and to check a key it is to hold. The
// environment beats a session's own API as it beats its key, unless --session
// named it.
func (c Config) sessionBaseURL(name string) string {
	if fBaseURL != "" {
		return fBaseURL
	}
	own := ""
	if s := c.Sessions[name]; s != nil {
		own = s.BaseURL
	}
	if env := os.Getenv("VPNDETECTION_BASE_URL"); env != "" && (fSession == "" || own == "") {
		return env
	}
	return own
}

// touchSession records that the active session's key is in use, for the LAST
// USED column of `session list`. Best effort and at most once a minute, the
// resolution `since` prints: it must never fail a command, nor rewrite the
// credential file on every lookup of a script, nor wait on a read-only config
// file on Windows. Both are judged by the file as it is now rather than by
// gConfig, so a session another terminal stored since this process started
// survives, and parallel runs stop at the first stamp.
func touchSession(key string) {
	if key == "" {
		return
	}
	path, err := ConfigPath()
	if err != nil {
		return
	}
	once := func(do func() error) error { return do() }
	cfg, err := readConfigFile(path, once)
	if err != nil {
		return
	}
	s := cfg.Sessions[gConfig.ActiveSessionName()]
	if s == nil || s.Key != key || time.Since(s.LastUsed) < time.Minute {
		return
	}
	s.LastUsed = time.Now()
	_ = saveConfig(cfg, once)
}

// withoutLogin is an API base URL safe to print on screen. Any user and
// password are dropped, and a value that does not parse as a URL with a host,
// or carries an @ or %40 outside a user and password (as a password with a bare
// /, ? or # can leave behind), is hidden whole so no part of a password reaches
// a log.
func withoutLogin(raw string) string {
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "[redacted]"
	}
	if !holdsAt(raw) {
		return raw
	}
	if parsed.User == nil {
		return "[redacted]"
	}
	parsed.User = nil
	if shown := parsed.String(); !holdsAt(shown) {
		return shown
	}
	return "[redacted]"
}

func holdsAt(text string) bool {
	return strings.Contains(text, "@") || strings.Contains(text, "%40")
}

// keyFingerprint identifies a key without storing or showing it.
//
// Used to scope the cache and to show which credential is in play. Truncated
// because it is an identifier, not a digest anyone verifies.
func keyFingerprint(key string) string {
	if key == "" {
		return "none"
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])[:12]
}

// maskKey shows enough of a key to recognize it and not enough to use it.
func maskKey(key string) string {
	if key == "" {
		return ""
	}
	if len(key) <= 8 {
		return strings.Repeat("*", len(key))
	}
	return key[:4] + strings.Repeat("*", len(key)-8) + key[len(key)-4:]
}

// cacheTTL is the configured TTL, falling back to the default when the stored
// value is unparseable rather than failing every lookup over it.
func (c Config) cacheTTL() time.Duration {
	if c.CacheTTL != "" {
		if d, err := time.ParseDuration(c.CacheTTL); err == nil && d > 0 {
			return d
		}
	}
	d, _ := time.ParseDuration(defaultCacheTTL)
	return d
}
