# [<img src="https://s3.vpndetection.io/vpndetection-public/brand/mark.svg" alt="VPNDetection" height="28"/>](https://vpndetection.io/?utm_source=readme&utm_medium=referral&utm_campaign=cli) VPNDetection CLI

[![release](https://img.shields.io/github/v/release/vpndetection-io/cli)](https://github.com/vpndetection-io/cli/releases)
[![license](https://img.shields.io/github/license/vpndetection-io/cli)](LICENSE)

The official command line interface for the [VPNDetection](https://vpndetection.io/?utm_source=readme&utm_medium=referral&utm_campaign=cli) API.

Look up what an IP address is - a VPN exit, a hosting or CDN range, a bot, a Tor node, a privacy relay, or a residential, datacenter, ISP or mobile proxy - one address at a time or a few million, and download the licensed databases.

![The CLI looking up one address, then a list of four piped in as CSV](https://raw.githubusercontent.com/vpndetection-io/cli/main/assets/demo.gif)

## Getting Started

Start with a free key: `vpndetection signup` creates an account and signs this machine in. A free key answers whether an address is a VPN, a Tor node, a relay or anycast, where it is, the AS that announces it and its hostname, one address per request, on your organization's quota. Past the quota a lookup is refused, and exits 1, until the quota resets. A paid plan answers more fields, at the volume you need, and looks addresses up in batches of up to 1,000. See [pricing](https://vpndetection.io/pricing?utm_source=readme&utm_medium=referral&utm_campaign=cli).

### macOS

```bash
brew trust vpndetection-io/tap
brew tap vpndetection-io/tap
brew install vpndetection
```

Homebrew won't load a formula from a third-party tap until you trust it. Skip that first line and it fails with `invalid syntax in tap!`, which is misleading: the formula is fine. `brew trust` arrived in Homebrew 7, so run `brew update` first if it comes back as an unknown command.

The CLI needs macOS 13 Ventura or later. [1.2.0](https://github.com/vpndetection-io/cli/releases/tag/v1.2.0) is the last release that runs on macOS 12 Monterey.

### Debian / Ubuntu

Install from our apt repository, which keeps the CLI up to date with `apt upgrade`:

```bash
sudo install -d -m 0755 /etc/apt/keyrings
curl -fsSL https://apt.vpndetection.io/public.key | sudo tee /etc/apt/keyrings/vpndetection.asc > /dev/null
echo "deb [signed-by=/etc/apt/keyrings/vpndetection.asc] https://apt.vpndetection.io/ /" | sudo tee /etc/apt/sources.list.d/vpndetection.list
sudo apt update && sudo apt install vpndetection
```

The repository is signed by the key with fingerprint `C3C925C1865A4A1044BAAF0A3D9720189DDF8688`, and apt refuses an index it did not sign. If you added the repository with `[trusted=yes]` before, replace that line with the one above: apt still installs from it, but warns on every update that it cannot check the signature.

Or install a single `.deb` without the repository:

```bash
curl -Ls https://github.com/vpndetection-io/cli/releases/latest/download/deb.sh | sh
```

### Windows

```powershell
winget install VPNDetection.CLI
```

Or with Chocolatey:

```powershell
choco install vpndetection
```

Or install for the current user, which needs no admin rights:

```powershell
iwr -useb https://github.com/vpndetection-io/cli/releases/latest/download/windows.ps1 | iex
```

### Docker

```bash
docker run --rm -e VPNDETECTION_API_KEY ghcr.io/vpndetection-io/cli 146.70.116.130
```

The same image is on Docker Hub as `vpndetection/cli`. A container has no signed-in session, so pass your API key from the environment, and add `-i` to pipe a list in:

```bash
docker run --rm -i -e VPNDETECTION_API_KEY vpndetection/cli bulk --csv < addresses.txt > answers.csv
```

### Using `go install`

```bash
go install github.com/vpndetection-io/cli/v2@latest
```

The binary is named after the module, so rename it to `vpndetection` if you want the examples below to read the same.

### Using `curl` / `wget`

Binaries are published for 23 platform and architecture pairs on the [releases page](https://github.com/vpndetection-io/cli/releases). Pick yours:

```bash
# Linux amd64; for Windows use ".zip" instead of ".tar.gz"
curl -LO https://github.com/vpndetection-io/cli/releases/download/v2.1.4/vpndetection_2.1.4_linux_amd64.tar.gz
tar -xzf vpndetection_2.1.4_linux_amd64.tar.gz
sudo mv vpndetection /usr/local/bin/
```

macOS has a one-line installer that picks the right architecture for you:

```bash
curl -Ls https://github.com/vpndetection-io/cli/releases/latest/download/macos.sh | sh
```

Note that the binaries are not code-signed, so macOS Gatekeeper will ask before running one the first time, and Windows SmartScreen may warn.

### From source

```bash
git clone https://github.com/vpndetection-io/cli
cd cli
./scripts/build.sh
```

The result lands in `build/`. Go 1.26 or newer.

## Quick Start

### Default help message

Invoking the CLI with nothing shows what it can do:

```console
$ vpndetection
Usage: vpndetection <ip | cidr | range | file>... [<opts>]
       vpndetection <cmd> [<opts>] [<args>]
...
```

### Login

Your key decides which fields an answer carries and the quota your lookups count against. `vpndetection login` opens your browser, you confirm a short code, and you pick which of your API keys this machine should hold:

```console
$ vpndetection login
opened your browser to finish signing in.

  https://app.vpndetection.io/device

and confirm this code:  MA8A-T2WQ

waiting for you to approve...
stored key mk_9************************************Etjx in session "default", now active
```

Nothing is typed or pasted here, so the key never reaches your shell history. If no browser opens, the URL is printed and you can open it anywhere, including on your phone - which is what makes this work over SSH.

`vpndetection signup` is the same thing with the sign-up page first, so a new account and a working CLI are one step.

For a CI job, set `VPNDETECTION_API_KEY` in the job's environment from your CI's secret store instead. Every command reads it, so nothing is stored on the runner, and the key never sits on a command line, where every account on the machine can read it from the process list:

```console
$ export VPNDETECTION_API_KEY=...
$ vpndetection 146.70.116.130
```

`vpndetection login --paste` prompts for one without opening a browser, and `vpndetection logout` signs this machine out, which ends the authorization rather than only deleting the local file.

### My IP

```console
$ vpndetection myip
ip        146.70.116.130
is_bogon  false
is_vpn    true
```

This is the address our edge observed, so behind a proxy or a VPN it reports the exit you left through.

### Any IP

```console
$ vpndetection 146.70.116.130
ip                     146.70.116.130
is_bogon               false
is_vpn                 true
is_hosting             true
is_relay               false
is_tor                 false
is_cdn                 false
is_bot                 false
vpn.provider           mullvad
vpn.provider_name      Mullvad
vpn.last_seen          2026-09-12
hosting.provider       m247
hosting.provider_name  M247
hosting.confidence     high
```

Private, reserved and documentation addresses are answered locally without a request, so they cost nothing and work offline.

### Piping

Addresses can come from standard input, and from arguments, at the same time:

```console
$ cat addresses.txt | vpndetection
$ vpndetection 1.1.1.1 8.8.8.0/24 9.9.9.1-9.9.9.9 addresses.txt
```

Anything resolving to more than one address prints JSON keyed by address; a single address prints the readable block. That follows the resolved **count**, so `10.0.0.1/32` is one and `10.0.0.0/30` is four.

### Field filter

```console
$ vpndetection 146.70.116.130 -f is_vpn
is_vpn  true

$ vpndetection 146.70.116.130 -f is_vpn,vpn.provider
is_vpn        true
vpn.provider  mullvad

$ vpndetection 146.70.116.130 -f vpn          # the whole object
```

It applies to every format. JSON, JSON Lines and YAML keep the answer's nesting, and leave out a field the answer does not carry:

```console
$ vpndetection bulk 146.70.116.130 1.1.1.1 --jsonl -f ip,is_vpn,vpn.provider
{"ip":"146.70.116.130","is_vpn":true,"vpn":{"provider":"mullvad"}}
{"ip":"1.1.1.1","is_vpn":false,"vpn":{}}
```

### Bulk

`bulk` always prints the machine format, whatever the count, which is what a script wants:

```console
$ vpndetection bulk 8.8.8.0/24 --csv > answers.csv
$ vpndetection bulk addresses.txt --jsonl | jq -r 'select(.is_vpn) | .ip'
```

Bulk runs stream: nothing is held in memory beyond one batch, so a `/8` is a long command rather than an impossible one, and output starts immediately. With no arguments at a terminal it reads addresses you type, one per line, ending at a blank line.

Output formats are `--pretty`, `--json`, `--jsonl`, `--csv` and `--yaml`.

### Crawler verification

`--user-agent` sends a visitor's User-Agent with every address, and on a plan that includes it each answer's `user_agent` names the agent, its kind, and whether this address bears it out: `verified`, `spoofed`, `unverifiable` or `not_bot`. So a request claiming to be Googlebot can be checked against the address it came from:

```console
$ vpndetection bulk 66.249.66.1 146.70.116.130 -f ip,user_agent --csv \
    --user-agent 'Googlebot/2.1 (+http://www.google.com/bot.html)'
ip,user_agent.agent,user_agent.kind,user_agent.verdict
66.249.66.1,Googlebot,bot,verified
146.70.116.130,Googlebot,bot,spoofed
```

One agent goes with every address in a run.

### Exit status

A lookup exits 1 when any address could not be answered, and 0 when every one was. Whatever went wrong - a key the API refused, a spent quota, the API out of reach - that address gets its error in the output, in place of its answer, and every other address is answered as usual. A script that can live with gaps adds `|| true` and finds them in the output:

```console
$ vpndetection bulk addresses.txt --jsonl > answers.jsonl || true
$ jq -r 'select(.error) | .ip' answers.jsonl
```

Once your organization's quota is used, the API refuses lookups until the quota resets, and the command exits 1 with that error. `vpndetection whoami` shows how much of the quota is used and when it resets.

CSV has no column for an error, so with `--csv` a failed address's row holds the address alone, and its error goes to standard error.

### Sessions

Credentials are stored in named sessions, so one machine can hold several organizations' keys and switch between them without logging in again:

```console
$ vpndetection login --session work
$ vpndetection login --session acme --base-url https://api.example.com
$ vpndetection session list
   NAME     KEY                      API                      LAST USED
   acme     mk_4***************mnop  https://api.example.com  never
*  default  mk_1***************abcd  default                  2h ago
   work     mk_9***************wxyz  default                  never

$ vpndetection session use work
$ vpndetection --session work 146.70.116.130    # one command, without switching
```

`--base-url` points a session at another deployment of the API; a session without one talks to `https://api.vpndetection.io`.

A key can also come from `--key` or the `VPNDETECTION_API_KEY` environment variable, in that order of precedence. The config file is written `0600` inside a `0700` directory.

### Plan and usage

```console
$ vpndetection whoami
key          mk_1************************abcd
from         session default
api          https://api.vpndetection.io
org          85bb51e4-2eb6-4a31-8e4d-02ba8b98fe61

plan         <your plan>
fields       <its field tier> tier

used         412,908 of 1,000,000
             [################                        ] 41.3%
past it      a lookup is refused, and exits 1, until the quota resets
resets       2026-10-04T07:00:00Z (in 20d)
```

With overage turned on in Billing, lookups past the quota are billed as overage, and `overage cap` shows the cap you set, past which a lookup is refused; `overage` says when there is none. Also spelled `entitlement`. Usage counts from the anniversary of your subscription, or of your organization's creation on the free plan, not the calendar month and not the billing period, and it is the same number a lookup is gated on.

### Databases

The same classifications, published as files you host yourself. Tor IP, Relay IP and Relay Provider are Open: every organization holds a standard license to them, free under [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/), and `db list --json` marks each one `"open": true`. Every other database is licensed by contract. A download needs a key carrying the `db.download` scope.

```console
$ vpndetection db list
ID         NAME    LICENSE   STANDING    TERM
vpn_ip_v1  VPN IP  standard  licensed    renews 2027-01-04
tor_ip_v1  Tor IP  standard  licensed
cdn_ip_v1  CDN IP            unlicensed

$ vpndetection db metadata vpn_ip_v1
$ vpndetection db download vpn_ip_v1
$ vpndetection db download tor_ip_v1 --format mmdb tor.mmdb
$ curl -fL "$(vpndetection db url vpn_ip_v1)" -o vpn_ip_v1.csv.gz
```

Downloads are verified against the published sha256 and land through a `.part` file, so an interrupted transfer never leaves a truncated file that reads as a whole database.

## Auto-Completion

Auto-completion is supported for at least the following shells:

```
bash
zsh
fish
```

It completes commands, flags, the values flags take, field names, and the session names this machine actually holds.

NOTE: it may work for other shells as well, because the implementation is in Go and is not shell-specific.

### Installation

Installing auto-completions is as simple as running one command, which covers `bash`, `zsh` and `fish`:

```bash
vpndetection completion install
```

Start a new shell afterwards to pick it up.

Installed with Homebrew, and ran this on a version before 2.1.4? After you upgrade, run `vpndetection completion uninstall`, then `vpndetection completion install`, once. Older versions pointed your shell at a file that `brew upgrade` deletes, so pressing Tab prints `No such file or directory`.

If you want to customize the installation (for example when the auto-installation does not work as expected), you can request the completion line for each shell instead:

```bash
# get bash completion script
vpndetection completion bash

# get zsh completion script
vpndetection completion zsh

# get fish completion script
vpndetection completion fish
```

`vpndetection completion uninstall` removes it again.

### Shell not listed?

If your shell is not listed here, you can open an issue.

Note that as long as the `COMP_LINE` environment variable is provided to the binary itself, it will output completion results. So if your shell provides a way to pass `COMP_LINE` on auto-completion attempts to a binary, then have your shell do that with the `vpndetection` binary itself.

## Data

How much you get back per lookup depends on the plan behind your key. See the [plans](https://vpndetection.io/pricing?utm_source=readme&utm_medium=referral&utm_campaign=cli) for what each includes. All examples in this document use a key with everything enabled.

A paid plan that includes it names whose bot uses an address `is_bot` flags: its operator, its user agents, what they do and whether the operator vouches for it. In CSV `is_bot` follows `is_cdn`, and the `bot` columns follow the `cdn` ones.

A lookup sent with `--user-agent` gets `user_agent` on a paid plan that includes it: the agent it names, its kind and whether the address bears it out. Its three columns are empty for a lookup sent without one.

A paid plan that includes it also says whether the address is an ISP proxy, `is_ispproxy`: a proxy server in a datacenter, on address space an internet service provider registers or announces. Its `ispproxy` detail names the proxy network, the first and last day the address was listed, and a confidence of `high`, `medium` or `low`. The readable output lists it beside the other proxies; in CSV its columns are the last, after `user_agent`'s, so no earlier column moves.

A paid plan that includes them also says whether the address is a mobile carrier's or a satellite link's and whether it runs SSH, SMTP, a web server, an open DNS resolver or BitTorrent, each with its detail, plus its city, the company using it and its abuse contact. In CSV these columns come after `cap_reached`, so no earlier column moves, and `web` is one column holding its list as JSON.

**A field your plan does not include is missing from the answer, not `false`.** `is_tor` absent means we did not check; `is_tor: false` means we checked and it is not a Tor node. The readable output prints only what you were served; CSV writes an empty cell for absent and the literal `false` for false. `--show-absent` renders the lot.

Each answer to a key carries `cap_reached`, which is `false`: past your organization's quota a lookup is refused rather than answered with fewer fields, as Exit status describes.

## Caching

Answers are cached on disk, so looking the same address up twice costs one request rather than two.

```bash
vpndetection cache info
vpndetection cache clear
vpndetection --nocache 146.70.116.130
vpndetection config list
vpndetection config cache=disable cache_ttl=24h
```

Entries are partitioned by **credential**, because which fields an answer carries depends on the plan behind the key - one key's answers are never served to another's. An answer to a lookup sent with `--user-agent` is cached for that agent alone, since it carries that agent's verdict. Clearing empties every partition.

## Color Output

### Disabling color output

The CLI respects either the `--nocolor` flag or the [`NO_COLOR`](https://no-color.org/) environment variable to disable color output.

### Color on Windows

To enable color support for the Windows command prompt, run the following to enable [`Console Virtual Terminal Sequences`](https://docs.microsoft.com/en-us/windows/console/console-virtual-terminal-sequences):

```cmd
REG ADD HKCU\CONSOLE /f /v VirtualTerminalLevel /t REG_DWORD /d 1
```

You can disable this by running the following:

```cmd
REG DELETE HKCU\CONSOLE /f /v VirtualTerminalLevel
```

## Other Libraries

There are official VPNDetection client libraries available for many languages including PHP, Python, Go, Java, Ruby, and many popular frameworks such as Django, Rails, and Laravel. See our GitHub at https://github.com/vpndetection-io for more.

## About VPNDetection

VPN Detection API: Accurate anonymity detection identifying VPNs, residential proxies, hosting servers, Tor nodes, CDNs, relays and more.

[<picture><source media="(prefers-color-scheme: dark)" srcset="https://s3.vpndetection.io/vpndetection-public/brand/logo-dark.svg"><img src="https://s3.vpndetection.io/vpndetection-public/brand/logo.svg" alt="VPNDetection" height="40"/></picture>](https://vpndetection.io/?utm_source=readme&utm_medium=referral&utm_campaign=cli)

## License

This project is licensed under the [MIT License](LICENSE).
