# Changelog

What each release changed for you, newest first. Each line is a commit's summary, linked to its full description and diff. Releases before 1.3.2 are described by the commits between their tags.

## 2.7.3 - 2027-01-02

### Fixes

- On Windows, close the `--key-file` read window on shared-owner shares, block implicit owner `WRITE_DAC` when permissions are restricted, reject Guest and Samba Unix SID owners as shared, and report SID lookup errors with a local-path hint ([`421a69a`](https://github.com/vpndetection-io/cli/commit/421a69acfc9a166fb041fcd9dbca6e9c268cf2e5), [`8c21697`](https://github.com/vpndetection-io/cli/commit/8c216971c93b6e356e0eb2528b7f269e998341b2))

## 2.7.2 - 2027-01-01

### Fixes

- Accept `--json` on `delivery setup <id>` and `delivery setup <id> <item>` while keeping readable setup instructions as the default ([`66f8a2b`](https://github.com/vpndetection-io/cli/commit/66f8a2b421b6bfb456a5d72e2f11eb0869aa478c))
- On Windows, fail closed on `--key-file` permissions when the token's default owner is unavailable or a file system assigns a shared or unverified owner, while keeping Change-only shares readable and never leaving an unreadable key file behind ([`66f8a2b`](https://github.com/vpndetection-io/cli/commit/66f8a2b421b6bfb456a5d72e2f11eb0869aa478c), [`db87f34`](https://github.com/vpndetection-io/cli/commit/db87f346c5a78570dd3ea82774b56973c63413f7))

## 2.7.1 - 2026-12-31

### Fixes

- Name the Standard Webhooks spec and docs page when setting up a webhook delivery, and have `delivery setup <id>` print the setup instructions for any destination ([`8b0f796`](https://github.com/vpndetection-io/cli/commit/8b0f796345acd0186669931e9873172f24d97a32), [`4df13ee`](https://github.com/vpndetection-io/cli/commit/4df13ee0252d0eca7117619bc16ca8f872b45f92))
- Refuse `--json` on plain-text-only account subcommands (`delivery delete`, `delivery resend`, `delivery setup`, `usage delete-alert`, `key revoke`) and empty flag values on `plans` ([`958f005`](https://github.com/vpndetection-io/cli/commit/958f00535982ea19ee17c52d76084ef74d31b6ad))
- Show Azure Blob `sas_permissions` and setup instructions on failing destinations, follow the destination's updated next step after `delivery test`, point failed tests to `delivery setup`, read `VPNDETECTION_DELIVERY_SECRET` on `delivery add sftp` without requiring `auth=password`, and escape control sequences in confirmation prompts and setup output ([`958f005`](https://github.com/vpndetection-io/cli/commit/958f00535982ea19ee17c52d76084ef74d31b6ad), [`4df13ee`](https://github.com/vpndetection-io/cli/commit/4df13ee0252d0eca7117619bc16ca8f872b45f92))
- Hide a printed API base URL carrying `%40` outside userinfo ([`628e448`](https://github.com/vpndetection-io/cli/commit/628e44838aa390587be5cb24f575f6a7b8b94e5b))
- On Windows, keep a key file created from an elevated prompt private to the account that made it ([`4b2d411`](https://github.com/vpndetection-io/cli/commit/4b2d41164991fca9c5dcbc54129e778af529eefe))

## 2.7.0 - 2026-12-30

### Features

- `plans` lists the plans on sale and marks your organization's own, and `plans <plan>` prints a link to each price for a person to open ([`19f43d8`](https://github.com/vpndetection-io/cli/commit/19f43d862e72d71ca87f4d0e14337983f5c9b5bd))

### Fixes

- Refuse an empty --key or --session on the `delivery`, `usage` and `key` commands: `key revoke --key "$UNSET"` ended the stored key instead ([`7f36c6b`](https://github.com/vpndetection-io/cli/commit/7f36c6bafd668afd5d5377e9f4aea5e808858f7e))
- On Windows, write a new key through no link left under the --key-file name, and keep the file readable on a share you signed in to as another account ([`7f36c6b`](https://github.com/vpndetection-io/cli/commit/7f36c6bafd668afd5d5377e9f4aea5e808858f7e))
- Say which session still holds the old secret when `key rotate` can't change the settings ([`7f36c6b`](https://github.com/vpndetection-io/cli/commit/7f36c6bafd668afd5d5377e9f4aea5e808858f7e))

## 2.6.0 - 2026-12-30

### Features

- `delivery` has each new build of a database written to your bucket or server, or announced to a webhook: add a destination, see what to set up on your side, test it, start it and follow it ([`897bbfa`](https://github.com/vpndetection-io/cli/commit/897bbfac489ff866a3d8902a3d017ad9a2f9ccf7))
- `usage` counts and ranks your organization's requests, and manages the emails it gets as it nears its quota ([`897bbfa`](https://github.com/vpndetection-io/cli/commit/897bbfac489ff866a3d8902a3d017ad9a2f9ccf7))
- `key` makes an API key that may do less than the one in use, and rotates or revokes that one ([`897bbfa`](https://github.com/vpndetection-io/cli/commit/897bbfac489ff866a3d8902a3d017ad9a2f9ccf7))

### Fixes

- Leave the user and password of a --base-url out of `whoami`, `session list`, `session show` and the warning for an unknown --session, which printed them ([`a0225ae`](https://github.com/vpndetection-io/cli/commit/a0225ae41e157fbe30587da533c1133185051678))
- Refuse to download into a `.part` file that another account made or that is a hard link, since its owner could change the file after it was checked ([`7d4495a`](https://github.com/vpndetection-io/cli/commit/7d4495ac4aac2c9e2029938d8432064b52441689))
- On Windows, keep a finished download in a shared folder that can't flush a file to disk, where it was deleted ([`7d4495a`](https://github.com/vpndetection-io/cli/commit/7d4495ac4aac2c9e2029938d8432064b52441689))
- Keep a finished download as `<file>.unchecked.1` when `<file>.unchecked` can't be written, and say so when the next download would overwrite it ([`7d4495a`](https://github.com/vpndetection-io/cli/commit/7d4495ac4aac2c9e2029938d8432064b52441689))
- On Windows, stop waiting two seconds on every lookup when the settings file is read-only ([`a0225ae`](https://github.com/vpndetection-io/cli/commit/a0225ae41e157fbe30587da533c1133185051678))
- Follow no redirect that would turn a change into a read, or send it to another host ([`e9965cf`](https://github.com/vpndetection-io/cli/commit/e9965cff96acd90f07f12f5552bba5704080f569))
- Say what to percent-encode when a --base-url is refused for a bare @ ([`ade9c03`](https://github.com/vpndetection-io/cli/commit/ade9c0377c5d76ab5cba456a88bc817895697541))

## 2.5.0 - 2026-12-28

### Features

- Say how a proxy address matched, in `resproxy.match` and `mobproxy.match`: `address` for the address itself, `block` for another one in the same home's or phone's IPv6 block. They are the last two CSV columns, so no other column moves ([`ff7e3ab`](https://github.com/vpndetection-io/cli/commit/ff7e3ab962ab1c9b188bd906130783f1229eb4f9))

### Fixes

- Keep a finished download that can't be moved into place as `<file>.unchecked`, where the next run doesn't empty it ([`c2b4cd8`](https://github.com/vpndetection-io/cli/commit/c2b4cd810ad74dc85800a9c75a346e80970f2c46))
- Keep a finished download in a shared folder that can't flush a file to disk, where each one was deleted ([`c2b4cd8`](https://github.com/vpndetection-io/cli/commit/c2b4cd810ad74dc85800a9c75a346e80970f2c46))
- Create nothing through a link left under the name a download arrives in ([`c2b4cd8`](https://github.com/vpndetection-io/cli/commit/c2b4cd810ad74dc85800a9c75a346e80970f2c46))
- Let lookups use the cache while a database downloads ([`c2b4cd8`](https://github.com/vpndetection-io/cli/commit/c2b4cd810ad74dc85800a9c75a346e80970f2c46))
- Write the control characters JSON printed raw as `\u` escapes, so a looked-up server's title or banner can't drive your terminal ([`1168c3b`](https://github.com/vpndetection-io/cli/commit/1168c3b3bd05f78a45b00ea21d015e42a7eeb0fb))
- Send a sign-in's token or code to no other origin on a redirect, and print a download link only when it is a whole URL ([`ff7e3ab`](https://github.com/vpndetection-io/cli/commit/ff7e3ab962ab1c9b188bd906130783f1229eb4f9))
- Leave `cap_reached`, which the API stopped sending, out of --show-absent ([`ff7e3ab`](https://github.com/vpndetection-io/cli/commit/ff7e3ab962ab1c9b188bd906130783f1229eb4f9))
- Ask the API again for an answer an older version cached, since it has no `match` ([`ff7e3f6`](https://github.com/vpndetection-io/cli/commit/ff7e3f6946075f6280eb42671ac1bcce48378dfc))

## 2.4.0 - 2026-12-27

### Features

- Print each web server an address runs as rows of its own, `web.port` and on, then `web.2.port`, in place of one long line of JSON ([`e2518ba`](https://github.com/vpndetection-io/cli/commit/e2518ba2a03bce885c20255e2555866fbbf07af4))
- Say on standard error when your plan does not include a field you pick with --field ([`e2518ba`](https://github.com/vpndetection-io/cli/commit/e2518ba2a03bce885c20255e2555866fbbf07af4))

### Fixes

- Spell out control characters in the readable block, so a looked-up server's title or banner can't drive your terminal ([`e2518ba`](https://github.com/vpndetection-io/cli/commit/e2518ba2a03bce885c20255e2555866fbbf07af4))
- Do the same for --csv when it prints to a terminal; a file or a pipe gets each cell as it was answered ([`41d859a`](https://github.com/vpndetection-io/cli/commit/41d859a921529e5f1dcb79b9af8c3f8ea01be988))
- Refuse a second download to a file while the first is running, since one could put the other's bytes in place and call them verified ([`d5e6c7d`](https://github.com/vpndetection-io/cli/commit/d5e6c7dd3446eceb0de2382ce6cb1a4edbed0d33))
- Keep the file a download left unchecked when the next one fails, and write through no link in a shared folder ([`41d859a`](https://github.com/vpndetection-io/cli/commit/41d859a921529e5f1dcb79b9af8c3f8ea01be988))
- On Windows, wait for another run that has the settings open instead of failing with "Access is denied" or "used by another process" ([`bdd102a`](https://github.com/vpndetection-io/cli/commit/bdd102a0721843708ef4d26b4b56f4f2b42899bb))
- Send your key to no other host, port or scheme when the API's answer is a redirect, and keep a sign-in written into --base-url out of errors ([`de6a8bf`](https://github.com/vpndetection-io/cli/commit/de6a8bf25ac0038de9dd39640abecfca83ece28d))

## 2.3.1 - 2026-12-26

### Fixes

- Send an old sign-in's token to no --base-url: a new `login --base-url` over it now ends it where it was made ([`9d0ec25`](https://github.com/vpndetection-io/cli/commit/9d0ec25abcdc31621682ca8ab6d5aa086dd33d7b))
- Check a new key at the API it is stored for, not at another session's that holds the same key ([`34a71e8`](https://github.com/vpndetection-io/cli/commit/34a71e8b19347e55faf2bac0a16688e444320b6f))
- Warn when --key is used with a --session that isn't stored, since the key then goes to the default API ([`34a71e8`](https://github.com/vpndetection-io/cli/commit/34a71e8b19347e55faf2bac0a16688e444320b6f))
- After a `-`, read a list file named like a command as a file ([`dbe554a`](https://github.com/vpndetection-io/cli/commit/dbe554a9bc25bc8eb8c705161f6f47470deee2dd))
- Keep a download when no checksum is published for it any more ([`864d7c1`](https://github.com/vpndetection-io/cli/commit/864d7c1ce699d76908fee0f7472eea37e7dfd2cf))

## 2.3.0 - 2026-12-25

### Breaking changes

- With an address or a file given, read a pipe only at a `-`: `cat ips.txt | vpndetection 1.1.1.1` now answers 1.1.1.1 alone and says nothing about the rest, and `cat ips.txt | vpndetection 1.1.1.1 -` answers all of them. With no address or file given, a pipe is read as before ([`e3088fc`](https://github.com/vpndetection-io/cli/commit/e3088fc0defc84c4b39f8cbcbc3459336b8e25af))
- In a file or a pipe, read `first,last` as two addresses, not as the range between them, which `first-last` still is ([`e3088fc`](https://github.com/vpndetection-io/cli/commit/e3088fc0defc84c4b39f8cbcbc3459336b8e25af))
- Keep a key from --key or VPNDETECTION_API_KEY off the active session's API: a script that stores a session only for its address and passes another key now names that session with --session, or sets VPNDETECTION_BASE_URL ([`ac5b973`](https://github.com/vpndetection-io/cli/commit/ac5b973c206c49419a4ec3b339c5b06d11bf23d0))

### Features

- In a file or a pipe, separate addresses at commas and semicolons, drop quotation marks, and say on standard error how much was skipped ([`e3088fc`](https://github.com/vpndetection-io/cli/commit/e3088fc0defc84c4b39f8cbcbc3459336b8e25af))

### Fixes

- Sign in and out at the API of the session being changed ([`6cfddec`](https://github.com/vpndetection-io/cli/commit/6cfddec4eec2b43c5c9402725594ce3d5b8f3ec7))
- Store a sign-in with the API it was made at ([`9a93e1c`](https://github.com/vpndetection-io/cli/commit/9a93e1c09840d028091d6d53b899547710dd4252))
- End a sign-in on the server when another replaces it or it is removed ([`0a487a2`](https://github.com/vpndetection-io/cli/commit/0a487a2c69629167bd4bcf5ced94bc9c2e94c7e2))
- Say when a database key is used from an address it does not allow ([`0355029`](https://github.com/vpndetection-io/cli/commit/035502990b010daf0d335a819e7a6f8ac995992c))
- Keep a download when its checksum can't be asked for again ([`3d7cfd9`](https://github.com/vpndetection-io/cli/commit/3d7cfd92dc9a10a1cec2bed9c833875dff9b5257))
- Take sdk-go v6.4.0: refuse a lookup answer that holds a null ([`5c69048`](https://github.com/vpndetection-io/cli/commit/5c69048051a840e3afb590d42dffc9b501bdcc89))

## 2.2.0 - 2026-12-24

### Fixes

- Answer a free key's whole list when part of it was answered already ([`2d8425a`](https://github.com/vpndetection-io/cli/commit/2d8425a055541b8dea45cb1b55c60cb81e8168df))
- Use the session --session names, even with VPNDETECTION_API_KEY set ([`5c4ce1e`](https://github.com/vpndetection-io/cli/commit/5c4ce1eded6b66928b4bf993457ec9c812638be5))
- Name the other two reasons a database command refuses a key ([`8dfb0b2`](https://github.com/vpndetection-io/cli/commit/8dfb0b2881c52d1099a972e65e96ad708214de70))
- Check a database download before it replaces the file already there ([`419fa5c`](https://github.com/vpndetection-io/cli/commit/419fa5c2ca7863dd7c74c19cea651253b260ed72))
- Repair every shell's completion when completion install runs again ([`eecafcc`](https://github.com/vpndetection-io/cli/commit/eecafcc27ae0238d9a843b1356a9c614bbc3478c))
- Take sdk-go v6.3.0 ([`5ba6e98`](https://github.com/vpndetection-io/cli/commit/5ba6e9883e8d7f849fa39cd1ce6aa6f6134a19c7))
- Send a session's key to that session's API, not to VPNDETECTION_BASE_URL ([`7ab77da`](https://github.com/vpndetection-io/cli/commit/7ab77da5460f8b4db8baea0957df9bd923ed4c92))

## 2.1.4 - 2026-12-23

### Fixes

- Keep shell completion working after a Homebrew upgrade ([`c1e7df0`](https://github.com/vpndetection-io/cli/commit/c1e7df05beafa3d1d66117c8921cd81d670ba9c5))
- After a Homebrew upgrade, run completion install once more; in fish, delete ~/.config/fish/completions/vpndetection.fish first ([`a701f6a`](https://github.com/vpndetection-io/cli/commit/a701f6a658f52e461afdbc365d65769739c69e69))

## 2.1.3 - 2026-12-21

### Fixes

- Take sdk-go v6.2.1: a capped answer says the quota is used up ([`ec33c40`](https://github.com/vpndetection-io/cli/commit/ec33c402e0d0d393c5e1639f83a562880e1665dc))

## 2.1.2 - 2026-12-15

### Fixes

- Say a paid plan answers more fields, not every field ([`b2fb3dc`](https://github.com/vpndetection-io/cli/commit/b2fb3dcb9959c3a7c0775871dfc2504108b56bbe))

## 2.1.1 - 2026-12-09

### Fixes

- Build on Go 1.27.5, which fixes encoding/json, mime and net/http ([`c12560b`](https://github.com/vpndetection-io/cli/commit/c12560b63951c4c5b45fa929d70d6d661cee72c4))

## 2.1.0 - 2026-12-05

### Features

- Take sdk-go v6.2.0: is_ispproxy and ispproxy ([`f826810`](https://github.com/vpndetection-io/cli/commit/f8268100743ccc50cd411cfc90ab7f0e4ed72c11))

### Fixes

- Store text: ISP proxies, and a free key's answer on its quota ([`64c3a6c`](https://github.com/vpndetection-io/cli/commit/64c3a6ca56368413954a8c032ca5df2b0f4391ab))

## 2.0.3 - 2026-12-04

### Fixes

- whoami shows a free key's usage against its quota, and that past it a lookup is refused ([`c244310`](https://github.com/vpndetection-io/cli/commit/c24431090a20f90ba9343488209c9b1b0afdefff))
- Help and README: a free key answers the core fields on its organization's quota ([`43d494d`](https://github.com/vpndetection-io/cli/commit/43d494d5c9951f294b95d97c34fd865699a793d2))

## 2.0.2 - 2026-12-03

### Fixes

- Say a free key's answers past each day's first lack the VPN flag ([`e608100`](https://github.com/vpndetection-io/cli/commit/e608100bc954aa3a95c6420625e970401c213884))

## 2.0.1 - 2026-11-30

### Fixes

- Move the module path to /v2 ([`0e2480e`](https://github.com/vpndetection-io/cli/commit/0e2480e6a38ee3c7a454accf8e3949c90c28b8ab))

## 2.0.0 - 2026-11-29

### Breaking changes

- Take sdk-go v6: a capped answer prints, then fails the command ([`629b837`](https://github.com/vpndetection-io/cli/commit/629b837a8b5a06a7f429499213fd77c41b908a08))

## 1.17.5 - 2026-11-29

### Fixes

- Read a free key's answer past its day's full answers, which has no is_vpn ([`18bdcbf`](https://github.com/vpndetection-io/cli/commit/18bdcbfed4e3823a022587ada0dea0aceeb8dab3))
- whoami and the README say what a lookup answers past its allowance: the basics, without the VPN flag on a free key ([`b71a4aa`](https://github.com/vpndetection-io/cli/commit/b71a4aa24f55d2bf4303e2f7b0099650b71f8d9d))
- Help and signup text: a free key's lookups past each day's first answer everything but the VPN flag ([`4a40095`](https://github.com/vpndetection-io/cli/commit/4a400956c8fb911a923c69f478b611bcaea158de))

## 1.17.4 - 2026-11-28

### Fixes

- Describe the free plan as it answers, a day at a time ([`fa7dab7`](https://github.com/vpndetection-io/cli/commit/fa7dab7ee2fcb132c8ed0e3d07248722e75a53dd))
- Send no more lookups once a keyless day is spent ([`121ca90`](https://github.com/vpndetection-io/cli/commit/121ca903105a7cd1e82887d6bd6aca47f01f697f))

## 1.17.3 - 2026-11-28

### Fixes

- Take sdk-go v5.24.0 ([`13c7cc8`](https://github.com/vpndetection-io/cli/commit/13c7cc828d9a4fb1ff0f67e7560da96c3414accb))
- A served empty AS type prints as served, one left out as absent ([`18e3d48`](https://github.com/vpndetection-io/cli/commit/18e3d48bcfb60cd26cd5d1013370368efc8c7a99))

## 1.17.2 - 2026-11-27

### Fixes

- Take sdk-go v5.23.1: read an answer without the AS's type ([`ce0f8b5`](https://github.com/vpndetection-io/cli/commit/ce0f8b58c4d2355b94664e68567562b90335a1ad))
- An AS type the answer left out is absent in every format ([`3754b67`](https://github.com/vpndetection-io/cli/commit/3754b671f7f2a238685239d3b7a14329f2f3d1ec))

## 1.17.1 - 2026-11-25

### Fixes

- whoami: a free key's trial ends once, never resets ([`e947371`](https://github.com/vpndetection-io/cli/commit/e947371e89dc13ed717156a1e5a64b022c11e59a))
- Help and README: a paid plan answers every field, not every paid plan ([`b10063f`](https://github.com/vpndetection-io/cli/commit/b10063fbc927d55860c45576a1761ca8b89b9ee2))

## 1.17.0 - 2026-11-23

### Features

- --user-agent checks a visitor's agent against each address ([`e2d744c`](https://github.com/vpndetection-io/cli/commit/e2d744c35fedcd03bca074b9b8140de44e014fb0))

## 1.16.0 - 2026-11-23

### Breaking changes

- Take sdk-go v5.20.0: is_bot, and a paid answer's bot after the CDN's ([`c4f4d30`](https://github.com/vpndetection-io/cli/commit/c4f4d30fa2e7097db2f0b2888ee5ae1bb8facb7d))

## 1.15.2 - 2026-11-22

### Fixes

- whoami names no period for the free plan's trial ([`802b5d4`](https://github.com/vpndetection-io/cli/commit/802b5d411a9597a7136d39dc71d0374f7665c8c6))
- -f vpn leaves the retired vpn.method out of the readable block ([`ed9409f`](https://github.com/vpndetection-io/cli/commit/ed9409f64583a22b2dd80c72339620e89a9282da))
- --csv prints each unanswered address's error to standard error ([`5133a4b`](https://github.com/vpndetection-io/cli/commit/5133a4b19e7cc3ca87a6dfbc08de8310726cc1ab))

## 1.15.1 - 2026-11-20

### Fixes

- whoami says what a paid key's lookups get past its hard limit ([`28552e5`](https://github.com/vpndetection-io/cli/commit/28552e5d423141499e26791404ac059be6d24481))

## 1.15.0 - 2026-11-20

### Features

- Take sdk-go v5.18.0: services, carrier, satellite, city, company and abuse ([`b4e1957`](https://github.com/vpndetection-io/cli/commit/b4e19572baea128acd07f202f0e5f02fd2279521))

## 1.14.1 - 2026-11-20

### Fixes

- Help and README: the free trial without a count ([`266093f`](https://github.com/vpndetection-io/cli/commit/266093f622b80a2a62f07ed34956699c5e9826c6))

## 1.14.0 - 2026-11-19

### Features

- Take sdk-go v5.17.1: cap_reached, the last CSV column ([`d621aed`](https://github.com/vpndetection-io/cli/commit/d621aedc60cafb4311f13ae4882ef26ee1bb00cf))

### Fixes

- Don't cache an answer reduced past the trial or the cap ([`a1effe6`](https://github.com/vpndetection-io/cli/commit/a1effe621919e56375f2f1e61ad9bc548e26c68c))

## 1.13.3 - 2026-11-19

### Fixes

- Drop the license hint from a database call's plain-HTTP 403 ([`d7ac0e1`](https://github.com/vpndetection-io/cli/commit/d7ac0e1f690370d9a556c7cd2c4d97c1343c7e79))

## 1.13.2 - 2026-11-17

### Fixes

- login stores a key that downloads databases but cannot look up ([`bcb2b4b`](https://github.com/vpndetection-io/cli/commit/bcb2b4b160608624ef7d45f71b6c2e58ae8be7ba))

## 1.13.1 - 2026-11-16

### Fixes

- whoami names the plan as the API serves it, on sdk-go v5.16.0 ([`4fff209`](https://github.com/vpndetection-io/cli/commit/4fff20972c9fda98bef2ad5551cc6e8e82f4e1a1))

## 1.13.0 - 2026-11-14

### Breaking changes

- Take sdk-go v5.15.0, and print each provider_name beside its provider ([`7a28655`](https://github.com/vpndetection-io/cli/commit/7a286558f21c227f6b0360c1b2c3981367cf88a7))

### Fixes

- Drop the plan or license hint from a lookup's 403 ([`30925bb`](https://github.com/vpndetection-io/cli/commit/30925bb5b00e3a8c6b23a149f3147660a4f6458c))

## 1.12.4 - 2026-11-13

### Fixes

- Take pflag v1.1.0: a 32-bit build refuses an int flag it cannot hold ([`9a8c378`](https://github.com/vpndetection-io/cli/commit/9a8c3788986fd90c1872e5a91cc1f0751f2f426d))
- Name the CLI in every request's User-Agent, on sdk-go v5.14.0 ([`7bfd96f`](https://github.com/vpndetection-io/cli/commit/7bfd96f3e7209949c3c6858fad783ccd231ab3d8))

## 1.12.3 - 2026-11-11

### Fixes

- Name Unlimited the free plan in signup's help and the package listings ([`dbc12cd`](https://github.com/vpndetection-io/cli/commit/dbc12cdb1e3f3756ad5cf669b746239ab60db165))

## 1.12.2 - 2026-11-11

### Fixes

- whoami reads the free plan's key, free, which the API now answers ([`374cb24`](https://github.com/vpndetection-io/cli/commit/374cb2443a4dd3c3f93b2036fbe55f008689533c))

## 1.12.1 - 2026-11-11

### Fixes

- Name a key on no paid plan's plan Unlimited in whoami ([`054331e`](https://github.com/vpndetection-io/cli/commit/054331e746ee2f7d2108183b6f606083bdcd77dd))

## 1.12.0 - 2026-11-11

### Features

- Print trial_expired, the last column, on sdk-go 5.13.0 ([`00d4ab2`](https://github.com/vpndetection-io/cli/commit/00d4ab224c1c7fe08ddf22100df215d59674ff54))

### Fixes

- Describe the Unlimited tier in signup's help and the package listings ([`aa7d8c9`](https://github.com/vpndetection-io/cli/commit/aa7d8c9ac6f76f23d998e9e56c3e4874b007c33e))

## 1.11.9 - 2026-11-11

### Fixes

- Look a Trial key's addresses up one by one, and show its day in whoami ([`8d4b5f6`](https://github.com/vpndetection-io/cli/commit/8d4b5f6efc8e30de6a146ee7f1fcfae7f478a901))

## 1.11.8 - 2026-11-11

### Fixes

- Look up each address on its own without a key: POST /batch needs one ([`9dd33bc`](https://github.com/vpndetection-io/cli/commit/9dd33bc9d8c4d177fb61d703e0395da665ab7c11))

## 1.11.7 - 2026-11-11

### Fixes

- Build on Go 1.27.4, which fixes GO-2026-6859 in net/http ([`37dea55`](https://github.com/vpndetection-io/cli/commit/37dea55fdf62a596ddaabdb01ab2c38b766fcbef))

## 1.11.6 - 2026-11-09

### Fixes

- Take libgo-complete v1.0.3: keep other zsh completions on uninstall ([`d79be1e`](https://github.com/vpndetection-io/cli/commit/d79be1e8cf4379614d5f6c7f310618ff6db01936))

## 1.11.5 - 2026-11-06

### Fixes

- Write `<id>` again in the database command's usage ([`cc9b732`](https://github.com/vpndetection-io/cli/commit/cc9b732e254c6c044a883e4dd1f79f68731e837f))

## 1.11.4 - 2026-11-05

### Fixes

- Check a download against the checksum taken before it, not after ([`225d011`](https://github.com/vpndetection-io/cli/commit/225d011f4e4ef7fd0e429b1e72c453cb1e918b7e))

## 1.11.3 - 2026-11-02

### Fixes

- Write ID, not id, in the database command's usage ([`097a010`](https://github.com/vpndetection-io/cli/commit/097a0104acbb0d2fb4f31706b8e5c5113e26242c))

## 1.11.2 - 2026-10-29

### Fixes

- Take sdk-go v5.10.2: read a lowercase t or z in a date-time ([`b6fe8ee`](https://github.com/vpndetection-io/cli/commit/b6fe8eea002d793bd48e58ab599e2aebdee8d09c))

## 1.11.1 - 2026-10-22

### Fixes

- Take sdk-go v5.10.0: read dates only in the zones they allow ([`8a9a663`](https://github.com/vpndetection-io/cli/commit/8a9a663d4fede294ac63c3696ceb8d34f408ed55))

## 1.11.0 - 2026-10-20

### Features

- Add the location and asn columns, and leave vpn.method out of the block ([`a0cf158`](https://github.com/vpndetection-io/cli/commit/a0cf158427ac5dcebcdf75847d966d2e3f7b1a53))

## 1.10.1 - 2026-10-20

### Fixes

- Build on Go 1.27.3, which distrusts a handful of intermediates ([`0755697`](https://github.com/vpndetection-io/cli/commit/07556979a7b857e275ee0872be0abef449b75035))

## 1.10.0 - 2026-10-19

### Breaking changes

- Take sdk-go v5.8.0, and print is_pubproxy and the pubproxy object ([`f949a13`](https://github.com/vpndetection-io/cli/commit/f949a1352ab371ee038839ad709c604e5712749b))

### Fixes

- Take libgo-iputil v1.1.3: keep a list's first address after a byte order mark ([`a1ba0dc`](https://github.com/vpndetection-io/cli/commit/a1ba0dc43c6b055c444d910ce2dd0efaa0407a3d))

## 1.9.1 - 2026-10-17

### Fixes

- Show a license that has not started yet by its start date, not as lapsed ([`b5d53e7`](https://github.com/vpndetection-io/cli/commit/b5d53e72aa2439d7c6386536d11eb07258616de1))

## 1.9.0 - 2026-10-16

### Breaking changes

- Refuse an argument that is no address and names no file ([`ac99e37`](https://github.com/vpndetection-io/cli/commit/ac99e379a739a080734e5c2f7960b7d67cd854f3))

## 1.8.1 - 2026-10-16

### Fixes

- Take sdk-go v5.5.3: retry an unreadable 2xx, refuse control chars in a key ([`508f7c0`](https://github.com/vpndetection-io/cli/commit/508f7c09c7775f63bc24e5ef819a201b45a14a71))

## 1.8.0 - 2026-10-14

### Breaking changes

- Append hits_days_pct and providers_num to CSV, and take them in --field ([`a5fe255`](https://github.com/vpndetection-io/cli/commit/a5fe255705bfa6be3111178b1ee58dde44fd9940))

### Fixes

- Print an empty detail object as {} under --show-absent and --field ([`def1010`](https://github.com/vpndetection-io/cli/commit/def1010bc83afacfcff35ca17ab9eb02dfbe1875))

## 1.7.0 - 2026-10-13

### Breaking changes

- Apply --field to JSON, JSON Lines and YAML, as to CSV ([`847880e`](https://github.com/vpndetection-io/cli/commit/847880ef4eb9b06e70c003ac58f6970b2d8c3db1))
- Print YAML with the API's field names and nesting, as JSON does ([`5d27b4e`](https://github.com/vpndetection-io/cli/commit/5d27b4efaa783b70bb2215056e01d248f5d3b6fc))

### Fixes

- Print an empty provider as "", not as the {} of a false flag ([`116b58e`](https://github.com/vpndetection-io/cli/commit/116b58ea1261b6283359dc036b7f4386ed54430b))

## 1.6.2 - 2026-10-12

### Fixes

- Take libgo-complete v1.0.2: offer options again after a boolean flag ([`b3a6d13`](https://github.com/vpndetection-io/cli/commit/b3a6d1333c3d636830a0ce01ececf8bda95931f7))

## 1.6.1 - 2026-10-11

### Fixes

- Say what --show-absent does, now that nothing is listed at the end ([`2952603`](https://github.com/vpndetection-io/cli/commit/29526033d72dd862a70f6c154221f88901a3dee9))
- Complete --retries for database's subcommands ([`0934109`](https://github.com/vpndetection-io/cli/commit/0934109da91e1713b0bd190a010a567f68040caf))

## 1.6.0 - 2026-10-10

### Breaking changes

- Refuse a config file other accounts can open, as ssh does ([`c3291af`](https://github.com/vpndetection-io/cli/commit/c3291af067d208ef6209f93dfbb6eab4a93504f1))

### Fixes

- Build on Go 1.27.2, which fixes eight standard-library advisories ([`287fe3c`](https://github.com/vpndetection-io/cli/commit/287fe3c135988d1c5f9815b7469113e9347b3919))
- Never save over a config that could not be read ([`0b31fd4`](https://github.com/vpndetection-io/cli/commit/0b31fd4d976b95c0cb1b09106bf147345653fb64))
- Trim a key given by --key or the environment, as login does ([`1846ae8`](https://github.com/vpndetection-io/cli/commit/1846ae81d8a0d19db476b57ea8cb7b91a513d04b))
- Fail whoami --json with no key, rather than print prose ([`44f1ff5`](https://github.com/vpndetection-io/cli/commit/44f1ff58273abc3ed500161746874b3b80c8365c))
- Point CI at VPNDETECTION_API_KEY, off the command line ([`3afd319`](https://github.com/vpndetection-io/cli/commit/3afd319742b4e64da3af802882dd7b17f0e55a25))
- List --retries in database's help ([`acf5ea5`](https://github.com/vpndetection-io/cli/commit/acf5ea5d931c8bb341bac4451a972a5dde9c5fd0))
- Take sdk-go v5.5.2: read a Retry-After as digits or a date only ([`6663d37`](https://github.com/vpndetection-io/cli/commit/6663d37aeb86bc6792ab2ff65266484e47c26b58))

## 1.5.0 - 2026-10-08

### Breaking changes

- Print help for a bare session, as for every other command group ([`087dd4c`](https://github.com/vpndetection-io/cli/commit/087dd4c229fb1188c6b620bfb4dd3d5c0966ae1c))

## 1.4.0 - 2026-10-07

### Fixes

- Exit 1 when an address could not be answered ([`cccb4a2`](https://github.com/vpndetection-io/cli/commit/cccb4a235a7ca9971160538596a0a5a92b396c25))

## 1.3.6 - 2026-10-06

### Fixes

- Take libgo-iputil v1.1.2: bulk no longer prompts when stdin is /dev/null ([`a072ed5`](https://github.com/vpndetection-io/cli/commit/a072ed5da4aca5aeaaae4fe0ecdf3c23db4dec3c))

## 1.3.5 - 2026-10-05

### Fixes

- Refuse to prompt for a key when stdin is /dev/null ([`fdaa4b3`](https://github.com/vpndetection-io/cli/commit/fdaa4b3591b09f4d19d951abe22427087d06d0ae))

## 1.3.4 - 2026-09-29

### Fixes

- Take sdk-go v5.4.3: answer 26 more reserved ranges as bogons ([`60961f4`](https://github.com/vpndetection-io/cli/commit/60961f4886a09a7d7594a48a23cdd6c627bb180d))

## 1.3.3 - 2026-09-28

### Fixes

- Take sdk-go v5.4.2: bound server-set waits, look up ::ffff: CIDRs ([`eb1cac2`](https://github.com/vpndetection-io/cli/commit/eb1cac251bb6225b5d4f4dc3585a4d2f44ca87a5))

## 1.3.2 - 2026-09-23

### Fixes

- Print db list's LICENSE header the US way ([`b37a83c`](https://github.com/vpndetection-io/cli/commit/b37a83c7ef1bb2cf9dba05b1f30a9b22ce5f230e))
