# [<img src="https://s3.vpndetection.io/vpndetection-public/brand/mark.svg" alt="VPNDetection" height="28"/>](https://vpndetection.io/?utm_source=readme&utm_medium=referral&utm_campaign=cli) VPNDetection CLI

[![release](https://img.shields.io/github/v/release/vpndetection-io/cli)](https://github.com/vpndetection-io/cli/releases)
[![license](https://img.shields.io/github/license/vpndetection-io/cli)](LICENSE)

Look up an IP address, a range or a file of a few million from your terminal: VPN, proxy, Tor, relay, server or bot, as text, CSV or JSON. This is the official command line of [VPNDetection](https://vpndetection.io/?utm_source=readme&utm_medium=referral&utm_campaign=cli), a single binary for Linux, macOS, Windows and the BSDs.

![The CLI looking up one address, then a list of four piped in as CSV](https://raw.githubusercontent.com/vpndetection-io/cli/main/assets/demo.gif)

## Getting Started

Somebody spent last night guessing coupon codes in your shop, and the access log has the address behind every guess. This counts what those addresses were:

```bash
grep 'POST /coupon' access.log | awk '{print $1}' | sort -u |
    vpndetection bulk --csv -f is_relay,is_tor,is_vpn | sort | uniq -c
```

```text
     27 false,false,false
     90 false,false,true
     36 false,true,false
      1 is_relay,is_tor,is_vpn
      6 true,false,false
```

The line that was counted once is the CSV's header, and it names the columns. Addresses that got no answer would be counted as `,,`. The night is made up, but its 159 addresses are real: 90 of them are VPN servers and 36 are Tor nodes. Honest customers use both, so **limit** what comes from there to a few wrong codes an hour, and keep the form open. The six in the last line came through a privacy relay, as an iPhone does with iCloud Private Relay, and hide nothing on purpose. Leave them alone, whatever their other columns say.

That took a free key. Once the tool is installed, `vpndetection signup` opens your browser, makes the account (no card) and signs this machine in. If you have an account, `vpndetection login` does the second half.

## Install it

Already have it? If `vpndetection version` prints anything from 1.11.0 to 1.17.1, update it the way you installed it. With a free key, those releases print `server_error (HTTP 200)` instead of an answer, because they expect a field that a free key's answers leave out.

### macOS

```bash
brew trust vpndetection-io/tap
brew tap vpndetection-io/tap
brew install vpndetection
```

Homebrew won't load a formula from somebody else's tap until you trust it. If yours says `invalid syntax in tap!` or doesn't know `brew trust`, it's an old one, so run `brew update` and start again. To do without Homebrew:

```bash
curl -Ls https://github.com/vpndetection-io/cli/releases/latest/download/macos.sh | sh
```

You need macOS 13 Ventura or newer. On macOS 12, take [1.2.0](https://github.com/vpndetection-io/cli/releases/tag/v1.2.0), the last release that runs there.

### Debian and Ubuntu

```bash
sudo install -d -m 0755 /etc/apt/keyrings
curl -fsSL https://apt.vpndetection.io/public.key | sudo tee /etc/apt/keyrings/vpndetection.asc > /dev/null
echo "deb [signed-by=/etc/apt/keyrings/vpndetection.asc] https://apt.vpndetection.io/ /" | sudo tee /etc/apt/sources.list.d/vpndetection.list
sudo apt update && sudo apt install vpndetection
```

After that, `apt upgrade` brings each new release. The key's fingerprint is `C3C925C1865A4A1044BAAF0A3D9720189DDF8688`. If your sources still have a line of ours with `[trusted=yes]`, put the one above in its place, or every update will warn that it can't check the signature.

For the package alone, without the repository:

```bash
curl -Ls https://github.com/vpndetection-io/cli/releases/latest/download/deb.sh | sh
```

### Windows

```powershell
winget install VPNDetection.CLI
```

With Chocolatey it's `choco install vpndetection`, from an administrator's shell. This script needs neither tool, and installs for your account alone:

```powershell
iwr -useb https://github.com/vpndetection-io/cli/releases/latest/download/windows.ps1 | iex
```

### Docker

```bash
docker run --rm -i -e VPNDETECTION_API_KEY ghcr.io/vpndetection-io/cli bulk --csv < addresses.txt > answers.csv
```

The container knows nothing of a sign-in on your machine, which is why the key comes from the environment. `-i` lets the list in. Docker Hub has the same image as `vpndetection/cli`.

### Any other system

The [releases page](https://github.com/vpndetection-io/cli/releases) has a binary for each, FreeBSD, OpenBSD, NetBSD and Solaris among them. On a 64-bit Linux:

```bash
curl -LO https://github.com/vpndetection-io/cli/releases/download/v2.7.1/vpndetection_2.7.1_linux_amd64.tar.gz
tar -xzf vpndetection_2.7.1_linux_amd64.tar.gz
sudo mv vpndetection /usr/local/bin/
```

The binaries aren't code-signed, so macOS and Windows may ask before they run one for the first time. If you'd rather compile it, `go install github.com/vpndetection-io/cli/v2@latest` leaves a binary called `cli`, which you'll want to rename, and `./scripts/build.sh` in a clone puts one in `build/`. Both take Go 1.26 or newer.

## See who they were

Ninety VPN servers don't have to be ninety people. With a key on [a paid plan](https://vpndetection.io/pricing?utm_source=readme&utm_medium=referral&utm_campaign=cli), the answer names the service behind each one. Save the addresses from above as `guesses.txt`, then:

```bash
vpndetection bulk guesses.txt --jsonl -f vpn.provider_name |
    jq -r '.vpn.provider_name // empty' | sort | uniq -c | sort -rn
```

```text
     34 Mullvad
     32 Surfshark
     24 NordVPN
```

So count wrong codes by service and not by address, or every new server brings a few more guesses with it.

| Add | For |
| --- | --- |
| `--csv` | a spreadsheet or a database: a header, then an address a line |
| `--jsonl` | `jq` and other programs: an answer a line |
| `--json` | one object with the addresses as its keys |
| `--yaml` | the same, held in memory to the end, so not for a long list |
| `--pretty` | reading it yourself |

One address, as in `vpndetection 146.70.102.48`, prints the readable form, and two or more print JSON. `bulk` never prints the readable form unless you ask, so a script gets the same shape for a list of one. `-f` picks fields by name, dotted inside an object, and `-f vpn` takes the whole object. List `ip` first, as in `-f ip,is_vpn`, or a line of CSV doesn't say whose it is.

## Give it a list

Addresses, networks such as `198.51.100.0/24`, ranges such as `198.51.100.7-198.51.100.20` and names of files can all go into one command. A pipe is read when you name nothing else, or where you put a `-`, so `cat more.txt | vpndetection guesses.txt -` takes both lists. Every address in a network is a lookup, so a `/16` takes 65,536 from your quota. Private and reserved ones are answered on your machine and take none. (A log full of them has recorded [your own proxy](https://docs.vpndetection.io/get-started/visitor-address?utm_source=readme&utm_medium=referral&utm_campaign=cli) in place of the visitors.)

**A file or a pipe can be as untidy as a spreadsheet's export.** Commas and semicolons separate addresses there as spaces do, and quotation marks are dropped, so the two that `X-Forwarded-For` left joined by a comma in your log are two lookups. A range in a list needs its hyphen, since `first,last` is two addresses as well. Whatever isn't an address is skipped, and the last line on standard error says how much of that there was and shows the first of it:

```text
skipped 3 entries that are no IP address, the first: "ip_address"
```

That one is a header, which is fine. An address with a typo in it is a visitor you never checked, though the exit code stays the same for both. Something you type yourself has to be an address or a file, so a misspelled file name stops the command.

A long list prints as it goes and doesn't fill your memory. On a paid plan the addresses travel up to 1,000 a request. With a free key each is a request of its own, which is slower and takes the same from your quota. Answers stay on your disk for an hour, so running the same list again costs nothing for the addresses it already has.

`vpndetection myip` takes no list. It looks up the address you're coming from, so on a VPN you see the VPN's.

## In a script, watch the exit code

The command exits with 0 when every address got an answer and with 1 when one of them didn't, whatever the reason. The others are still in the output, and the one that failed has its error there:

```bash
vpndetection bulk addresses.txt --jsonl > answers.jsonl || true
jq -r 'select(.error) | .ip' answers.jsonl > again.txt
```

CSV has no room for an error, so there the address stands in a row of empty cells and the reason goes to standard error. An address with no answer hasn't been cleared, so give it whatever [this moment calls for without one](https://docs.vpndetection.io/get-started/production?utm_source=readme&utm_medium=referral&utm_campaign=cli).

When your organization's quota is used, the rest of the list comes back as `quota_exceeded`. `vpndetection whoami` shows how much of it is used and when it resets.

## Sign in once, or bring a key

`vpndetection login` shows a short code, opens the browser, and asks which of your keys this machine should hold. No key is typed, so none ends up in your shell's history. Over SSH it prints the link, and you can open that on your phone. `login --paste` asks for a key instead. `vpndetection logout` forgets the key and ends the sign-in, though the key itself works until you revoke it [in the console](https://app.vpndetection.io/api/keys?utm_source=readme&utm_medium=referral&utm_campaign=cli).

In a CI job, set `VPNDETECTION_API_KEY` from its secret store and don't log in. `--key` exists as well, but while the command runs, anyone on that machine can read it in the process list.

If you work for two organizations, give each a session:

```bash
vpndetection login --session work
vpndetection --session work whoami    # this once
vpndetection session use work         # from now on
```

A session you name with `--session` is the one used, even when `VPNDETECTION_API_KEY` is set. Without the flag, that variable wins over your sessions. The `from` line of `whoami` says which key you're really using.

## Check a crawler's name against its address

`--user-agent` sends what a visitor called itself along with each address. On a paid plan that includes the verdict, the answer says whether the address bears it out:

```console
$ vpndetection bulk 157.55.39.1 146.70.102.48 --csv -f ip,user_agent \
    --user-agent 'Mozilla/5.0 (compatible; bingbot/2.0; +http://www.bing.com/bingbot.htm)'
ip,user_agent.agent,user_agent.kind,user_agent.verdict
157.55.39.1,bingbot,bot,verified
146.70.102.48,bingbot,bot,spoofed
```

The second one is a VPN server that borrowed the name. Allow the first and refuse the second. One run sends one user agent, so split your log by crawler first, or [do it in code](https://docs.vpndetection.io/guides/verify-crawlers?utm_source=readme&utm_medium=referral&utm_campaign=cli).

## Take the whole list home

```bash
vpndetection db download tor_ip_v1 --format mmdb tor.mmdb
```

That puts the Tor nodes we know of in one file, for a server that shouldn't ask us about each visitor. Without `--format mmdb` you get a gzipped CSV. Tor IP, Relay IP and Relay Provider are open to every organization under [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/). `vpndetection db list` prints the rest and which of them you're licensed for, and [an evaluation](https://vpndetection.io/contact?purpose=evaluation&subject=Evaluation+license&utm_source=readme&utm_medium=referral&utm_campaign=cli) gets you one to try. The key needs the **Download databases** permission, which the console's first key has.

The new file takes the old one's place only once it's complete and matches our SHA-256, so a night that goes wrong leaves you with yesterday's. (When the checksum itself can't be fetched, the command warns you and puts the file in place unchecked. When the file doesn't match and we can't be asked again, it waits beside the old one as `tor.mmdb.unchecked`, or `tor.mmdb.unchecked.1` if something is in the way. A second download to the same file is refused while the first is still running.) [The two lines of cron](https://docs.vpndetection.io/get-started/databases?utm_source=readme&utm_medium=referral&utm_campaign=cli#replace-them-every-night) for that are written out in our docs. `db metadata` says what's in a file, `db downloads` lists what your organization fetched lately, refusals too, and `db url` prints a link for `curl`.

## Have the new file sent to you

With cron, your server asks for the file. A delivery works the other way: we write each new build into your bucket or onto your server, or call a webhook when there is one. Amazon S3 and what is compatible with it, Google Cloud Storage, Azure, SFTP and FTPS all work.

```console
$ vpndetection delivery add gcs bucket=acme-data prefix=ip --database tor_ip_v1:mmdb --name Lake
Add "Lake" (gcs) as a draft: bucket=acme-data, prefix=ip, name=Lake, databases tor_ip_v1:mmdb? [y/N] y
added "Lake", a draft: nothing is delivered until you activate it
...
$ vpndetection delivery test <id>
$ vpndetection delivery activate <id>
$ vpndetection delivery history <id>
```

What `add` prints in place of the dots is your half of the work, ready to paste: the policies for an AWS role, the grant for a Google bucket, the SSH key to allow. `delivery test` then writes a small file there and deletes it, or says which step failed. `vpndetection delivery --help` lists what each kind of place needs. Its password or secret key comes from `--secret-file`, from `VPNDETECTION_DELIVERY_SECRET` or from a prompt, and never from an argument, since your shell keeps those.

The key needs **Manage database delivery**, which no key has until someone who manages deliveries ticks it [in the console](https://app.vpndetection.io/api/keys?utm_source=readme&utm_medium=referral&utm_campaign=cli). [What ends up in your bucket, and in which order](https://docs.vpndetection.io/integrations/database-delivery?utm_source=readme&utm_medium=referral&utm_campaign=cli), is in our docs.

## Before the quota runs out

```bash
vpndetection usage history --since 7d
vpndetection usage top key
vpndetection usage add-alert 90
```

The first counts your organization's requests hour by hour, the second says which key made them, and the third has us email everyone in the organization once 90% of the quota is used. `usage top` also ranks countries, networks and the databases your addresses were found in. Reading takes a key with **See usage**, and changing an alert one with **Manage usage alerts**.

If the quota is simply too small, `vpndetection plans` lists what else is on sale, and `vpndetection plans <plan>` prints a link that someone who manages your billing can open. The command itself buys nothing.

## A smaller key for each server

```bash
vpndetection key add --name web --scope ip.lookup --from 203.0.113.0/24 --key-file web.key
```

If that key is stolen, it only looks addresses up, and only from your own network. It's written to a file that your account alone can open. Without `--key-file` it's printed, and then a CI log or an AI agent's transcript keeps it too. `key rotate` gives the key you're using a new secret and stores it in your session here, but every other place that has the old one stops working within seconds. `key revoke` ends it for good. All three take a key with **Make narrower keys**.

Whatever changes something in your organization asks you first. A script or an agent passes `--yes`, and without it the command says what it would have done and stops.

## Change what it does by default

| Setting | Default | What it sets |
| --- | --- | --- |
| `cache_ttl` | `1h` | how long an answer is kept on disk, for the key that got it |
| `cache` | `enable` | `--nocache` skips it for one run, `vpndetection cache clear` empties it |
| `format` | `pretty` | what a single address prints |
| `concurrency` | `8` | requests under way at a time |
| `retries` | `2` | for a request that failed on the way |

Change one with `vpndetection config cache_ttl=24h`, and see them all with `config list`. `NO_COLOR` or `--nocolor` turns the colors off, and every command explains itself with `--help`.

`vpndetection completion install` teaches bash, zsh and fish to complete commands, flags and field names, from the next shell you open. If you ran it before 2.1.4 on a Homebrew install, run `completion install` once more, or Tab will say `No such file or directory` after an upgrade. To put the lines into your shell's startup file by hand, print them with `completion bash`, `zsh` or `fish`.

We receive the addresses, your key, the tool's version and a user agent if you pass one, never the file they came from. Keys and answers are kept in files that only your account can open.

## An empty cell is not a no

A field your key's plan doesn't answer is left out: blank in CSV, missing in JSON, not printed at all in the readable form unless you add `--show-absent`. It means that nobody checked.

```console
$ vpndetection 192.42.116.16 23.129.64.131 --csv -f ip,is_tor,is_hosting
ip,is_tor,is_hosting
192.42.116.16,true,
23.129.64.131,true,
not on your plan, so left out of the answer: is_hosting (see https://docs.vpndetection.io/get-started/plans-and-fields)
```

Both are Tor nodes, and this free key doesn't say whether they are servers. The last line goes to standard error, so a file you write the answers to holds none of it. [Which plan answers what](https://docs.vpndetection.io/get-started/plans-and-fields?utm_source=readme&utm_medium=referral&utm_campaign=cli) is in our docs.

## Other Libraries

There are official VPNDetection client libraries available for many languages including PHP, Python, Go, Java, Ruby, and many popular frameworks such as Django, Rails, and Laravel. See our GitHub at https://github.com/vpndetection-io for more.

## About VPNDetection

VPN Detection API: Accurate anonymity detection identifying VPNs, residential proxies, hosting servers, Tor nodes, CDNs, relays and more.

[<picture><source media="(prefers-color-scheme: dark)" srcset="https://s3.vpndetection.io/vpndetection-public/brand/logo-dark.svg"><img src="https://s3.vpndetection.io/vpndetection-public/brand/logo.svg" alt="VPNDetection" height="40"/></picture>](https://vpndetection.io/?utm_source=readme&utm_medium=referral&utm_campaign=cli)

## License

This project is licensed under the [MIT License](LICENSE).
