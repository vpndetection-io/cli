package lib

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"

	vpndetection "github.com/vpndetection-io/sdk-go/v6"
	"gopkg.in/yaml.v3"
)

func render(t *testing.T, format Format, opts Opts, bodies ...string) string {
	t.Helper()
	var out strings.Builder
	w := NewWriter(&out, format, opts)
	for _, body := range bodies {
		var v any
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatal(err)
		}
		ip, _ := v.(map[string]any)["ip"].(string)
		if err := w.Write(ip, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// CSV is the one format where absent and false have to be told apart by
// convention: an empty cell is "not in your plan", the literal false is
// "checked, and no".
func TestCSVAbsentIsEmptyAndFalseIsFalse(t *testing.T) {
	got := render(t, FormatCSV, Opts{}, freeAnswer)
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected a header and one row, got %d lines", len(lines))
	}
	header := strings.Split(lines[0], ",")
	row := strings.Split(lines[1], ",")
	cell := func(name string) string {
		for i, h := range header {
			if h == name && i < len(row) {
				return row[i]
			}
		}
		t.Fatalf("no column %q", name)
		return ""
	}
	if cell("is_vpn") != "true" {
		t.Errorf("is_vpn = %q", cell("is_vpn"))
	}
	// Served and false.
	if cell("is_bogon") != "false" {
		t.Errorf("is_bogon = %q, want false", cell("is_bogon"))
	}
	// Never served.
	if cell("is_hosting") != "" {
		t.Errorf("is_hosting = %q, want empty (absent)", cell("is_hosting"))
	}
}

// The header is the CSV contract and must not move with the answer.
func TestCSVHeaderIsFixed(t *testing.T) {
	free := strings.Split(render(t, FormatCSV, Opts{}, freeAnswer), "\n")[0]
	max := strings.Split(render(t, FormatCSV, Opts{}, maxAnswer), "\n")[0]
	if free != max {
		t.Errorf("the header changed with the plan:\n free: %s\n max:  %s", free, max)
	}
	if free != strings.Join(Columns, ",") {
		t.Errorf("header is not Columns: %s", free)
	}
}

// cap_reached keeps its column, the 87th from 2.0.0, which dropped trial_expired
// before it, and the readable block prints it after the answer's fields,
// hostname and web included, where a user reads whether the answer has the
// basics alone.
func TestPlanStateComesLast(t *testing.T) {
	const capped = `{"ip":"2.2.2.2","is_bogon":false,"cap_reached":true,` +
		`"is_web":false,"web":[],"hostname":"host.example.net"}`
	const capCol = 86
	if Columns[capCol] != "cap_reached" {
		t.Fatalf("column %d is %s", capCol, Columns[capCol])
	}
	lines := strings.Split(strings.TrimSpace(render(t, FormatPretty, Opts{}, capped)), "\n")
	name, value, _ := strings.Cut(lines[len(lines)-1], " ")
	if name != "cap_reached" || strings.TrimSpace(value) != "true" {
		t.Errorf("the block ends %q, want cap_reached true", lines[len(lines)-1])
	}
	rows := strings.Split(strings.TrimSpace(render(t, FormatCSV, Opts{}, capped, maxAnswer)), "\n")
	for i, want := range []string{"true", ""} {
		if got := strings.Split(rows[i+1], ",")[capCol]; got != want {
			t.Errorf("row %d has cap_reached %q, want %q", i+1, got, want)
		}
	}
}

// An empty run still emits the header, so a consumer never has to special-case
// a zero-row file.
func TestCSVEmptyStillHasHeader(t *testing.T) {
	got := render(t, FormatCSV, Opts{})
	if strings.TrimSpace(got) != strings.Join(Columns, ",") {
		t.Errorf("got %q", got)
	}
}

// The JSON writer streams, so the object has to be assembled correctly as it
// goes rather than marshaled at the end.
func TestJSONStreamsValidObject(t *testing.T) {
	got := render(t, FormatJSON, Opts{}, freeAnswer, maxAnswer)
	var parsed map[string]any
	if err := json.Unmarshal([]byte(got), &parsed); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, got)
	}
	if len(parsed) != 2 {
		t.Errorf("got %d answers, want 2", len(parsed))
	}
	if _, ok := parsed["1.1.1.1"]; !ok {
		t.Errorf("not keyed by address: %v", keys(parsed))
	}
}

func TestJSONEmptyIsAnEmptyObject(t *testing.T) {
	got := strings.TrimSpace(render(t, FormatJSON, Opts{}))
	if got != "{}" {
		t.Errorf("got %q, want {}", got)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(got), &parsed); err != nil {
		t.Errorf("not valid JSON: %v", err)
	}
}

// A failing address appears in the output beside the good ones rather than
// vanishing, or a bulk run silently answers fewer addresses than it was given.
func TestJSONCarriesPerAddressErrors(t *testing.T) {
	var out strings.Builder
	w := NewWriter(&out, FormatJSON, Opts{})
	if err := w.WriteError("9.9.9.9", errors.New("rate limit exceeded")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	var parsed map[string]map[string]string
	if err := json.Unmarshal([]byte(out.String()), &parsed); err != nil {
		t.Fatalf("not valid JSON: %v\n%s", err, out.String())
	}
	if parsed["9.9.9.9"]["error"] != "rate limit exceeded" {
		t.Errorf("got %v", parsed)
	}
}

// CSV has no column for a failure, so it goes to Errors, beside a row holding the address alone:
// an empty cell says the plan leaves a field out, never that the lookup failed.
func TestCSVSendsEachFailureToErrors(t *testing.T) {
	var out, errs strings.Builder
	w := NewWriter(&out, FormatCSV, Opts{Fields: []string{"ip", "is_vpn"}, Errors: &errs})
	if err := w.WriteError("9.9.9.9", errors.New("rate limit exceeded")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if out.String() != "ip,is_vpn\n9.9.9.9,\n" || errs.String() != "err: 9.9.9.9: rate limit exceeded\n" {
		t.Errorf("wrote %q, and %q to Errors", out.String(), errs.String())
	}
}

func TestJSONLIsOnePerLine(t *testing.T) {
	got := strings.TrimSpace(render(t, FormatJSONL, Opts{}, freeAnswer, maxAnswer))
	lines := strings.Split(got, "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2:\n%s", len(lines), got)
	}
	for _, line := range lines {
		var v map[string]any
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			t.Errorf("line is not valid JSON: %v", err)
		}
	}
}

// YAML says what JSON says: the API's keys, nothing nested under the SDK's type
// name, a field the plan leaves out left out rather than null, and an empty
// detail object as {}. The answer arrives as the SDK's Result here, as it does
// from a lookup, because a body decoded into maps cannot show the difference.
func TestYAMLSaysWhatJSONSays(t *testing.T) {
	selections := []Opts{{}, {Fields: []string{"ip", "is_tor", "vpn.provider", "relay.provider", "hosting"}}}
	for _, body := range []string{freeAnswer, maxAnswer} {
		var answer vpndetection.Result
		if err := json.Unmarshal([]byte(body), &answer); err != nil {
			t.Fatal(err)
		}
		for _, opts := range selections {
			var fromJSON, fromYAML map[string]any
			asJSON := renderAnswer(t, FormatJSON, opts, &answer)
			if err := json.Unmarshal([]byte(asJSON), &fromJSON); err != nil {
				t.Fatal(err)
			}
			asYAML := renderAnswer(t, FormatYAML, opts, &answer)
			if err := yaml.Unmarshal([]byte(asYAML), &fromYAML); err != nil {
				t.Fatal(err)
			}
			wantJSON, _ := json.Marshal(fromJSON)
			gotJSON, _ := json.Marshal(fromYAML)
			if string(gotJSON) != string(wantJSON) {
				t.Errorf("-f %v: YAML differs from JSON:\n%s\nreads as %s\nwant %s",
					opts.Fields, asYAML, gotJSON, wantJSON)
			}
		}
	}
}

func renderAnswer(t *testing.T, format Format, opts Opts, answer *vpndetection.Result) string {
	t.Helper()
	var out strings.Builder
	w := NewWriter(&out, format, opts)
	if err := w.Write(answer.IP, answer); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// --field narrows every format, not CSV alone: each keeps the fields named and
// nothing else, and the formats that print an object keep the answer's nesting.
func TestFieldSelectsInEveryFormat(t *testing.T) {
	opts := Opts{Fields: []string{"ip", "is_vpn", "vpn.provider", "hosting"}}
	cases := []struct {
		format Format
		want   string
	}{
		{FormatJSON, `{
  "146.70.22.220": {
    "hosting": {
      "confidence": "high",
      "last_seen": "2026-09-11",
      "provider": "m247",
      "provider_name": "M247"
    },
    "ip": "146.70.22.220",
    "is_vpn": true,
    "vpn": {
      "provider": "mullvad"
    }
  }
}
`},
		{FormatJSONL, `{"hosting":{"confidence":"high","last_seen":"2026-09-11","provider":"m247",` +
			`"provider_name":"M247"},` +
			`"ip":"146.70.22.220","is_vpn":true,"vpn":{"provider":"mullvad"}}` + "\n"},
		{FormatYAML, `146.70.22.220:
  hosting:
    confidence: high
    last_seen: "2026-09-11"
    provider: m247
    provider_name: M247
  ip: 146.70.22.220
  is_vpn: true
  vpn:
    provider: mullvad
`},
		{FormatCSV, "ip,is_vpn,vpn.provider,hosting.provider,hosting.provider_name,hosting.confidence," +
			"hosting.last_seen\n146.70.22.220,true,mullvad,m247,M247,high,2026-09-11\n"},
		{FormatPretty, `ip                     146.70.22.220
is_vpn                 true
vpn.provider           mullvad
hosting.provider       m247
hosting.provider_name  M247
hosting.confidence     high
hosting.last_seen      2026-09-11
`},
	}
	for _, c := range cases {
		if got := render(t, c.format, opts, maxAnswer); got != c.want {
			t.Errorf("%s:\n%s\nwant\n%s", c.format, got, c.want)
		}
	}
}

// A selected field the answer does not carry stays out rather than printing as
// null, and a detail object that arrived empty stays {} whichever of its fields
// was named, so absent and false stay apart in a selection too.
func TestFieldKeepsAbsentAndEmptyApart(t *testing.T) {
	opts := Opts{Fields: []string{"is_hosting", "relay.provider", "tor"}}
	if got := render(t, FormatJSONL, opts, freeAnswer); got != "{}\n" {
		t.Errorf("free plan: got %q, want {} since it carries none of them", got)
	}
	want := `{"is_hosting":true,"relay":{},"tor":{}}` + "\n"
	if got := render(t, FormatJSONL, opts, maxAnswer); got != want {
		t.Errorf("max plan: got %q, want %q", got, want)
	}
}

// An error is not an answer, so a selection leaves it whole: it still names its
// address and says what went wrong.
func TestFieldLeavesErrorsWhole(t *testing.T) {
	cases := map[Format]string{
		FormatJSON:  "{\n  \"9.9.9.9\": {\n    \"error\": \"rate limit exceeded\"\n  }\n}\n",
		FormatJSONL: `{"error":"rate limit exceeded","ip":"9.9.9.9"}` + "\n",
		FormatYAML:  "9.9.9.9:\n  error: rate limit exceeded\n",
	}
	for format, want := range cases {
		var out strings.Builder
		w := NewWriter(&out, format, Opts{Fields: []string{"is_vpn"}})
		if err := w.WriteError("9.9.9.9", errors.New("rate limit exceeded")); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if out.String() != want {
			t.Errorf("%s: got %q, want %q", format, out.String(), want)
		}
	}
}

// Pretty output prints ONLY what was served, and says nothing about the rest.
// It used to close with a summary of the absent fields, which on the free tier
// was longer than the answer and appeared under every lookup.
func TestPrettyOmitsAbsentAndSaysNothingAboutIt(t *testing.T) {
	got := render(t, FormatPretty, Opts{}, freeAnswer)
	if strings.Contains(got, "is_hosting") {
		t.Errorf("an absent field was printed:\n%s", got)
	}
	if strings.Contains(got, "not included") || strings.Contains(got, "plan") {
		t.Errorf("output should carry no note about the plan:\n%s", got)
	}
	if !strings.Contains(got, "is_vpn") {
		t.Errorf("a served field is missing:\n%s", got)
	}
}

// An empty string prints as "", never as the {} that says a flag is false: the
// tor dataset carries no provider, and an unattributed VPN range has none.
func TestPrettyTellsAnEmptyStringFromAnEmptyObject(t *testing.T) {
	got := render(t, FormatPretty, Opts{}, `{"ip":"1.1.1.1","is_vpn":false,"is_tor":true,`+
		`"vpn":{},"tor":{"provider":"","confidence":"high","last_seen":"2026-09-12"}}`)
	values := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(got), "\n") {
		name, value, _ := strings.Cut(line, " ")
		values[name] = strings.TrimSpace(value)
	}
	if values["tor.provider"] != `""` {
		t.Errorf("tor.provider = %q, want \"\"\n%s", values["tor.provider"], got)
	}
	if values["vpn"] != "{}" {
		t.Errorf("vpn = %q, want {}\n%s", values["vpn"], got)
	}
}

func TestPrettyShowAbsent(t *testing.T) {
	got := render(t, FormatPretty, Opts{ShowAbsent: true}, freeAnswer)
	if !strings.Contains(got, "is_hosting") {
		t.Errorf("--show-absent should render it:\n%s", got)
	}
}

// The visitor's agent's verdict prints last among the objects, before hostname, and
// --show-absent lists it as '-' only for a lookup that sent an agent: a keyless or
// free answer to one is left without it, which no plan answers to a lookup without.
func TestPrettyPrintsTheAgentsVerdict(t *testing.T) {
	const spoofed = `{"ip":"146.70.116.130","is_bogon":false,"is_vpn":true,"hostname":"h.example.net",` +
		`"user_agent":{"agent":"Googlebot","kind":"bot","verdict":"spoofed"}}`
	got := render(t, FormatPretty, Opts{}, spoofed)
	want := "user_agent.agent    Googlebot\nuser_agent.kind     bot\nuser_agent.verdict  spoofed\n" +
		"hostname            h.example.net\n"
	if !strings.HasSuffix(got, want) {
		t.Errorf("got\n%s\nwant it to end\n%s", got, want)
	}
	if got := render(t, FormatPretty, Opts{ShowAbsent: true}, freeAnswer); strings.Contains(got, "user_agent") {
		t.Errorf("--show-absent listed user_agent for a lookup that sent no agent:\n%s", got)
	}
	got = render(t, FormatPretty, Opts{ShowAbsent: true, AgentSent: true}, freeAnswer)
	if !strings.Contains(got, "\nuser_agent.verdict ") || !strings.Contains(got, " -\nhostname ") {
		t.Errorf("--show-absent left out the user_agent a lookup sending an agent was not answered:\n%s", got)
	}
}

// Each web server of an address prints as rows of its own, the first as every other service does,
// in the API's order whatever order they came in, and a field this build does not know after them.
func TestPrettyPrintsEachWebServerAsRows(t *testing.T) {
	const two = `{"ip":"192.0.2.1","is_bogon":false,"is_web":true,"hostname":"h",` +
		`"ssh":{"port":22},"web":[{"zz":"new","server":"nginx","port":80,"tls_ok":false,"title":""},{"port":443}]}`
	const rows = "web.port      80\nweb.tls_ok    false\nweb.server    nginx\nweb.title     \"\"\nweb.zz        new\n" +
		"web.2.port    443\n"
	want := "ip            192.0.2.1\nis_bogon      false\nis_web        true\nssh.port      22\n" + rows +
		"hostname      h\n"
	got := render(t, FormatPretty, Opts{}, two)
	if squeeze(got) != squeeze(want) {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := render(t, FormatPretty, Opts{Fields: []string{"web"}}, two); squeeze(got) != squeeze(rows) {
		t.Errorf("-f web printed\n%s\nwant\n%s", got, rows)
	}
	if got := render(t, FormatPretty, Opts{}, `{"ip":"192.0.2.1","is_web":false,"web":[]}`); !strings.HasSuffix(got, "[]\n") {
		t.Errorf("an address with no web server printed\n%s\nwant web as []", got)
	}
	// Every other format keeps the list as one field.
	if got := render(t, FormatCSV, Opts{Fields: []string{"web"}}, two); !strings.HasPrefix(got, "web\n\"[{") {
		t.Errorf("CSV printed %q, want one web column", got)
	}
}

// What a looked-up server chose prints with its control characters spelled out: raw, a title could
// clear the screen, or add a row of its own.
func TestPrettyPrintsNoControlCharacter(t *testing.T) {
	got := render(t, FormatPretty, Opts{}, `{"ssh":{"banner":"SSH-2.0-x\u001b[2J"},`+
		`"web":[{"title":"a\nis_vpn  false\u202e","server":"caf\u00e9 \ud83c\udde6"}]}`)
	want := "ssh.banner  SSH-2.0-x\\x1b[2J\nweb.server  caf\u00e9 \U0001f1e6\nweb.title   a\\nis_vpn  false\\u202e\n"
	if got != want {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}

// CSV does so only for a terminal: a file or a pipe gets the cell as it was answered.
func TestCSVPrintsNoControlCharacterToATerminal(t *testing.T) {
	const banner = `{"ssh":{"banner":"x\u001b[2J"}}`
	for terminal, want := range map[bool]string{true: "ssh.banner\nx\\x1b[2J\n", false: "ssh.banner\nx\x1b[2J\n"} {
		if got := render(t, FormatCSV, Opts{Fields: []string{"ssh.banner"}, Terminal: terminal}, banner); got != want {
			t.Errorf("terminal %v: got %q, want %q", terminal, got, want)
		}
	}
}

// JSON escapes them wherever it is printed, and still reads as the text the server sent.
func TestJSONPrintsNoControlCharacter(t *testing.T) {
	const banner = "x\x1b\x7f\u009b2J\u202e caf\u00e9"
	body, err := json.Marshal(map[string]any{"ip": "1.1.1.1", "ssh": map[string]any{"banner": banner}})
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []Format{FormatJSON, FormatJSONL} {
		got := render(t, format, Opts{Fields: []string{"ssh.banner"}}, string(body))
		if strings.ContainsFunc(got, func(r rune) bool { return r != '\n' && hidden(r) }) {
			t.Errorf("%s printed %q", format, got)
		}
		if format == FormatJSONL {
			var read struct{ SSH struct{ Banner string } }
			if err := json.Unmarshal([]byte(got), &read); err != nil || read.SSH.Banner != banner {
				t.Errorf("read back %q (%v), want %q", read.SSH.Banner, err, banner)
			}
		}
	}
}

// squeeze is s with each run of spaces as one.
func squeeze(s string) string {
	return regexp.MustCompile(` +`).ReplaceAllString(s, " ")
}

// --show-absent prints a detail object that arrived empty as {}, as the block
// does by default, never as a '-' for each of its fields, which says the plan
// leaves them out. An object the plan does leave out still prints that way.
func TestPrettyShowAbsentPrintsAnEmptyObjectAsItself(t *testing.T) {
	rows := func(body string) map[string]string {
		out := map[string]string{}
		got := render(t, FormatPretty, Opts{ShowAbsent: true}, body)
		for _, line := range strings.Split(strings.TrimSpace(got), "\n") {
			name, value, _ := strings.Cut(line, " ")
			out[name] = strings.TrimSpace(value)
		}
		return out
	}
	max := rows(maxAnswer)
	if _, split := max["relay.provider"]; max["relay"] != "{}" || split {
		t.Errorf("max: relay = %q, want {} and no relay.provider row: %v", max["relay"], max)
	}
	free := rows(freeAnswer)
	if _, whole := free["relay"]; free["relay.provider"] != "-" || whole {
		t.Errorf("free: relay.provider = %q, want - and no relay row: %v", free["relay.provider"], free)
	}
}

// So does a selection naming the object or any of its fields. Its fields stay
// '-' where the plan leaves the object out.
func TestFieldPrintsAnEmptyObjectAsItself(t *testing.T) {
	cases := []struct {
		body   string
		fields []string
		want   string
	}{
		{maxAnswer, []string{"relay"}, "relay  {}\n"},
		{maxAnswer, []string{"is_relay", "relay.provider", "relay.last_seen"}, "is_relay  false\nrelay     {}\n"},
		{freeAnswer, []string{"relay"}, "relay.provider       -\nrelay.provider_name  -\n" +
			"relay.confidence     -\nrelay.last_seen      -\n"},
	}
	for _, c := range cases {
		if got := render(t, FormatPretty, Opts{Fields: c.fields}, c.body); got != c.want {
			t.Errorf("-f %v:\n%s\nwant\n%s", c.fields, got, c.want)
		}
	}
}

// The readable block lists each detail object's fields together, the ones
// appended to Columns after the rest included, by default and with
// --show-absent alike.
func TestPrettyKeepsEachObjectTogether(t *testing.T) {
	for name, got := range map[string]string{
		"default":       render(t, FormatPretty, Opts{}, proxyAnswer),
		"--show-absent": render(t, FormatPretty, Opts{ShowAbsent: true}, freeAnswer),
	} {
		done := map[string]bool{}
		last := ""
		for _, line := range strings.Split(strings.TrimSpace(got), "\n") {
			field, _, _ := strings.Cut(line, " ")
			obj, _, _ := strings.Cut(field, ".")
			if obj == last {
				continue
			}
			if done[obj] {
				t.Errorf("%s splits %s's fields:\n%s", name, obj, got)
				break
			}
			done[last] = true
			last = obj
		}
	}
}

// botAnswer is the bot flag and object the API served a paid key for
// 66.249.66.1 on 2026-11-23.
const botAnswer = `{
  "ip":"66.249.66.1","is_bogon":false,"is_cdn":false,"is_bot":true,"is_resproxy":false,
  "cdn":{},
  "bot":{"provider":"google","provider_name":"Google","agents":["Google-CloudVertexBot","GoogleOther",
    "Googlebot"],"categories":["ai_search","other","search_engine"],"verified":true,"identity":"verified",
    "verified_by":"list","confidence":"high","first_seen":"2026-11-21","last_seen":"2026-11-22"},
  "resproxy":{}
}`

// The bot flag and its object print where the answer has them, after the CDN's
// and before the residential proxy's, each field in the API's order and a list
// as its JSON.
func TestPrettyPrintsTheBotAfterTheCDN(t *testing.T) {
	want := `ip                 66.249.66.1
is_bogon           false
is_cdn             false
is_bot             true
is_resproxy        false
cdn                {}
bot.provider       google
bot.provider_name  Google
bot.agents         ["Google-CloudVertexBot","GoogleOther","Googlebot"]
bot.categories     ["ai_search","other","search_engine"]
bot.verified       true
bot.identity       verified
bot.verified_by    list
bot.confidence     high
bot.first_seen     2026-11-21
bot.last_seen      2026-11-22
resproxy           {}
`
	if got := render(t, FormatPretty, Opts{}, botAnswer); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// Naming the vpn object prints no vpn.method, which keeps its CSV column though no answer carries
// it, as --show-absent leaves it out; naming it alone still prints it, and CSV keeps the column.
func TestFieldLeavesARetiredFieldOutOfItsObject(t *testing.T) {
	answer := `{"ip":"146.70.116.130","is_vpn":true,"vpn":{"provider":"mullvad","provider_name":"Mullvad",` +
		`"last_seen":"2026-11-21","confidence":"high"},"is_bogon":false}`
	if got := render(t, FormatPretty, Opts{Fields: []string{"vpn"}}, answer); strings.Contains(got, "method") {
		t.Errorf("-f vpn prints vpn.method:\n%s", got)
	}
	if got := render(t, FormatPretty, Opts{Fields: []string{"vpn.method"}}, answer); !strings.HasPrefix(got,
		"vpn.method") {
		t.Errorf("-f vpn.method:\n%s", got)
	}
	if got := render(t, FormatCSV, Opts{Fields: []string{"vpn"}}, answer); !strings.HasPrefix(got,
		"vpn.provider,vpn.provider_name,vpn.last_seen,vpn.confidence,vpn.method\n") {
		t.Errorf("--csv -f vpn:\n%s", got)
	}
}

// --field takes the proxy fields Columns gained last, alone or with the rest of
// their object, and CSV prints them, a list as its JSON.
func TestFieldTakesEveryProxyField(t *testing.T) {
	cases := []struct {
		fields []string
		want   string
	}{
		{[]string{"ip", "resproxy.hits_days_pct", "resproxy.providers_num"},
			"ip,resproxy.hits_days_pct,resproxy.providers_num\n217.80.249.248,19,18\n"},
		{[]string{"mobproxy"}, "mobproxy.provider,mobproxy.provider_name,mobproxy.first_seen," +
			"mobproxy.last_seen,mobproxy.hits,mobproxy.hits_days_pct,mobproxy.providers_num," +
			"mobproxy.match\np,P,2026-09-30,2026-10-11,3,2,1,address\n"},
		{[]string{"is_pubproxy", "pubproxy"}, "is_pubproxy,pubproxy.entry,pubproxy.exit," +
			"pubproxy.protocols,pubproxy.num_ports,pubproxy.num_proxies,pubproxy.last_seen," +
			"pubproxy.last_usable\ntrue,false,true,\"[\"\"socks5\"\"]\",0,1,2026-10-17,2026-10-17\n"},
	}
	for _, c := range cases {
		if err := ValidateFields(c.fields); err != nil {
			t.Errorf("-f %v: %v", c.fields, err)
			continue
		}
		if got := render(t, FormatCSV, Opts{Fields: c.fields}, proxyAnswer); got != c.want {
			t.Errorf("-f %v:\n%s\nwant\n%s", c.fields, got, c.want)
		}
	}
}

func TestParseFormat(t *testing.T) {
	for in, want := range map[string]Format{
		"": FormatPretty, "pretty": FormatPretty, "JSON": FormatJSON,
		"jsonl": FormatJSONL, "ndjson": FormatJSONL, "csv": FormatCSV,
		"yaml": FormatYAML, "yml": FormatYAML,
	} {
		got, err := ParseFormat(in)
		if err != nil || got != want {
			t.Errorf("ParseFormat(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := ParseFormat("xml"); err == nil {
		t.Error("expected an unknown format to be rejected")
	}
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// A core answer carries no asn.type and a capped one no is_vpn, which the SDK
// reads as nil: every format leaves each out, as it does any field the plan does
// not include, and keeps what was served, a paid answer's "" for an address no AS
// announces and a false is_vpn included.
func TestEveryFormatLeavesOutWhatTheAnswerLeftOut(t *testing.T) {
	keyless := `{"ip":"146.70.116.130","is_vpn":true,"is_bogon":false,
		"asn":{"asn":9009,"name":"M247 Europe SRL","domain":"m247global.com","prefix":"146.70.116.0/24",
		"country":"RO","rpki_status":"not_found"}}`
	paid := strings.Replace(keyless, `"prefix"`, `"type":"hosting","prefix"`, 1)
	unannounced := strings.Replace(keyless, `"prefix"`, `"type":"","prefix"`, 1)
	for _, format := range []Format{FormatJSON, FormatJSONL, FormatYAML, FormatPretty, FormatCSV} {
		got := renderResult(t, format, Opts{ShowAbsent: true, Fields: []string{"asn"}}, keyless)
		if strings.Contains(got, `"type"`) || strings.Contains(got, "type:") ||
			strings.Contains(got, "asn.type ") && !regexp.MustCompile(`asn\.type +-`).MatchString(got) {
			t.Errorf("%s: an unserved asn.type was printed:\n%s", format, got)
		}
		if !strings.Contains(got, "M247 Europe SRL") {
			t.Errorf("%s: the AS's name is missing:\n%s", format, got)
		}
		if got := renderResult(t, format, Opts{}, keyless); strings.Contains(got, `"type"`) {
			t.Errorf("%s, no selection: an unserved asn.type was printed:\n%s", format, got)
		}
		if got := renderResult(t, format, Opts{}, paid); !strings.Contains(got, "hosting") {
			t.Errorf("%s: a served asn.type is missing:\n%s", format, got)
		}
	}
	for _, format := range []Format{FormatJSON, FormatJSONL} {
		got := renderResult(t, format, Opts{}, unannounced)
		if !regexp.MustCompile(`"type": ?""`).MatchString(got) {
			t.Errorf("%s: a served empty asn.type is missing:\n%s", format, got)
		}
		basics := strings.Replace(keyless, `"is_vpn":true,`, ``, 1)
		if got := renderResult(t, format, Opts{}, basics); strings.Contains(got, `"is_vpn"`) {
			t.Errorf("%s: an unserved is_vpn was printed:\n%s", format, got)
		}
		served := strings.Replace(keyless, `"is_vpn":true`, `"is_vpn":false`, 1)
		if got := renderResult(t, format, Opts{}, served); !regexp.MustCompile(`"is_vpn": ?false`).MatchString(got) {
			t.Errorf("%s: a served false is_vpn is missing:\n%s", format, got)
		}
	}
	got := renderResult(t, FormatPretty, Opts{ShowAbsent: true, Fields: []string{"asn"}}, unannounced)
	if regexp.MustCompile(`asn\.type +-`).MatchString(got) {
		t.Errorf("a served empty asn.type was printed as absent:\n%s", got)
	}
}

// renderResult writes each body as the SDK's Result, as the CLI's lookups do.
func renderResult(t *testing.T, format Format, opts Opts, bodies ...string) string {
	t.Helper()
	var out strings.Builder
	w := NewWriter(&out, format, opts)
	for _, body := range bodies {
		var r vpndetection.Result
		if err := json.Unmarshal([]byte(body), &r); err != nil {
			t.Fatal(err)
		}
		if err := w.Write(r.IP, &r); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}
