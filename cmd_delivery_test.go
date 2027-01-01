package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const destinationID = "5d2fdfe8-efe8-43e3-8f88-241f835eb307"

// A destination as the API answers it, in the bucket and folder given.
func destination(config map[string]any) map[string]any {
	return map[string]any{
		"rc": "SUCCESS",
		"destination": map[string]any{
			"id": destinationID, "kind": "gcs", "name": "Lake", "state": "draft", "next": "test",
			"target": "gs://acme/ip", "config": config, "mode": "mirror", "retention_days": nil,
			"files": []any{}, "host_key_fingerprints": []any{}, "paused_reason": nil, "failing_since": nil,
			"last_error": nil, "last_success": nil, "verified": nil, "set_up_by": nil,
			"created": "2026-12-29T08:00:00Z", "updated": "2026-12-29T08:00:00Z",
		},
		"setup": map[string]any{
			"service_account": "delivery@example.iam.gserviceaccount.com", "role": "roles/storage.objectUser",
			"verification_file": map[string]any{"path": "gs://acme/ip/.verify", "contents": "token-1"},
		},
	}
}

// runDelivery runs the command as a shell would, with standard input no
// terminal, against an API answering with answer. It returns the changes the API was asked
// for, method, path and body.
func runDelivery(
	t *testing.T, answer http.HandlerFunc, env []string, args ...string,
) (stdout, stderr string, changes []string) {
	t.Helper()
	return runAccount(t, answer, env, append([]string{"delivery"}, args...)...)
}

// runAccount is runDelivery for any command.
func runAccount(
	t *testing.T, answer http.HandlerFunc, env []string, args ...string,
) (stdout, stderr string, changes []string) {
	t.Helper()
	isolateConfig(t)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			body, _ := io.ReadAll(r.Body)
			changes = append(changes, r.Method+" "+r.URL.Path+" "+string(body))
		}
		w.Header().Set("Content-Type", "application/json")
		answer(w, r)
	}))
	defer api.Close()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), "VPNDETECTION_TEST_RUN_MAIN=1", "VPNDETECTION_API_KEY=k-test",
		"VPNDETECTION_BASE_URL="+api.URL)
	cmd.Env = append(cmd.Env, env...)
	var out, errs strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errs
	_ = cmd.Run()
	return out.String(), errs.String(), changes
}

func answerWith(status int, body any) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
}

// With nobody to ask, a change that was not told --yes sends nothing.
func TestDeliveryChangesNothingUnasked(t *testing.T) {
	ok := answerWith(http.StatusOK, destination(map[string]any{"bucket": "acme"}))
	for _, args := range [][]string{
		{"add", "gcs", "bucket=acme"},
		{"update", destinationID, "prefix=x"},
		{"activate", destinationID},
		{"pause", destinationID},
		{"resume", destinationID},
		{"send", destinationID},
		{"resend", destinationID, "msg_1"},
		{"secret", destinationID, "--rotate"},
		{"delete", destinationID},
	} {
		_, stderr, changes := runDelivery(t, ok, nil, args...)
		if len(changes) != 0 || !strings.Contains(stderr, "--yes") {
			t.Errorf("%v: sent %q, said %q", args, changes, stderr)
		}
	}
}

// The API replaces a config whole, so an update of one field sends the others too.
func TestDeliveryUpdateKeepsTheFieldsNotNamed(t *testing.T) {
	ok := answerWith(http.StatusOK, destination(map[string]any{"bucket": "acme", "prefix": "ip"}))
	_, stderr, changes := runDelivery(t, ok, nil, "update", destinationID, "prefix=new", "--retention-days", "all", "--yes")
	want := `PUT /api/v1/iam/delivery/destinations/` + destinationID +
		` {"config":{"bucket":"acme","prefix":"new"},"retention_days":null}`
	if len(changes) != 1 || changes[0] != want {
		t.Errorf("sent %q, want %q\n%s", changes, want, stderr)
	}
}

// The file is compared as it is, so a line break after it would fail the test it is for.
func TestDeliverySetupPrintsAFileAsItIs(t *testing.T) {
	ok := answerWith(http.StatusOK, destination(map[string]any{"bucket": "acme"}))
	if stdout, _, _ := runDelivery(t, ok, nil, "setup", destinationID, "verification_file"); stdout != "token-1" {
		t.Errorf("printed %q", stdout)
	}
}

func TestDeliveryTakesACredentialFromAFileOrTheEnvironment(t *testing.T) {
	ok := answerWith(http.StatusCreated, destination(map[string]any{}))
	file := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(file, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	typed := []string{"add", "s3-compatible", "endpoint=https://s3.example.com", "bucket=acme", "path_style=false",
		"accessKeyId=AK1", "--yes"}
	want := `{"kind":"s3_compatible","name":"S3-compatible storage","config":{"bucket":"acme",` +
		`"endpoint":"https://s3.example.com","pathStyle":false},` +
		`"secret":{"accessKeyId":"AK1","secretAccessKey":"s3cret"}}`
	for name, run := range map[string]struct{ env, args []string }{
		"file":        {nil, append(typed, "--secret-file", file)},
		"environment": {[]string{"VPNDETECTION_DELIVERY_SECRET=s3cret"}, typed},
	} {
		_, stderr, changes := runDelivery(t, ok, run.env, run.args...)
		if len(changes) != 1 || !strings.HasSuffix(changes[0], " "+want) {
			t.Errorf("%s: sent %q, want %s\n%s", name, changes, want, stderr)
		}
	}
	if _, stderr, changes := runDelivery(t, ok, nil, typed...); len(changes) != 0 ||
		!strings.Contains(stderr, "--secret-file") {
		t.Errorf("without a credential: sent %q, said %q", changes, stderr)
	}
}

// An sftp login is by key or by password, and what was typed is what is sent.
func TestDeliverySendsTheSFTPLoginTyped(t *testing.T) {
	answer := destination(map[string]any{"host": "h", "username": "u", "auth": "password"})
	answer["destination"].(map[string]any)["kind"] = "sftp"
	ok := answerWith(http.StatusOK, answer)
	_, stderr, changes := runDelivery(t, ok, nil, "update", destinationID, "auth=key", "--yes")
	if len(changes) != 1 || !strings.Contains(changes[0], `"auth":"key"`) {
		t.Errorf("auth=key on a password login: sent %q, said %q", changes, stderr)
	}
	_, stderr, changes = runDelivery(t, ok, nil, "add", "sftp", "host=h", "username=u", "auth=Password", "--yes")
	if len(changes) != 0 || !strings.Contains(stderr, "key or password") {
		t.Errorf("auth=Password: sent %q, said %q", changes, stderr)
	}
	_, _, changes = runDelivery(t, ok, nil, "add", "sftp", "host=h", "username=u", "--yes")
	if len(changes) != 1 || !strings.Contains(changes[0], `"auth":"key"`) {
		t.Errorf("no auth: sent %q, want key", changes)
	}
	// Setting VPNDETECTION_DELIVERY_SECRET without auth chooses password auth.
	_, stderr, changes = runDelivery(t, ok, []string{"VPNDETECTION_DELIVERY_SECRET=s3cret"},
		"add", "sftp", "host=h", "username=u", "--yes")
	if len(changes) != 1 || !strings.Contains(changes[0], `"auth":"password"`) ||
		!strings.Contains(changes[0], `"password":"s3cret"`) {
		t.Errorf("env secret on sftp add: sent %q, said %q", changes, stderr)
	}
}

// A credential typed as a field is refused without being repeated, and so is a
// field the API would drop without a word.
func TestDeliveryRefusesAField(t *testing.T) {
	for _, c := range []struct{ kind, arg, want string }{
		{"ftps", "password=hunter2", "--secret-file"},
		{"s3_compatible", "secret_access_key=hunter2", "--secret-file"},
		{"azure", "sasUrl=hunter2", "--secret-file"},
		{"gcs", "perfix=ip", "it takes bucket, prefix"},
		{"sftp", "port=ssh", "port is a number"},
	} {
		kind, err := parseKind(c.kind)
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = kind.parse([]string{c.arg})
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s %s: %v", c.kind, c.arg, err)
		}
	}
}

func TestDeliveryErrorsSayWhatToDo(t *testing.T) {
	for _, c := range []struct {
		status int
		body   map[string]any
		want   string
	}{
		{403, map[string]any{"rc": "FORBIDDEN"}, "ticks it on the key at https://app.vpndetection.io/api/keys"},
		{404, map[string]any{"rc": "NOT_FOUND"}, "delivery list` shows yours"},
		{409, map[string]any{"rc": "PAUSED_BY_US"}, "support@vpndetection.io"},
		{400, map[string]any{"rc": "INVALID", "errors": []string{"url:BAD_URL"}}, "url:BAD_URL"},
		{429, map[string]any{"rc": "TOO_SOON", "retry_after": "2999-01-01T00:00:00Z"}, "try again in "},
	} {
		_, stderr, _ := runDelivery(t, answerWith(c.status, c.body), nil, "test", destinationID)
		if !strings.Contains(stderr, c.want) || strings.Contains(stderr, "whoami") {
			t.Errorf("%d %v: %s", c.status, c.body, stderr)
		}
	}
}

// A test that did not pass is a 200, and fails the command.
func TestDeliveryTestFailsTheCommand(t *testing.T) {
	failed := answerWith(http.StatusOK, map[string]any{"rc": "SUCCESS", "ok": false, "steps": []any{
		map[string]any{"step": "write", "ok": false, "code": "ACCESS_DENIED", "detail": "403"}}})
	stdout, stderr, _ := runDelivery(t, failed, nil, "test", destinationID)
	if !strings.Contains(stdout, "ACCESS_DENIED") || !strings.Contains(stderr, "err: the test did not pass") {
		t.Errorf("printed %q and %q", stdout, stderr)
	}
}

// A role in a folder has it in its ARN, so a create-role that leaves it out makes another role.
func TestDeliveryNamesTheRoleItsArnNames(t *testing.T) {
	for arn, want := range map[string]string{
		"arn:aws:iam::123456789012:role/delivery":     "create-role --role-name delivery --assume",
		"arn:aws:iam::123456789012:role/a/b/delivery": "create-role --role-name delivery --path /a/b/ --assume",
	} {
		answer := destination(map[string]any{"bucket": "acme", "roleArn": arn})
		answer["destination"].(map[string]any)["kind"] = "s3"
		answer["setup"] = map[string]any{"trust_policy": map[string]any{}, "permissions_policy": map[string]any{}}
		if stdout, _, _ := runDelivery(t, answerWith(http.StatusOK, answer), nil, "get", destinationID); !strings.Contains(stdout, want) {
			t.Errorf("%s: printed %q, want %q", arn, stdout, want)
		}
	}
}

// Azure Blob drafts print sas_permissions, failing active destinations still
// show setup, a passing test follows the destination's actual next step, a
// failed test points to `delivery setup`, and control sequences in stored text
// are escaped.
func TestDeliverySetupTestNextAndEscaping(t *testing.T) {
	azure := destination(map[string]any{"prefix": "ip"})
	azure["destination"].(map[string]any)["kind"] = "azure_blob"
	azure["setup"] = map[string]any{"sas_permissions": "racwdl"}
	if stdout, _, _ := runDelivery(t, answerWith(http.StatusOK, azure), nil, "get", destinationID); !strings.Contains(stdout, "racwdl") {
		t.Errorf("azure_blob get did not print sas_permissions: %q", stdout)
	}

	failing := destination(map[string]any{"bucket": "acme"})
	failing["destination"].(map[string]any)["state"] = "active"
	failing["destination"].(map[string]any)["failing_since"] = "2026-12-30T08:00:00Z"
	if stdout, _, _ := runDelivery(t, answerWith(http.StatusOK, failing), nil, "get", destinationID); !strings.Contains(stdout, "gcloud storage") {
		t.Errorf("failing active destination get did not print setup: %q", stdout)
	}

	failed := answerWith(http.StatusOK, map[string]any{"rc": "SUCCESS", "ok": false, "steps": []any{
		map[string]any{"step": "write", "ok": false, "code": "ACCESS_DENIED", "detail": "403"}}})
	if stdout, _, _ := runDelivery(t, failed, nil, "test", destinationID); !strings.Contains(stdout, "delivery setup "+destinationID) {
		t.Errorf("failed test did not point to delivery setup: %q", stdout)
	}

	for name, c := range map[string]struct {
		state, next string
		lastSuccess any
		want, avoid string
	}{
		"needs databases": {"draft", "choose_files", nil, "update " + destinationID + " --database", "activate"},
		"ready":           {"draft", "activate", nil, "activate " + destinationID, ""},
		"already active":  {"active", "", "2026-12-29T08:00:00Z", "passed.", "activate"},
	} {
		dest := destination(map[string]any{"bucket": "acme"})
		d := dest["destination"].(map[string]any)
		d["state"] = c.state
		if c.next == "" {
			d["next"] = nil
		} else {
			d["next"] = c.next
		}
		d["last_success"] = c.lastSuccess
		handler := func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				answerWith(http.StatusOK, map[string]any{"rc": "SUCCESS", "ok": true, "steps": []any{
					map[string]any{"step": "write", "ok": true}}})(w, r)
				return
			}
			answerWith(http.StatusOK, dest)(w, r)
		}
		stdout, stderr, _ := runDelivery(t, handler, nil, "test", destinationID)
		if !strings.Contains(stdout, c.want) || (c.avoid != "" && strings.Contains(stdout, c.avoid)) {
			t.Errorf("%s: stdout=%q stderr=%q (want %q, avoid %q)", name, stdout, stderr, c.want, c.avoid)
		}
	}

	// Control escapes stored on a destination must never reach the confirmation prompt raw.
	tricky := destination(map[string]any{"bucket": "acme"})
	tricky["destination"].(map[string]any)["target"] = "gs://acme/\x1b[31mred"
	_, stderr, _ := runDelivery(t, answerWith(http.StatusOK, tricky), nil, "delete", destinationID)
	if strings.Contains(stderr, "\x1b[31m") || !strings.Contains(stderr, `\x1b[31m`) {
		t.Errorf("delete prompt leaked raw escape: %q", stderr)
	}
}

// A webhook's add, get, setup and help all name the Standard Webhooks spec and
// the docs page so a caller knows how to verify events without hunting for it.
func TestDeliveryWebhookSigningGuidanceAndSetup(t *testing.T) {
	const docsURL = "https://docs.vpndetection.io/integrations/webhooks"
	hook := func(state string, withSecret bool) map[string]any {
		answer := destination(map[string]any{"url": "https://example.com/hook"})
		d := answer["destination"].(map[string]any)
		d["kind"] = "webhook"
		d["target"] = "https://example.com/hook"
		d["state"] = state
		answer["setup"] = map[string]any{}
		if withSecret {
			answer["signing_secret"] = "whsec_test"
		}
		return answer
	}
	for name, c := range map[string]struct {
		answer map[string]any
		args   []string
		want   []string
	}{
		"add": {hook("draft", true), []string{"add", "webhook", "url=https://example.com/hook", "--yes"},
			[]string{"Standard Webhooks", docsURL, "delivery secret " + destinationID, "prints it again"}},
		"get": {hook("draft", false), []string{"get", destinationID},
			[]string{"Standard Webhooks", docsURL, "delivery secret " + destinationID}},
		"setup": {hook("active", false), []string{"setup", destinationID},
			[]string{"Standard Webhooks", docsURL, "delivery secret " + destinationID}},
	} {
		stdout, stderr, _ := runDelivery(t, answerWith(http.StatusOK, c.answer), nil, c.args...)
		for _, want := range c.want {
			if !strings.Contains(stdout, want) {
				t.Errorf("%s: stdout=%q stderr=%q, want %q", name, stdout, stderr, want)
			}
		}
	}

	// `delivery setup <id>` prints readable setup instructions for non-webhook
	// destinations too, and says when a destination has nothing to set up.
	s3 := destination(map[string]any{"bucket": "acme", "roleArn": "arn:aws:iam::123456789012:role/d"})
	s3["destination"].(map[string]any)["kind"] = "s3"
	s3["destination"].(map[string]any)["state"] = "active"
	s3["setup"] = map[string]any{"trust_policy": map[string]any{}, "permissions_policy": map[string]any{}}
	if stdout, _, _ := runDelivery(t, answerWith(http.StatusOK, s3), nil, "setup", destinationID); !strings.HasPrefix(stdout, "On your side:") || !strings.Contains(stdout, "aws iam create-role") {
		t.Errorf("s3 setup printed %q, want readable setup instructions without a leading blank line", stdout)
	}
	if stdout, stderr, _ := runDelivery(t, answerWith(http.StatusOK, s3), nil, "setup", destinationID, "--json"); stderr != "" ||
		!strings.Contains(stdout, `"trust_policy"`) {
		t.Errorf("s3 setup --json printed %q (stderr %q), want JSON setup object", stdout, stderr)
	}
	gcs := destination(map[string]any{"bucket": "acme"})
	if stdout, stderr, _ := runDelivery(t, answerWith(http.StatusOK, gcs), nil, "setup", destinationID, "verification_file", "--json"); stderr != "" ||
		!strings.Contains(stdout, `"contents": "token-1"`) {
		t.Errorf("gcs setup verification_file --json printed %q (stderr %q), want JSON item object", stdout, stderr)
	}

	ftps := destination(map[string]any{"host": "ftp.example.com", "username": "u"})
	ftps["destination"].(map[string]any)["kind"] = "ftps"
	ftps["setup"] = map[string]any{}
	if stdout, _, _ := runDelivery(t, answerWith(http.StatusOK, ftps), nil, "setup", destinationID); !strings.Contains(stdout, "nothing to set up") {
		t.Errorf("ftps setup printed %q, want nothing to set up", stdout)
	}

	sftpPass := destination(map[string]any{"host": "h", "username": "u", "auth": "password"})
	sftpPass["destination"].(map[string]any)["kind"] = "sftp"
	sftpPass["setup"] = map[string]any{"public_key": nil}
	if stdout, _, _ := runDelivery(t, answerWith(http.StatusOK, sftpPass), nil, "setup", destinationID); !strings.Contains(stdout, "nothing to set up") {
		t.Errorf("sftp password setup printed %q, want nothing to set up", stdout)
	}

	pending := destination(map[string]any{"bucket": "acme"})
	pending["destination"].(map[string]any)["kind"] = "s3"
	pending["destination"].(map[string]any)["next"] = "configure"
	pending["setup"] = map[string]any{"trust_policy": nil, "permissions_policy": nil}
	if stdout, _, _ := runDelivery(t, answerWith(http.StatusOK, pending), nil, "setup", destinationID); !strings.Contains(stdout, "not ready yet") || !strings.Contains(stdout, "update "+destinationID) {
		t.Errorf("pending s3 setup printed %q, want not ready yet with next step", stdout)
	}

	// Confirmation names both password auth and VPNDETECTION_DELIVERY_SECRET when an env secret switches sftp off key auth.
	_, stderr, changes := runDelivery(t, answerWith(http.StatusOK, sftpPass), []string{"VPNDETECTION_DELIVERY_SECRET=s3cret"},
		"add", "sftp", "host=h", "username=u")
	if len(changes) != 0 || !strings.Contains(stderr, "auth=password") || !strings.Contains(stderr, "VPNDETECTION_DELIVERY_SECRET") {
		t.Errorf("sftp env confirmation: sent %q, said %q", changes, stderr)
	}

	if _, stderr, _ := runDelivery(t, answerWith(http.StatusOK, hook("draft", false)), nil, "setup", destinationID, "nope"); !strings.Contains(stderr, `has no "nope" to set up`) || strings.Contains(stderr, "it has:") {
		t.Errorf("webhook setup unknown item said %q", stderr)
	}

	stdout, _, _ := runDelivery(t, answerWith(http.StatusOK, map[string]any{}), nil, "--help")
	if !strings.Contains(stdout, "Standard Webhooks") || !strings.Contains(stdout, docsURL) {
		t.Errorf("delivery --help omitted webhook signing docs: %q", stdout)
	}
}
