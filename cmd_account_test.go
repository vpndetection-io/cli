package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const alertID = "0b0f2a56-4c37-4d5c-9a0e-0d3a5f6f4c11"

var madeKey = map[string]any{
	"rc": "SUCCESS", "id": "10c2b437-3aa2-4a63-bd17-8e7c8c7f0def", "key": "k-new-secret", "name": "web",
}

// With nobody to ask, a change that was not told --yes sends nothing.
func TestAccountChangesNothingUnasked(t *testing.T) {
	for _, args := range [][]string{
		{"usage", "add-alert", "90"},
		{"usage", "update-alert", alertID, "80"},
		{"usage", "delete-alert", alertID},
		{"key", "add", "--name", "web", "--scope", "ip.lookup"},
		{"key", "rotate"},
		{"key", "revoke"},
	} {
		_, stderr, changes := runAccount(t, answerWith(http.StatusOK, madeKey), nil, args...)
		if len(changes) != 0 || !strings.Contains(stderr, "--yes") {
			t.Errorf("%v: sent %q, said %q", args, changes, stderr)
		}
	}
}

func TestAccountSendsWhatWasTyped(t *testing.T) {
	alert := map[string]any{"rc": "SUCCESS", "alert": map[string]any{
		"id": alertID, "threshold_pct": 80, "name": "", "label": "80%",
		"created": "2026-12-29T08:00:00Z", "updated": "2026-12-29T08:00:00Z",
	}}
	for _, c := range []struct {
		answer map[string]any
		args   []string
		want   string
	}{
		{alert, []string{"usage", "add-alert", "80%"}, `POST /api/v1/iam/usage/alerts {"threshold_pct":80}`},
		// An empty name removes it, so it is sent, and a name not given is not.
		{alert, []string{"usage", "update-alert", alertID, "--name", ""},
			`PUT /api/v1/iam/usage/alerts/` + alertID + ` {"name":""}`},
		{alert, []string{"usage", "update-alert", alertID, "80"},
			`PUT /api/v1/iam/usage/alerts/` + alertID + ` {"threshold_pct":80}`},
		{madeKey, []string{"key", "add", "--name", "web", "--scope", "ip.lookup,db.download", "--from", "203.0.113.0/24",
			"--expires", "2027-04-01"},
			`POST /api/v1/iam/apikeys {"name":"web","allowed_scopes":["ip.lookup","db.download"],` +
				`"allowed_cidrs":["203.0.113.0/24"],"expires":"2027-04-01T00:00:00Z"}`},
	} {
		_, stderr, changes := runAccount(t, answerWith(http.StatusOK, c.answer), nil, append(c.args, "--yes")...)
		if len(changes) != 1 || changes[0] != c.want {
			t.Errorf("%v: sent %q, want %q\n%s", c.args, changes, c.want, stderr)
		}
	}
}

// The new secret goes to the file or to standard output, never both, and an
// existing file is refused before a key is made or replaced.
func TestKeyFileHoldsTheSecret(t *testing.T) {
	ok := answerWith(http.StatusOK, madeKey)
	for _, args := range [][]string{
		{"key", "rotate", "--yes"},
		{"key", "rotate", "--yes", "--json"},
		{"key", "add", "--name", "web", "--scope", "ip.lookup", "--yes"},
	} {
		if stdout, _, _ := runAccount(t, ok, nil, args...); !strings.Contains(stdout, "k-new-secret") {
			t.Errorf("%v printed %q, want the secret", args, stdout)
		}
		file := filepath.Join(t.TempDir(), "key")
		stdout, stderr, _ := runAccount(t, ok, nil, append(args, "--key-file", file)...)
		if strings.Contains(stdout+stderr, "k-new-secret") {
			t.Errorf("%v with a file printed the secret: %q %q", args, stdout, stderr)
		}
		if body, err := os.ReadFile(file); err != nil || string(body) != "k-new-secret\n" {
			t.Errorf("%v: the file holds %q, err %v", args, body, err)
		}
		if _, _, changes := runAccount(t, ok, nil, append(args, "--key-file", file)...); len(changes) != 0 {
			t.Errorf("%v over an existing file sent %q", args, changes)
		}
	}
	// A refusal leaves no empty file behind.
	file := filepath.Join(t.TempDir(), "key")
	runAccount(t, answerWith(http.StatusForbidden, map[string]any{"rc": "EXCEEDS_KEY"}), nil,
		"key", "rotate", "--yes", "--key-file", file)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("a refused rotation left %s, err %v", file, err)
	}
}

// Every session that holds the rotated key gets its new secret, and no other.
func TestRotateReplacesTheStoredKey(t *testing.T) {
	isolateConfig(t)
	cfg := NewConfig()
	for name, key := range map[string]string{"laptop": "old", "same": "old", "other": "theirs"} {
		cfg.Sessions[name] = &Session{Key: key, Created: time.Now()}
	}
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	stored, err := replaceStoredKey("old", "new")
	if err != nil || strings.Join(stored, " ") != "laptop same" {
		t.Errorf("stored in %q, err %v", stored, err)
	}
	if cfg, err = LoadConfig(); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"laptop": "new", "same": "new", "other": "theirs"} {
		if got := cfg.Sessions[name].Key; got != want {
			t.Errorf("session %s holds %q, want %q", name, got, want)
		}
	}
}

func TestAccountErrorsNameThePermission(t *testing.T) {
	forbidden := answerWith(http.StatusForbidden, map[string]any{"rc": "FORBIDDEN"})
	for want, args := range map[string][]string{
		"'See usage'":            {"usage", "history"},
		"'Manage usage alerts'":  {"usage", "delete-alert", alertID, "--yes"},
		"'Make narrower keys'":   {"key", "revoke", "--yes"},
		"'Manage database deliv": {"delivery", "list"},
	} {
		if _, stderr, _ := runAccount(t, forbidden, nil, args...); !strings.Contains(stderr, want) {
			t.Errorf("%v: said %q, want %s", args, stderr, want)
		}
	}
	// Another 403 is not about a permission, and its code says what it is about.
	other := answerWith(http.StatusForbidden, map[string]any{"rc": "KEY_OVER_HTTP"})
	if _, stderr, _ := runAccount(t, other, nil, "usage", "history"); strings.Contains(stderr, "permission") {
		t.Errorf("KEY_OVER_HTTP blamed a permission: %q", stderr)
	}
}

// A flag the subcommand would ignore, or one an unset shell variable left empty, lets a change through
// without the limit that was typed.
func TestAccountRefusesAFlagItWouldIgnore(t *testing.T) {
	add := []string{"key", "add", "--name", "web", "--scope", "ip.lookup", "--yes"}
	for want, args := range map[string][]string{
		"takes no --expires":    {"key", "rotate", "--expires", "90d", "--yes"},
		"takes no --database":   {"delivery", "send", destinationID, "--database", "vpn_ip_v1", "--yes"},
		"takes no --since":      {"usage", "alerts", "--since", "7d"},
		"takes no --json (del)": {"delivery", "delete", destinationID, "--yes", "--json"},
		"takes no --json (rsd)": {"delivery", "resend", destinationID, "msg_1", "--yes", "--json"},
		"takes no --json (stp)": {"delivery", "setup", destinationID, "--json"},
		"takes no --json (rev)": {"key", "revoke", "--yes", "--json"},
		"takes no --json (al)":  {"usage", "delete-alert", alertID, "--yes", "--json"},
		"--key is empty":        {"key", "revoke", "--yes", "--key", ""},
		"--session is empty":    {"delivery", "delete", destinationID, "--yes", "--session="},
		"--base-url is empty":   {"delivery", "delete", destinationID, "--yes", "--base-url", ""},
		"plans --key is empty":  {"plans", "--key", ""},
		"--from is empty":       append(add[:len(add):len(add)], "--from", ""),
		"--expires is empty":    append(add[:len(add):len(add)], "--expires="),
		"--key-file is empty":   append(add[:len(add):len(add)], "--key-file", ""),
	} {
		wantText := strings.TrimPrefix(strings.Split(want, " (")[0], "plans ")
		_, stderr, changes := runAccount(t, answerWith(http.StatusOK, madeKey), nil, args...)
		if len(changes) != 0 || !strings.Contains(stderr, wantText) {
			t.Errorf("%v: sent %q, said %q, want %q", args, changes, stderr, wantText)
		}
	}
}

// The general flags may come before any command, as `--nocache db list` does.
func TestAccountTakesTheGeneralFlags(t *testing.T) {
	list := answerWith(http.StatusOK, map[string]any{"rc": "SUCCESS", "alerts": []any{}, "max": 10})
	if stdout, stderr, _ := runAccount(t, list, nil, "--nocache", "--concurrency", "2", "usage", "alerts"); !strings.Contains(stdout, "no alerts") {
		t.Errorf("printed %q, said %q", stdout, stderr)
	}
}

// Every subcommand is one completion knows, which is where checkFlags reads its flags.
func TestCompletionKnowsEveryAccountCommand(t *testing.T) {
	names := map[string][]string{"key": {"add", "rotate", "revoke"}}
	for _, c := range deliveryCommands {
		names["delivery"] = append(names["delivery"], strings.Fields(c.usage)[0])
	}
	for _, c := range usageCommands {
		names["usage"] = append(names["usage"], strings.Fields(c.usage)[0])
	}
	for group, subs := range names {
		for _, sub := range subs {
			if completions.Sub[group].Sub[sub] == nil {
				t.Errorf("completion does not know `%s %s`", group, sub)
			}
		}
	}
}

// Once the old key is dead, a settings file that can't be read is no reason to fail a script that
// brought its own key and is about to store the new one.
func TestRotateOutlivesUnreadableSettings(t *testing.T) {
	isolateConfig(t)
	path, err := ConfigPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := replaceStoredKey("old", "new"); err == nil {
		t.Fatal("replaceStoredKey read a broken file")
	}
	api := httptest.NewServer(answerWith(http.StatusOK, madeKey))
	defer api.Close()
	cmd := exec.Command(os.Args[0], "key", "rotate", "--yes")
	cmd.Env = append(os.Environ(), "VPNDETECTION_TEST_RUN_MAIN=1", "VPNDETECTION_API_KEY=k-test",
		"VPNDETECTION_BASE_URL="+api.URL)
	if out, err := cmd.Output(); err != nil || string(out) != "k-new-secret\n" {
		t.Errorf("printed %q, err %v; want the new secret and exit 0", out, err)
	}
}

func TestParseWhen(t *testing.T) {
	for text, want := range map[string]string{
		"2027-04-01":                "2027-04-01T00:00:00Z",
		"2027-04-01T09:00:00Z":      "2027-04-01T09:00:00Z",
		"2027-04-01T09:00:00+05:00": "2027-04-01T09:00:00+05:00",
	} {
		if got, err := parseWhen("--since", text, -1); err != nil || got.Format(time.RFC3339) != want {
			t.Errorf("%q read as %v, err %v; want %s", text, got, err, want)
		}
	}
	for _, direction := range []int{-1, 1} {
		got, err := parseWhen("--since", "30d", direction)
		want := time.Now().AddDate(0, 0, 30*direction)
		if err != nil || got.Sub(want).Abs() > time.Minute {
			t.Errorf("30d in direction %d read as %v, err %v; want about %v", direction, got, err, want)
		}
	}
	for _, text := range []string{"yesterday", "30", "0d", "-3d", "2027-13-01"} {
		if got, err := parseWhen("--since", text, -1); err == nil {
			t.Errorf("%q read as %v, want it refused", text, got)
		}
	}
}

func TestPlans(t *testing.T) {
	plan := func(link any) map[string]any {
		return map[string]any{"key": "starter_1", "name": "Starter", "tier": "starter", "requests_per_month": 100000,
			"overage_cents_per_1000": nil,
			"prices":                 []any{map[string]any{"interval": "month", "amount_cents": 1905, "payment_url": link}}}
	}
	answer := func(link, blocked any) http.HandlerFunc {
		return answerWith(http.StatusOK, map[string]any{"rc": "SUCCESS", "currency": "USD", "scheduled": nil,
			"current": map[string]any{"key": "free", "name": "Free", "interval": nil}, "blocked_by": blocked,
			"plans": []any{plan(link)}})
	}
	const link = "https://app.example.com/billing?plan=starter_1"
	for _, c := range []struct {
		answer http.HandlerFunc
		args   []string
		want   []string
	}{
		{answer(link, nil), []string{"plans"}, []string{"starter_1", "100,000", "19.05 USD a month", "your plan  Free"}},
		{answer(link, nil), []string{"plans", "STARTER_1"}, []string{"19.05 USD a month\n  " + link}},
		// With nothing to pay for, every link is null.
		{answer(nil, "BILLING"), []string{"plans", "starter_1"}, []string{"no link\n", "Billing in the console"}},
		{answer(nil, nil), []string{"plans", "starter_1"}, []string{"19.05 USD a month\n  no link\n"}},
		{answer(nil, "BILLING"), []string{"plans", "starter_1", "--json"}, []string{`"currency": "USD"`, `"blocked_by": "BILLING"`}},
		{answer(nil, "MANAGED"), []string{"plans"}, []string{"bought in a marketplace"}},
	} {
		stdout, stderr, _ := runAccount(t, c.answer, nil, c.args...)
		for _, want := range c.want {
			if !strings.Contains(stdout, want) {
				t.Errorf("%v: printed %q and %q, want %q", c.args, stdout, stderr, want)
			}
		}
	}
	if _, stderr, _ := runAccount(t, answer(link, nil), nil, "plans", "gold"); !strings.Contains(stderr, `no plan "gold"`) {
		t.Errorf("an unknown plan said %q", stderr)
	}
}
