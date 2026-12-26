package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/spf13/pflag"
	vpndetection "github.com/vpndetection-io/sdk-go/v6"
)

// /dev/null is a character device, but not a terminal: a prompt must refuse it
// rather than fail inside the read.
func TestPromptKeyRefusesNullDevice(t *testing.T) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	saved := os.Stdin
	os.Stdin = null
	defer func() { os.Stdin = saved }()

	_, err = promptKey()
	if err == nil || !strings.Contains(err.Error(), "no terminal to prompt on") {
		t.Fatalf("promptKey() with stdin from %s = %v, want the no-terminal refusal", os.DevNull, err)
	}
}

// Login checks a key with a lookup, so a key without the db.download scope is
// stored, and a key the API refuses is not.
func TestLoginChecksAKeyWithALookup(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	var refuse atomic.Bool
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if refuse.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprint(w, `{"error":"invalid API key"}`)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ip": strings.TrimPrefix(r.URL.Path, "/"), "is_vpn": false})
	}))
	t.Cleanup(api.Close)

	isolateConfig(t)
	t.Setenv("VPNDETECTION_API_KEY", "")
	t.Setenv("VPNDETECTION_SESSION", "")
	savedConfig, savedNoCache := gConfig, fNoCache
	t.Cleanup(func() { gConfig, fNoCache = savedConfig, savedNoCache })
	gConfig, fNoCache = NewConfig(), true

	if err := checkKey("k_lookups_only", api.URL); err != nil {
		t.Errorf("a key the lookup took was refused: %v", err)
	}
	refuse.Store(true)
	if err := checkKey("k_refused", api.URL); err == nil || !strings.Contains(err.Error(), "was not accepted") {
		t.Errorf("a key the lookup refused: %v, want it refused", err)
	}
	want := []string{"GET /1.1.1.1 Bearer k_lookups_only", "GET /1.1.1.1 Bearer k_refused"}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(seen, want) {
		t.Errorf("requested %v, want %v", seen, want)
	}
}

// A key the lookup refuses as forbidden is stored when it still lists the
// databases, as one holding db.download but not ip.lookup does. One refused for
// its address fails the listing too, and over plain HTTP the listing is never
// asked, since its host would redirect it to HTTPS and answer.
func TestCheckKeyStoresAKeyThatOnlyDownloads(t *testing.T) {
	const (
		scope    = "API key lacks the ip.lookup scope; add IP lookup to it in the console"
		address  = "source address not allowed for this API key"
		invalid  = "invalid API key"
		overHTTP = "API key sent over plain HTTP; use https://"
		catalog  = `{"databases":[]}`
		refused  = `{"rc":"UNAUTHORIZED"}`
		leftOut  = `{"rc":"IP_NOT_ALLOWED"}`
	)
	cases := []struct {
		name         string
		https        bool
		lookupStatus int
		lookupError  string
		listStatus   int
		listBody     string
		stored       bool
		listed       bool
	}{
		{"db.download without ip.lookup", true, 403, scope, 200, catalog, true, true},
		{"neither scope", true, 403, scope, 401, refused, false, true},
		{"address not allowed", true, 403, address, 403, leftOut, false, true},
		{"invalid key", true, 401, invalid, 200, catalog, false, false},
		{"plain HTTP", false, 403, overHTTP, 200, catalog, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var listed atomic.Bool
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/1.1.1.1":
					w.WriteHeader(c.lookupStatus)
					_, _ = io.WriteString(w, `{"error":"`+c.lookupError+`"}`)
				case "/api/v1/database/list":
					listed.Store(true)
					w.WriteHeader(c.listStatus)
					_, _ = io.WriteString(w, c.listBody)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			})
			var api *httptest.Server
			if c.https {
				api = httptest.NewTLSServer(handler)
				savedTransport := http.DefaultTransport
				http.DefaultTransport = api.Client().Transport
				t.Cleanup(func() { http.DefaultTransport = savedTransport })
			} else {
				api = httptest.NewServer(handler)
			}
			t.Cleanup(api.Close)

			isolateConfig(t)
			t.Setenv("VPNDETECTION_API_KEY", "")
			t.Setenv("VPNDETECTION_BASE_URL", "")
			t.Setenv("VPNDETECTION_SESSION", "")
			savedConfig, savedNoCache, savedRetries, savedStderr := gConfig, fNoCache, fRetries, os.Stderr
			t.Cleanup(func() {
				gConfig, fNoCache, fRetries, os.Stderr = savedConfig, savedNoCache, savedRetries, savedStderr
			})
			gConfig, fNoCache, fRetries = NewConfig(), true, 0
			stderr, err := os.CreateTemp(t.TempDir(), "stderr")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = stderr.Close() })
			os.Stderr = stderr

			err = checkKey("k-test", api.URL)
			os.Stderr = savedStderr
			warned, readErr := os.ReadFile(stderr.Name())
			if readErr != nil {
				t.Fatal(readErr)
			}

			if listed.Load() != c.listed {
				t.Errorf("listing requested: %v, want %v", listed.Load(), c.listed)
			}
			if !c.stored {
				if err == nil || !strings.Contains(err.Error(), "the key was not accepted") ||
					!strings.Contains(err.Error(), c.lookupError) {
					t.Errorf("checkKey = %v, want the lookup's refusal, %q", err, c.lookupError)
				}
				return
			}
			if err != nil {
				t.Fatalf("checkKey = %v, want the key stored", err)
			}
			if got := string(warned); !strings.Contains(got, "cannot look up") || !strings.Contains(got, scope) {
				t.Errorf("warned %q, want it to say the key cannot look up, and the API's reason", got)
			}
		})
	}
}

// A key and a token are stored with the API they came from: logout revokes the token there, and later
// commands send the key there once the environment no longer names it.
func TestASignInIsStoredWithTheAPIItUsed(t *testing.T) {
	const own = "https://own.example.com"
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/oauth/device_authorization" {
			_, _ = io.WriteString(w, `{"device_code":"d","user_code":"U","expires_in":900,"interval":1,`+
				`"verification_uri":"https://example.com/device"}`)
			return
		}
		_, _ = io.WriteString(w, `{"access_token":"a","token_type":"Bearer","expires_in":900,`+
			`"scope":"account.read","refresh_token":"r","mslm:apikey":"handed-over"}`)
	}))
	t.Cleanup(api.Close)
	savedArgs, savedFlags, savedConfig, savedKey := os.Args, pflag.CommandLine, gConfig, fKey
	t.Cleanup(func() { os.Args, pflag.CommandLine, gConfig, fKey = savedArgs, savedFlags, savedConfig, savedKey })
	isolateConfig(t)
	t.Setenv("VPNDETECTION_API_KEY", "")
	t.Setenv("VPNDETECTION_SESSION", "")

	for _, c := range []struct {
		args      []string
		old       string // the session's address before, or none stored when empty
		env, want string
	}{
		{[]string{"login", "--no-browser"}, own, api.URL, api.URL},
		{[]string{"login", "another-key", "--no-check"}, own, api.URL, api.URL},
		{[]string{"login", "another-key", "--no-check"}, own, "", own},
		// Said outright, or the variable set later would take the key and the token to its own API.
		{[]string{"login", "another-key", "--no-check"}, "", "", vpndetection.DefaultBaseURL},
	} {
		t.Setenv("VPNDETECTION_BASE_URL", c.env)
		gConfig = NewConfig()
		if c.old != "" {
			gConfig.Sessions[defaultSession] = &Session{Key: "old", BaseURL: c.old}
		}
		os.Args = append([]string{"vpndetection"}, c.args...)
		pflag.CommandLine = pflag.NewFlagSet("vpndetection", pflag.ContinueOnError)
		if _, err := captureStdout(t, cmdLogin); err != nil {
			t.Fatalf("%v: %v", c.args, err)
		}
		if got := gConfig.Sessions[defaultSession]; got.BaseURL != c.want || got.Key == "old" {
			t.Errorf("%v with VPNDETECTION_BASE_URL=%q stored %+v, want the new key at %s", c.args, c.env, got, c.want)
		}
	}
}

// A sign-in that is replaced or removed ends on the server, as logout ends one: its token is dropped here,
// so nothing could end it afterwards.
func TestAReplacedOrRemovedSignInIsRevoked(t *testing.T) {
	for _, args := range [][]string{
		{"login", "--no-browser"}, {"login", "another-key", "--no-check"}, {"session", "rm", defaultSession},
	} {
		var mu sync.Mutex
		var revoked []string
		api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/oauth/device_authorization":
				_, _ = io.WriteString(w, `{"device_code":"d","user_code":"U","expires_in":900,"interval":1,`+
					`"verification_uri":"https://example.com/device"}`)
			case "/oauth/token":
				_, _ = io.WriteString(w, `{"access_token":"a","token_type":"Bearer","expires_in":900,`+
					`"scope":"account.read","refresh_token":"new-token","mslm:apikey":"handed-over"}`)
			case "/oauth/revoke":
				mu.Lock()
				defer mu.Unlock()
				revoked = append(revoked, r.FormValue("token"))
			}
		}))
		t.Cleanup(api.Close)
		savedArgs, savedFlags, savedConfig := os.Args, pflag.CommandLine, gConfig
		t.Cleanup(func() { os.Args, pflag.CommandLine, gConfig = savedArgs, savedFlags, savedConfig })
		isolateConfig(t)
		t.Setenv("VPNDETECTION_API_KEY", "")
		t.Setenv("VPNDETECTION_SESSION", "")
		t.Setenv("VPNDETECTION_BASE_URL", "")

		gConfig = NewConfig()
		gConfig.Sessions[defaultSession] = &Session{Key: "old", BaseURL: api.URL, RefreshToken: "old-token"}
		os.Args = append([]string{"vpndetection"}, args...)
		pflag.CommandLine = pflag.NewFlagSet("vpndetection", pflag.ContinueOnError)
		run := cmdLogin
		if args[0] == "session" {
			run = cmdSession
		}
		if _, err := captureStdout(t, run); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if want := []string{"old-token"}; !reflect.DeepEqual(revoked, want) {
			t.Errorf("%v revoked %v, want %v", args, revoked, want)
		}
	}
}

// Signing out sends each session's token to the deployment that issued it, and to no other, whatever
// key and API this run would look up with, a --base-url among them.
func TestLogoutRevokesEachSessionAtItsOwnAPI(t *testing.T) {
	var mu sync.Mutex
	revoked := map[string][]string{}
	server := func(name string) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			revoked[name] = append(revoked[name], r.FormValue("token"))
		}))
		t.Cleanup(s.Close)
		return s.URL
	}
	isolateConfig(t)
	t.Setenv("VPNDETECTION_API_KEY", "another")
	t.Setenv("VPNDETECTION_BASE_URL", server("environment"))
	t.Setenv("VPNDETECTION_SESSION", "")
	savedConfig, savedRetries, savedBaseURL := gConfig, fRetries, fBaseURL
	t.Cleanup(func() { gConfig, fRetries, fBaseURL = savedConfig, savedRetries, savedBaseURL })
	// As in a new `login --base-url` over an old sign-in, whose token is not that API's.
	gConfig, fRetries, fBaseURL = NewConfig(), 0, server("--base-url")

	for _, s := range []*Session{
		{Key: "a", RefreshToken: "token-a", BaseURL: server("a")},
		{Key: "b", RefreshToken: "token-b", BaseURL: server("b")},
		{Key: "c", RefreshToken: "token-c"},
	} {
		revokeSession(s)
	}
	want := map[string][]string{"a": {"token-a"}, "b": {"token-b"}, "environment": {"token-c"}}
	if !reflect.DeepEqual(revoked, want) {
		t.Errorf("revoked %v, want %v", revoked, want)
	}
}

// hostRecorder answers every lookup and keeps the host each request was sent to.
type hostRecorder struct{ hosts []string }

func (h *hostRecorder) RoundTrip(r *http.Request) (*http.Response, error) {
	h.hosts = append(h.hosts, r.URL.Host)
	answer := `{"ip":"1.1.1.1","is_vpn":false}`
	if r.URL.Path == "/batch" {
		answer = `{"results":{"1.1.1.1":` + answer + `},"errors":{}}`
	}
	return &http.Response{
		StatusCode: http.StatusOK, Request: r,
		Header: http.Header{"Content-Type": {"application/json"}},
		Body:   io.NopCloser(strings.NewReader(answer)),
	}, nil
}

// A key another session holds too is still checked at the API it is being stored with, and a session name
// that --key is used with is said to be unknown, except by the login that makes it.
func TestAKeyGoesToTheAPIItsSessionNames(t *testing.T) {
	savedArgs, savedFlags, savedConfig := os.Args, pflag.CommandLine, gConfig
	savedKey, savedSession, savedNoCache, savedTransport := fKey, fSession, fNoCache, http.DefaultTransport
	t.Cleanup(func() {
		os.Args, pflag.CommandLine, gConfig = savedArgs, savedFlags, savedConfig
		fKey, fSession, fNoCache, http.DefaultTransport = savedKey, savedSession, savedNoCache, savedTransport
	})
	api := strings.TrimPrefix(vpndetection.DefaultBaseURL, "https://")
	for _, c := range []struct {
		name   string
		args   []string
		run    func() error
		host   string
		warned bool
	}{
		{"login with a key acme holds", []string{"login", "k"}, cmdLogin, api, false},
		{"login to a new session", []string{"login", "k", "--session", "new"}, cmdLogin, api, false},
		{"a known session", []string{"1.1.1.1", "--key", "other", "--session", "acme"}, cmdDefault, "acme.example.com", false},
		{"a misspelled one", []string{"1.1.1.1", "--key", "other", "--session", "acmee"}, cmdDefault, api, true},
	} {
		isolateConfig(t)
		t.Setenv("VPNDETECTION_API_KEY", "")
		t.Setenv("VPNDETECTION_SESSION", "")
		t.Setenv("VPNDETECTION_BASE_URL", "")
		gConfig = NewConfig()
		gConfig.CacheEnabled = false
		gConfig.Sessions["acme"] = &Session{Key: "k", BaseURL: "https://acme.example.com"}
		gConfig.Active = "acme"
		seen := &hostRecorder{}
		http.DefaultTransport = seen
		os.Args = append([]string{"vpndetection"}, c.args...)
		pflag.CommandLine = pflag.NewFlagSet("vpndetection", pflag.ContinueOnError)

		var err error
		file, _ := captureFile(t, &os.Stderr, func() error {
			_, err = captureStdout(t, c.run)
			return err
		})
		stderr, readErr := io.ReadAll(file)
		if err != nil || readErr != nil {
			t.Fatalf("%s: %v, %v", c.name, err, readErr)
		}
		if want := []string{c.host}; !reflect.DeepEqual(seen.hosts, want) {
			t.Errorf("%s: asked %v, want %v", c.name, seen.hosts, want)
		}
		if got := strings.Contains(string(stderr), `no session named "acmee"`); got != c.warned {
			t.Errorf("%s: standard error was %q; warned of the session: %v, want %v", c.name, stderr, got, c.warned)
		}
	}
}
