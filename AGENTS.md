# vpndetection/cli/vpndetection

The official CLI, a presentation layer over `github.com/vpndetection-io/sdk-go`.
Public repo: `github.com/vpndetection-io/cli`, with gitea as a second push URL.

Structure: a flat dispatch in `main.go`, one `cmd_<name>.go` per command,
per-command completion predictors in `completions.go`, and output machinery in
`lib/`.

## The non-obvious parts

**The cache is bucketed by CREDENTIAL, not just by address.** Which fields an
answer carries is decided by the plan behind the key, so a cache keyed on the
address alone hands a max-tier caller a free-tier answer - which reads as "not
flagged" rather than "not included". That is the absent-versus-false trap served
from our own disk. The bucket is `sha256(key)[:12] + "|" + host`; the key itself
never reaches disk. Within it an answer to a `--user-agent` lookup is stored
under its address plus a hash of the agent (1.17.0), since it carries that
agent's verdict: keyed on the address alone, Googlebot's `verified` would be
served to a lookup sending another agent, or none. `cache_test.go` pins both halves through `NewClient`, not
only in `cacheBucket`: tests of that function alone stay green when `NewClient`
opens the cache under an empty key, one bucket for every credential, or without
the base URL, one for every deployment. The `[:12]` is
pinned in `config_test.go` instead, because every test here passes on a
one-character fingerprint - the two keys they sample differ at any width.

**A capped answer is printed, then fails the command** (2.0.0). sdk-go v6 raises
`quota_exceeded` for an answer with `cap_reached` true, the answer as the error's
`Result`: `capped()` keeps both in `Answer`, `runLookup` prints it as any answer
and returns its error once the rest is written, and `lookupEach` never reads it
as a spent allowance, whose error has no `Result`. Since 2026-12-04 the API sends no capped answer: past
any quota, a free key's included, it answers `429` without `Retry-After`, the spent case, which
`lookupEach` stores in `spent` and answers every later address with unsent (a paid batch fails the
chunk). The capped path stays for an older API's answer. A cache entry carries
`v`, and one of another number is a miss: before 2 (2.0.0) a left-out `is_vpn` or `asn.type` was
kept as `false` or `""`, which v6's pointers would serve as answered, and before 3 (2.5.0) a proxy
object had no `match`, which read as off the plan. Raise it whenever sdk-go gains a member of an
object the answer already had.

**Bulk is chunked, never collected.** `runLookup` pulls addresses through
`iputil.WalkAddrs` into batches of 10,000 and emits each batch before reading
the next, so memory is bounded by the chunk rather than by what was typed. A
single `8.0.0.0/8` argument is 16.7 million addresses. The SDK's own
in-memory cache is switched OFF for the same reason; the disk cache is the one
that survives a process anyway.

**A typed argument that parses as nothing is an error; a list's entry that does is skipped and counted.**
`checkArgs` names the first, exit 1, before any lookup (1.9.0): skipped, a misspelled file argument
looked up the rest and exited 0. A list's header is normal, so `noteSkipped` ends with one line on
standard error and the exit status stays (2.3.0).

**Beside an address or a file, standard input is read only where an argument is `-`** (2.3.0).
Reading both waited for good on the pipe a CI step or Node's `spawn` leaves open, holding the answer
cache's lock, and took a shell loop's own list on its first turn. `listInput` sets it for both
lookup commands, with `LooseLists`: in a list a comma separates two addresses, while typed as an
argument it still writes a range.

**A session is stored with the API its sign-in used**, whichever of `--base-url`,
`VPNDETECTION_BASE_URL`, its old address and the default that was (2.3.0). Stored with another,
`logout` sent the refresh token to a server that never issued it, and the key went there once the
variable was unset. The default is written out too: an empty `base_url` is an older version's, and
takes the variable's. A sign-in a new one replaces, or `session rm` removes, is revoked as `logout`
does it, since its token is dropped with it; each sign-in is a grant of its own on the server, so
the new one stands.

**One address or many is decided by the resolved COUNT**, not by argument shape.
`10.0.0.1/32` is one and prints the readable block; `10.0.0.0/30` is four and
prints JSON. The writer is opened only once the first chunk is in hand, which is
what makes that decidable without buffering the whole input.

**An unanswered address's error goes where its format has room.** JSON, JSON
Lines and YAML carry `{"error": ...}` in place of the answer and the readable
block prints it under the address; CSV, whose header an `error` column would
change, keeps a row of the address alone and writes `err: <ip>: <error>` to
`Opts.Errors`, standard error (1.15.2: until then nothing printed it).

**A field joins `lib.Columns` at its END, never beside its object's other
fields**, because that order is the CSV header and a caller's column indexes
must not move; the readable block lists it with its object all the same.
Three exceptions were chosen, not followed, each moving every column after it:
1.10.0 put `is_pubproxy` at column 11 with the other flags, 1.13.0 each
`provider_name` right after its object's `provider`, and 1.16.0 `is_bot` after
`is_cdn` and `bot.*` after `cdn.*`, the answer's order. 2.1.0 appended `is_ispproxy` and `ispproxy.*`
but lists them after `mobproxy` in the readable block, the answer's order,
which `placedAfter` in `TestFlagsAndObjectsFollowColumns` records: that test
fails when `Flags` or `Objects` misses a flag or object Columns gains, or lists
one apart from its family, and `TestColumnsAreTheSDKsFields` on the sdk-go bump
that brings a field the list does not name.
Since 1.15.0 the readable order is no longer Columns': `Objects` holds each
flag's detail in `Flags`' order, then location, asn, company and abuse, and the
block ends with `cap_reached`, though its column, 87, is not the last: 2.0.0, a
major, dropped `trial_expired` before it. A field the API stopped serving keeps
its column otherwise, as `retired`: `vpn.method`, gone from sdk-go v6, which
`TestColumnsAreTheSDKsFields` exempts and the readable block leaves out unless
`-f` names it alone (`--show-absent` and `-f vpn` skip it, 1.15.2). `cap_reached` is retired
too, from 2.5.0: the API stopped sending it on 2026-12-27.
2.5.0 appended `resproxy.match` and `mobproxy.match`. The SDK's one type for the proxy objects
gives `dcproxy` a `match` as well, which the API never answers, so it is no column and that
test exempts it by name.
`web` is one column holding a list, whose entries the readable block prints as rows, `web.port` and on, then
`web.2.port` (2.4.0): `WebFields` orders them, and a test holds it to the SDK's fields.
`--show-absent` lists `user_agent` only for a lookup that sent an agent (`Opts.AgentSent`):
without one no plan answers it, so a `-` there would blame the plan.

**What a looked-up server chose never reaches a terminal raw**: `printable` spells
out the control characters of a banner, a title or a certificate's name in the
readable block, and in CSV when standard output is a terminal (2.4.0). JSON escapes them
everywhere (2.5.0, `PrintableJSON`), which changes nothing it means: `encoding/json` leaves DEL,
U+0080 to U+009F and the bidi controls raw. YAML leaves a bidi control raw, which its library
prints. A field with text of such a server's needs nothing more, unless a new format prints it.

**`--field` names what the plan leaves out on standard error** (`leftOutNote`,
2.4.0), since `{}` reads as an address with nothing there. `LeftOut` exempts a
field that is missing for another reason; one the API adds joins it there.

**The subcommand is found by scanning, not by `os.Args[1]`**, which reads
`vpndetection --session work db list` as a lookup of `--session`. `commandArg`
skips each value-taking flag's value, so a session named `database` is no command.

**`delivery`, `usage` and `key` change an organization's account** (2.6.0), so each change goes through
`confirm`: with no terminal and no `--yes` it says what it would do and sends nothing. The API names no
permission in a `403 FORBIDDEN`, so each command passes `explainAccount` the one it takes. A config is
replaced whole, so `delivery update` reads the present one and sends it back with what was named changed.
`key rotate` opens `--key-file` before the request, and prints a secret it can't write there: once the API has
answered, the old key is dead. `delivery update` never reads `VPNDETECTION_DELIVERY_SECRET`, which a shell
that ran `add` still holds, since a credential returns the destination to a draft.

**Every SDK client is built with `namedHTTPClient()`**, which puts
`vpndetection-cli/<version>` ahead of the SDK's `vpndetection-go/<version>` in
the User-Agent, and keeps the SDK's 30 s timeout, which applies only when no
client is passed. `NewClient` and `signInAPI` are the two today, and
`TestEveryRequestNamesTheCLIThenTheSDK` covers those two only: a third
`vpndetection.New` without it sends the SDK's name alone.

**The only container build is `ghcr.io/vpndetection-io/cli`**, by the release
workflow's `docker` job. Docker Hub's `vpndetection/cli` is that image copied
by digest (`imagetools create`) in a job of its own, so a Docker Hub failure
cannot cost ghcr; it skips with a warning while `DOCKERHUB_USERNAME` or
`DOCKERHUB_TOKEN` is unset, and `scripts/update-dockerhub.sh` sets its page
from `dockerhub/overview.md` on every run. There is no build targeting a
private registry: a script naming one cannot live in a public repo, and the
pre-push leak gate refuses it. Anything internal pulls the public image.

**The snap holds the release's own linux archives, never a build of its own**: `scripts/update-snap.sh`
fills `snap/snapcraft.yaml.tmpl` and packs one tree per architecture, since snapcraft's destructive mode
builds in place. An upload leaves the store page's icon alone; `snapcraft upload-metadata --force` sets it.
Its settings go in `$SNAP_USER_COMMON`, since each update copies the default place, API keys included, and a
logout would leave the copy. `completion` knows the snap by `SNAP_NAME`: its home is no shell's.

## Gotchas hit building it

- **A download is checked against the checksum taken BEFORE it** (1.11.4). The
  download is of the build live when it starts, so a checksum fetched after a
  long transfer could name a build published meanwhile and call a good file bad;
  a mismatch asks once more, for a build that went live between the two
  requests. `TestDownloadVerifiesAgainstTheChecksumTakenBeforeIt` holds the
  order.
- **A download arrives in `<out>.part`, locked from before its first byte until
  it is moved** (2.4.0): two runs to one file otherwise swap bytes between one's
  check and its move. After the lock, `stillAt` asks whether the name still means
  the file that was locked, since the run before may have moved it into place in
  between. Never close it before the rename, which drops the lock: on Windows
  `openShared` is what lets an open file be renamed. A whole file that can't go
  into place is kept as `<out>.unchecked` (2.5.0), since the next run empties the
  `.part`. The lock differs by system
  (`lock_*.go`), so ci.yml's `systems` job runs the tests on Windows too.
- **Two Go versions: the BUILD and the FLOOR.** The Dockerfile, `release.yml`,
  and ci.yml's cross and govulncheck legs build on an exact patch, 1.27.5; move
  all four together, since govulncheck judges the Go that ships. A Go patch
  that fixes an advisory reachable here is that bump plus a patch release, with
  no code change and nobody's review: an unpinned build would ship it only with
  the next tag, and a scanner reading the installed binaries lists the
  advisories until then. A new LINE moves them too, once the old one leaves
  support; read its Ports notes first. The oldest macOS the build Go runs on (13
  Ventura for 1.27) is stated in three more places that move with it: the
  README, `dist/macos.sh` and the formula template's `depends_on macos:`.
  `go.mod` is the floor, 1.26 like every Go module here, proven by ci.yml's
  1.26 leg.
- **A test takes its config directory from `isolateConfig`**, never `XDG_CONFIG_HOME` alone, which Go
  reads on Linux only: on a Mac the tests then share, and write, the developer's real settings. ci.yml's
  `systems` job runs them there.
- **`windows/arm` is gone.** Go no longer supports 32-bit Windows on ARM, and
  asking for it fails the whole cross-compile run rather than skipping.
- **A database command opens no answer cache** (2.5.0, `fNoCache` in `cmdDatabase`):
  a long download would hold the lock below for its whole length.
- **bbolt takes an exclusive lock on the cache file.** A second invocation while
  a long `bulk` is running waits two seconds, warns, and continues without the
  cache. That is deliberate - a cache is an optimization and must never be the
  reason a lookup fails - but it does mean concurrent runs do not share it.
- **A command lives in FOUR places, and changing one drifts the rest silently.**
  The dispatch `switch` in `main.go`, the `subcommands` map beside it,
  `completions.go`, and the help text (plus the README). `printHelpWhoami`
  shipped `$ vpndetection --session work me` for two releases after `me`
  stopped being a command, and it answers "no addresses found in the input"
  rather than naming an unknown command. Only the flag side is gated, by
  `completions_test.go`: it fails when a help lists a flag its completion does
  not offer, after `login`'s `--paste` and `--no-browser` and then `database`'s
  `--retries` each shipped uncompleted, and when completion and `valueFlags`
  disagree on whether a flag takes a value, which since libgo-complete 1.0.2
  decides what is offered after it. After any surface change, still diff
  `--help` against `subcommands` and the README.
- **Check an advisory against a release binary, not against `go.mod`.** Most of
  the module graph never links - gin and echo arrive through
  `oapi-codegen/runtime` - so `go version -m` on a release binary is the set that
  ships. Releases are stripped, so whether a flagged symbol is actually linked
  takes `go tool nm` on an unstripped build for each affected GOOS.
- **Chocolatey has no 1.2.0 through 1.3.1, nor 1.10.0.** Each of the first was
  refused (`403`) while 1.1.0, the first version, sat in moderation; once it
  was approved (2026-09-24) only the latest tag, 1.3.2, went out. 1.10.0 sat
  Waiting on a failure of Chocolatey's own validator, replaced by 1.10.1 the
  next day, until Chocolatey closed it as stale (2026-11-23). The package is
  trusted since 1.6.0: a version that passes the automated checks is approved
  with no human, its virus scan Flagged by 1-5 detections, a note that blocks
  nothing.
