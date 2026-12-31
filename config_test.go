package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/pflag"
)

// The order is --key, then the environment, then the active session, then
// nothing - and "nothing" is a working state rather than an error, because a
// lookup needs no key.
func TestResolveKeyPrecedence(t *testing.T) {
	cfg := NewConfig()
	cfg.Sessions["work"] = &Session{Key: "from-session"}
	cfg.Active = "work"

	reset := func() {
		fKey, fSession = "", ""
		os.Unsetenv("VPNDETECTION_API_KEY")
		os.Unsetenv("VPNDETECTION_SESSION")
	}
	t.Cleanup(reset)

	reset()
	if key, src := cfg.ResolveKey(); key != "from-session" || src != "session work" {
		t.Errorf("stored session: got %q from %q", key, src)
	}

	reset()
	t.Setenv("VPNDETECTION_API_KEY", "from-env")
	if key, src := cfg.ResolveKey(); key != "from-env" || src != "VPNDETECTION_API_KEY" {
		t.Errorf("env beats session: got %q from %q", key, src)
	}

	t.Setenv("VPNDETECTION_SESSION", "work")
	if key, src := cfg.ResolveKey(); key != "from-env" || src != "VPNDETECTION_API_KEY" {
		t.Errorf("env key beats a session named in the environment: got %q from %q", key, src)
	}

	fSession = "work"
	if key, src := cfg.ResolveKey(); key != "from-session" || src != "session work" {
		t.Errorf("--session beats env: got %q from %q", key, src)
	}

	fKey = "from-flag"
	if key, src := cfg.ResolveKey(); key != "from-flag" || src != "--key" {
		t.Errorf("--key beats --session and env: got %q from %q", key, src)
	}

	reset()
	empty := NewConfig()
	if key, src := empty.ResolveKey(); key != "" || src != "unauthenticated" {
		t.Errorf("no credential: got %q from %q", key, src)
	}
}

// A mistyped --session would otherwise look up on whatever else is at hand, the
// environment's key or none, while `login --key` names a session yet to exist.
func TestASessionNamedButNotStoredIsRefused(t *testing.T) {
	isolateConfig(t)
	t.Setenv("VPNDETECTION_API_KEY", "from-env")
	saved := gConfig
	t.Cleanup(func() { gConfig, fKey, fSession = saved, "", "" })
	gConfig = NewConfig()
	gConfig.CacheEnabled = false
	gConfig.Sessions["work"] = &Session{Key: "from-session"}

	for _, c := range []struct {
		session, key string
		refused      bool
	}{
		{"", "", false}, {"work", "", false}, {"wrok", "", true}, {"new", "from-flag", false},
	} {
		fSession, fKey = c.session, c.key
		client, err := NewClient()
		if (err != nil) != c.refused {
			t.Errorf("--session %q --key %q: got error %v, want one: %v", c.session, c.key, err, c.refused)
		}
		if client != nil {
			client.Close()
		}
	}
}

// A key given for one run arrives the way a shell hands it over, and the CR a
// key file saved on Windows leaves on the end must not reach the header.
func TestResolveKeyTrimsWhatARunIsGiven(t *testing.T) {
	t.Cleanup(func() { fKey = "" })
	cfg := NewConfig()

	fKey = ""
	t.Setenv("VPNDETECTION_API_KEY", "mk_from_env\r\n")
	if key, _ := cfg.ResolveKey(); key != "mk_from_env" {
		t.Errorf("from the environment: got %q", key)
	}
	fKey = " mk_from_flag\r"
	if key, _ := cfg.ResolveKey(); key != "mk_from_flag" {
		t.Errorf("from --key: got %q", key)
	}
	// Whitespace alone is no key, so the next source answers.
	fKey = " "
	if key, src := cfg.ResolveKey(); key != "mk_from_env" || src != "VPNDETECTION_API_KEY" {
		t.Errorf("a blank --key: got %q from %q", key, src)
	}
}

func TestResolveSessionPrecedence(t *testing.T) {
	cfg := NewConfig()
	cfg.Sessions["a"] = &Session{Key: "ka"}
	cfg.Sessions["b"] = &Session{Key: "kb"}
	cfg.Active = "a"

	t.Cleanup(func() { fSession = "" })

	fSession = ""
	if got := cfg.ActiveSessionName(); got != "a" {
		t.Errorf("config: got %q", got)
	}
	t.Setenv("VPNDETECTION_SESSION", "b")
	if got := cfg.ActiveSessionName(); got != "b" {
		t.Errorf("env beats config: got %q", got)
	}
	fSession = "a"
	if got := cfg.ActiveSessionName(); got != "a" {
		t.Errorf("flag beats env: got %q", got)
	}
}

// The base URL comes from the SESSION, which is what lets a credential for
// another deployment sit beside a production one without a flag on every
// command.
func TestResolveBaseURL(t *testing.T) {
	const alt, env, flag = "https://api.example.com", "https://environment.example", "https://elsewhere.example"
	cfg := NewConfig()
	cfg.Sessions["alt"] = &Session{Key: "k", BaseURL: alt}
	cfg.Sessions["bare"] = &Session{Key: "b"}
	cfg.Active = "alt"
	t.Setenv("VPNDETECTION_SESSION", "")
	t.Cleanup(func() { fBaseURL, fSession, fKey = "", "", "" })

	for _, c := range []struct {
		name, flag, env, session, key, envKey string
		lookup, signIn                        string // signIn is the session alt's own, whatever the key
	}{
		{"the active session", "", "", "", "", "", alt, alt},
		{"its own key, given again", "", "", "", "k", "", alt, alt},
		{"another key from the environment", "", "", "", "", "other", "", alt},
		{"another key from --key", "", "", "", "other", "", "", alt},
		{"the environment's API", "", env, "", "", "", env, env},
		{"the environment's API and key", "", env, "", "", "other", env, env},
		{"--session beats the environment", "", env, "alt", "", "other", alt, alt},
		{"--session with --key, both by name", "", env, "alt", "other", "", alt, alt},
		{"--session with no API of its own", "", env, "bare", "", "", env, alt},
		{"--base-url beats all", flag, env, "alt", "", "", flag, flag},
	} {
		fBaseURL, fSession, fKey = c.flag, c.session, c.key
		t.Setenv("VPNDETECTION_BASE_URL", c.env)
		t.Setenv("VPNDETECTION_API_KEY", c.envKey)
		if got := cfg.ResolveBaseURL(); got != c.lookup {
			t.Errorf("%s: a lookup goes to %q, want %q", c.name, got, c.lookup)
		}
		if got := cfg.sessionBaseURL("alt"); got != c.signIn {
			t.Errorf("%s: signing in goes to %q, want %q", c.name, got, c.signIn)
		}
	}
}

// A config file is written 0600 and its directory 0700, because it holds API
// keys in plain text.
func TestConfigFilePermissions(t *testing.T) {
	isolateConfig(t)

	cfg := NewConfig()
	cfg.Sessions["a"] = &Session{Key: "secret", Created: time.Now()}
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}

	path, err := ConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such permissions: a user's folder is theirs alone")
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Errorf("config file is %o, want 600", perm)
	}
	confDir, _ := ConfigDir()
	dst, err := os.Stat(confDir)
	if err != nil {
		t.Fatal(err)
	}
	if perm := dst.Mode().Perm(); perm != 0o700 {
		t.Errorf("config dir is %o, want 700", perm)
	}
}

// A config file that cannot be parsed must NOT be replaced with a default one:
// it holds credentials that cannot be recovered from anywhere else.
func TestLoadConfigRefusesToClobberGarbage(t *testing.T) {
	isolateConfig(t)
	path, err := ConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(); err == nil {
		t.Fatal("expected an error rather than a silent overwrite")
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "{not json" {
		t.Errorf("the file was rewritten: %q", body)
	}
}

// A save after a load that failed must not write over the file the load could
// not read: init carries on with an empty config, and the first login or
// setting saved from it would otherwise replace every stored key with its own.
func TestSaveConfigKeepsAFileItCannotRead(t *testing.T) {
	isolateConfig(t)
	path, err := ConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	const stored = `{"sessions": {"work": {"key": "mk_work"},}}`
	if err := os.WriteFile(path, []byte(stored), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := NewConfig()
	cfg.Sessions["other"] = &Session{Key: "mk_other"}
	if err := SaveConfig(cfg); err == nil {
		t.Fatal("saved over a config that does not parse")
	}
	if body, _ := os.ReadFile(path); string(body) != stored {
		t.Errorf("the file was rewritten: %q", body)
	}
}

// A config another account can open is refused, as ssh refuses a private key:
// a session's base URL is where every key on this machine is sent, so whoever
// can edit the file can collect them, and whoever can write its directory can
// replace it.
func TestLoadConfigRefusesWhatOthersCanOpen(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows keeps no permission bits to read")
	}
	for _, tt := range []struct {
		name          string
		file, dir     os.FileMode
		wantRefusedOn string
	}{
		{"a file others can read", 0o644, 0o700, "chmod 600"},
		{"a file others can write", 0o622, 0o700, "chmod 600"},
		{"a directory others can write", 0o600, 0o777, "chmod 700"},
		{"a directory its group can write", 0o600, 0o770, "chmod 700"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolateConfig(t)
			if err := SaveConfig(NewConfig()); err != nil {
				t.Fatal(err)
			}
			path, _ := ConfigPath()
			if err := os.Chmod(path, tt.file); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(filepath.Dir(path), tt.dir); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(filepath.Dir(path), 0o700) })
			if _, err := LoadConfig(); err == nil || !strings.Contains(err.Error(), tt.wantRefusedOn) {
				t.Errorf("LoadConfig() = %v, want a refusal naming %q", err, tt.wantRefusedOn)
			}
			if err := SaveConfig(NewConfig()); err == nil {
				t.Error("SaveConfig wrote into a config it refuses to read")
			}
		})
	}
}

// The fingerprint is what partitions the cache, so its width is load-bearing:
// two keys whose fingerprints collide share a bucket, and one is then served
// the other's answer under a plan that need not carry the same fields.
// cache_test.go pins only that two sampled keys differ, which a narrower
// truncation would still satisfy.
func TestKeyFingerprint(t *testing.T) {
	const width = 12
	const key = "mk_1234567890abcd"

	if got := keyFingerprint(""); got != "none" {
		t.Errorf("keyFingerprint(%q) = %q, want %q", "", got, "none")
	}

	fp := keyFingerprint(key)
	if len(fp) != width {
		t.Errorf("fingerprint %q is %d chars, want %d: narrower collides sooner", fp, len(fp), width)
	}
	if strings.Trim(fp, "0123456789abcdef") != "" {
		t.Errorf("fingerprint %q is not lowercase hex", fp)
	}
	if keyFingerprint(key) != fp {
		t.Error("the fingerprint is not stable for one key, so the cache never hits")
	}
	if strings.Contains(fp, key) {
		t.Errorf("the fingerprint leaks the key: %q", fp)
	}
}

func TestMaskKey(t *testing.T) {
	cases := map[string]string{
		"":                  "",
		"abc":               "***",
		"abcdefgh":          "********",
		"mk_1234567890abcd": "mk_1*********abcd",
	}
	for in, want := range cases {
		if got := maskKey(in); got != want {
			t.Errorf("maskKey(%q) = %q, want %q", in, got, want)
		}
	}
	// Whatever it shows, it must never be the key itself.
	if maskKey("mk_1234567890abcd") == "mk_1234567890abcd" {
		t.Error("the key leaked through the mask")
	}
}

// LAST USED in `session list` is only as good as the stamp NewClient leaves: a
// key given for one run is not the session's use, the stamp goes into the file
// as it is now rather than over whatever another terminal saved since this
// process read it, and it is written at most once a minute.
func TestNewClientStampsTheSessionItUses(t *testing.T) {
	isolateConfig(t)
	t.Setenv("VPNDETECTION_API_KEY", "")
	t.Setenv("VPNDETECTION_SESSION", "")
	savedConfig, savedKey, savedSession := gConfig, fKey, fSession
	t.Cleanup(func() { gConfig, fKey, fSession = savedConfig, savedKey, savedSession })
	fSession = ""

	gConfig = NewConfig()
	gConfig.CacheEnabled = false
	gConfig.Sessions["work"] = &Session{Key: "key-work", Created: time.Now()}
	gConfig.Active = "work"
	if err := SaveConfig(gConfig); err != nil {
		t.Fatal(err)
	}

	use := func(key string) {
		t.Helper()
		fKey = key
		client, err := NewClient()
		if err != nil {
			t.Fatal(err)
		}
		client.Close()
	}
	load := func() Config {
		t.Helper()
		cfg, err := LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}

	use("key-other")
	if got := load().Sessions["work"].LastUsed; !got.IsZero() {
		t.Errorf("a key given for one run was recorded as the session's use: %v", got)
	}

	// Another terminal stores a session after this process read the file.
	onDisk := load()
	onDisk.Sessions["acme"] = &Session{Key: "key-acme", Created: time.Now()}
	if err := SaveConfig(onDisk); err != nil {
		t.Fatal(err)
	}

	use("")
	after := load()
	if got := after.Sessions["work"].LastUsed; time.Since(got) > time.Minute {
		t.Errorf("using the session's own key did not stamp it: %v", got)
	}
	if after.Sessions["acme"] == nil {
		t.Error("the stamp wrote this process's stale copy over a session stored since")
	}

	// A second use inside the minute leaves the file alone.
	use("")
	if got := load().Sessions["work"].LastUsed; !got.Equal(after.Sessions["work"].LastUsed) {
		t.Errorf("a second use inside the minute rewrote the stamp: %v, then %v",
			after.Sessions["work"].LastUsed, got)
	}
}

// Two saves at once must leave one of them, never a mix: with a single shared
// temp file, one save renames the other's half-written copy into place, or
// finds it already gone. Nor may a command that starts meanwhile fail to read it.
func TestSaveConfigConcurrently(t *testing.T) {
	isolateConfig(t)
	cfg := NewConfig()
	cfg.Sessions["work"] = &Session{Key: "key-work"}

	var wg sync.WaitGroup
	errs := make(chan error, 16*5*2)
	for range 16 {
		wg.Go(func() {
			for range 5 {
				errs <- SaveConfig(cfg)
				_, err := LoadConfig()
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got, err := LoadConfig(); err != nil || got.Sessions["work"] == nil {
		t.Fatalf("after concurrent saves: sessions %v, err %v", got.Sessions, err)
	}
}

// An API base URL carrying a user and password must never reach the terminal or
// a CI log, whether printed by the unknown-session warning, whoami, or session
// commands.
func TestBaseURLPasswordIsNeverPrinted(t *testing.T) {
	isolateConfig(t)
	savedArgs, savedFlags, savedConfig := os.Args, pflag.CommandLine, gConfig
	savedKey, savedSession, savedBaseURL, savedNoCache := fKey, fSession, fBaseURL, fNoCache
	t.Cleanup(func() {
		os.Args, pflag.CommandLine, gConfig = savedArgs, savedFlags, savedConfig
		fKey, fSession, fBaseURL, fNoCache = savedKey, savedSession, savedBaseURL, savedNoCache
	})

	const raw = "https://user:hunter2@127.0.0.1:9"
	const clean = "https://127.0.0.1:9"

	t.Setenv("VPNDETECTION_API_KEY", "")
	t.Setenv("VPNDETECTION_SESSION", "")
	t.Setenv("VPNDETECTION_BASE_URL", raw)
	gConfig = NewConfig()
	gConfig.CacheEnabled = false
	fKey, fSession, fBaseURL = "k", "typo", ""

	stderr, err := printedTo(t, &os.Stderr, func() error {
		c, err := NewClient()
		if c != nil {
			c.Close()
		}
		return err
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if !strings.Contains(stderr, clean) || strings.Contains(stderr, "hunter2") || strings.Contains(stderr, "user:") {
		t.Errorf("unknown-session warning was %q, want %q without credentials", stderr, clean)
	}

	gConfig = NewConfig()
	gConfig.Sessions["work"] = &Session{Key: "k_test_0123456789", BaseURL: raw, Created: time.Now()}
	gConfig.Active = "work"
	fKey, fSession, fBaseURL = "", "", ""

	for name, fn := range map[string]func() error{
		"session show": func() error { return sessionShow("work") },
		"session list": sessionList,
	} {
		out, err := printedTo(t, &os.Stdout, fn)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(out, clean) || strings.Contains(out, "hunter2") || strings.Contains(out, "user:") {
			t.Errorf("%s printed %q, want %q without credentials", name, out, clean)
		}
	}

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"org_id":"f32191d0-ef02-450e-a505-eb5814c35cab",`+
			`"apikey":{"id":"10c2b437-3aa2-4a63-bd17-8e7c8c7f0def","expires":null,"allowed_cidrs":[]},`+
			`"plan":{"key":"free","name":"Free","tier":"free"},`+
			`"usage":{"requests":1,"quota":100,"hard_limit":100,`+
			`"window_start":"2026-11-11T00:00:00Z","window_end":"2099-11-12T00:00:00Z"}}`)
	}))
	t.Cleanup(api.Close)

	withCreds := strings.Replace(api.URL, "http://", "http://user:hunter2@", 1)
	t.Setenv("VPNDETECTION_API_KEY", "k_test_0123456789abcdef")
	t.Setenv("VPNDETECTION_BASE_URL", withCreds)
	os.Args = []string{"vpndetection", "whoami"}
	pflag.CommandLine = pflag.NewFlagSet("vpndetection", pflag.ContinueOnError)
	gConfig = NewConfig()
	gConfig.CacheEnabled = false

	out, err := printedTo(t, &os.Stdout, cmdWhoami)
	if err != nil {
		t.Fatalf("whoami: %v", err)
	}
	if !strings.Contains(out, "api          "+api.URL) ||
		strings.Contains(out, "hunter2") || strings.Contains(out, "user:") {
		t.Errorf("whoami printed %q, want %q without credentials", out, api.URL)
	}
}

// touchSession is best-effort and runs on every lookup, so a read-only config
// file must fail fast rather than stalling two seconds in Windows's rename retry.
func TestTouchSessionDoesNotWaitOnAReadOnlyConfig(t *testing.T) {
	isolateConfig(t)
	t.Setenv("VPNDETECTION_API_KEY", "")
	t.Setenv("VPNDETECTION_SESSION", "")
	savedConfig, savedSession := gConfig, fSession
	t.Cleanup(func() { gConfig, fSession = savedConfig, savedSession })
	fSession = ""

	gConfig = NewConfig()
	gConfig.Sessions["work"] = &Session{Key: "key-work", Created: time.Now()}
	gConfig.Active = "work"
	if err := SaveConfig(gConfig); err != nil {
		t.Fatal(err)
	}
	path, err := ConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	start := time.Now()
	touchSession("key-work")
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Errorf("touchSession took %v on a read-only config, want a single attempt without retrying", elapsed)
	}
}

func TestWithoutLogin(t *testing.T) {
	for _, c := range []struct {
		raw, want string
	}{
		{"", ""},
		{"https://api.vpndetection.io", "https://api.vpndetection.io"},
		{"https://api.example.com/v1", "https://api.example.com/v1"},
		{"https://user:hunter2@127.0.0.1:9", "https://127.0.0.1:9"},
		{"https://user@127.0.0.1:9", "https://127.0.0.1:9"},
		{"https://user:p%40ss@127.0.0.1:9", "https://127.0.0.1:9"},
		// Malformed or ambiguous forms that can still hold a password are hidden whole.
		{"https://user:hunter2", "[redacted]"},
		{"https://user:hunter2%40api.example.com", "[redacted]"},
		{"https://alice:12/hunter2%40host", "[redacted]"},
		{"https://user:p@hunter2/x@127.0.0.1:9", "[redacted]"},
		{"https://user:p@hunter2?x=1@127.0.0.1:9", "[redacted]"},
		{"https://user:p@hunter2#x@127.0.0.1:9", "[redacted]"},
		{"https://user:1234/hunter2@127.0.0.1:9", "[redacted]"},
	} {
		got := withoutLogin(c.raw)
		if got != c.want {
			t.Errorf("withoutLogin(%q) = %q, want %q", c.raw, got, c.want)
		}
		if strings.Contains(got, "hunter2") {
			t.Errorf("withoutLogin(%q) leaked password: %q", c.raw, got)
		}
	}
}
