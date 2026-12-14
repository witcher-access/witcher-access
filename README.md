# Witcher Access: the speech helper, the installer and the report service

Witcher Access is an accessibility mod that makes The Witcher 3: Wild Hunt
(version 5.0, the next-gen update) playable by ear for blind and low-vision
players. The mod is downloaded from its Nexus Mods page. This repository holds
the source of the parts of it that are programs, so that anyone can see what
they do, and above all what they send over the internet:

| Folder | What it is |
|---|---|
| `helper/` | The speech helper, `WitcherAccessSpeech.exe` (Go). It runs beside the game, speaks what the mod writes through the Windows voice or NVDA, plays the audio description of cutscenes, and saves (and, if the player says yes, sends) problem reports. |
| `installer/` | `Install Witcher Access.exe` (Go): finds the game, copies the mod in, adds the mod's key bindings, and uninstalls. |
| `tools/cloud/` | The report service: a small Cloudflare Worker (`witcher-access/src/index.js`) and its tests, the storage rules, how it is deployed (`DEPLOY.md`), and the maker's script that downloads reports. |
| `tools/release/` | The scripts that build the release zip and check it. They need the whole project (the game scripts, sounds and packed game files), which is not in this repository, so they do not run from here alone. |

The mod's game scripts (WitcherScript) are in the mod's download as plain
text files, in `mods\modWitcherAccess\content\scripts`.

## What goes over the internet, and when

Only `helper/online.go` may use the network. A test (`helper/netgate_test.go`)
and the release builder stop the build if any other file in the helper or the
installer imports a network package. The installer never connects.

The helper connects at two moments, over HTTPS: reports go to the mod's own
service at `https://witcher-access.accessible-iptv-licence-server.workers.dev/`,
the update check to GitHub:

1. **A problem report, only when the player chooses to send it.** "Report a
   problem" in the mod's menu opens a text box; the report is first saved as a
   zip on the player's PC (Documents, The Witcher 3, Witcher Access reports).
   Then the helper asks whether to send it; Enter (or A on a controller) sends
   it, Escape (or B) keeps it on the PC only. The zip holds what the player
   typed, the versions of the mod, helper and game, this game session's log,
   and what the helper said this session. The Windows user name and folder
   names are taken out of the logs before the zip is saved. The player hears
   a short reference code to quote on the Nexus page. Nothing is sent in the
   background and a failed send is not retried.
2. **An update check, once each time the helper starts.** One request to
   GitHub's public API for this repository's latest release
   (`GET https://api.github.com/repos/witcher-access/witcher-access/releases/latest`,
   no token, nothing sent with it but the helper's name and version in the
   User-Agent). If a newer release exists, the helper says so once, after the
   game's main menu; nothing is downloaded during play. When the game
   closes, a small window asks; only on Enter (or A) does the helper download
   the release's zip and its `.sig` from github.com (redirects followed only
   to GitHub's own download hosts), check the Ed25519 signature over the
   zip's SHA-256 against the public key built into the helper, unpack it into
   `%LOCALAPPDATA%\WitcherAccess\update\<version>\` and start its installer.
   A zip that fails the check is deleted and nothing is installed. To turn the
   check off, press N in that window, or put an empty file named
   `noupdatecheck.txt` in the `WitcherAccessSpeech` folder in the game's
   folder; then no request is made at all. The mod's service below is used
   for problem reports only.

The service stores each report in a private Cloudflare R2 bucket that only
the mod's maker can read. Reports are deleted automatically after 90 days.
The service keeps no record of who sent a report. The sender's IP address is
used only in a hashed form, to limit how many reports one address can send in
a minute and in an hour; it is never stored with a report, and the Worker's
request logging is turned off (`observability` in `wrangler.toml`). There are
daily limits on the number and total size of reports.

## Building

- The helper: Go 1.24 or later, on Windows. In `helper/`:
  `go build -trimpath` (with `CGO_ENABLED=0`). Its libraries are vendored.
- The installer: in `installer/`, the same command. It uses the helper's voice
  code through `go.mod`'s `replace`.
- Tests: `go test ./...` in each folder; for the Worker, `node --test` in
  `tools/cloud/witcher-access/`.

## Licence

The code written for Witcher Access is under the MIT licence (`LICENSE`).
Other people's software kept here keeps its own licence: the libraries in
`helper/vendor/` and NV Access's NVDA Controller Client in `helper/nvda/`
(GNU LGPL 2.1). The Witcher 3: Wild Hunt belongs to CD PROJEKT RED;
Witcher Access is an unofficial fan work, not approved or endorsed by
CD PROJEKT RED.

Witcher Access is made by Agon Klinaku, built with Claude.
