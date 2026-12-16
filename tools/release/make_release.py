r"""Make the release zip, "Witcher-Access-1.0.zip" (the version from
tools/release/VERSION, 598), and its signature "Witcher-Access-1.0.zip.sig".

Inside: "Install Witcher Access.exe" (built from installer/), "Read me.txt"
(tools/release/Read me.txt), "What's new.txt" (tools/release/What's new.txt,
815: every version's additions and fixes, newest first; the game reads the
same text from witcheraccess_whatsnew_text.ws, made by whatsnew_ws.py), the
four release texts (docs/release) and the folder "payload": the mod, with a manifest
of every file's md5 and size, and the key list.

The payload, laid out as in the game folder:
  mods\modWitcherAccess, mods\modWitcherAccessPics, dlc\dlcwitcheraccess
  (read from the game folder), mods\modWitcherAccessExpansions (from
  --expansions, default the game folder's: the Toussaint and Hearts of Stone
  people in our colours, 570), but the scripts are the release copy made from
  the repository by release_scripts.py: no console commands, no tests, no
  comments, no building logs
  bin\config\r4game\user_config_matrix\pc\witcheraccess.xml
  WitcherAccessSpeech\WitcherAccessSpeech.exe (from the game),
  WitcherAccessSpeech\Update Witcher Access.exe (598: the installer again, which
  the helper starts for an update: in the game's folder, protected where the
  game is in Program Files),
  nvdaControllerClient64.dll and "NVDA licence.txt" (helper/nvda, NV Access's
  own files), WitcherAccessSpeech.ini (the repo's helper ini, the release
  defaults), and WitcherAccessSpeech\ad\<cutscene>\NN.ogg (574; or .wav), the audio
  description's clips (572), and a film's timing.txt beside them (573), from
  --ad (default AD below: the clips are made
  outside the repository and never kept in it), and WitcherAccessSpeech\cues\*.wav
  (591): one wav per sound event of the mod, built by cues.py from audio/sounds
  with the event's own volume, which the helper plays when a
  cue is heard in the mod's settings (helper/cue.go), and (1.1)
  WitcherAccessSpeech\voices\index.txt and <who>\<vid>.ogg, the recorded
  voices of Lantern Isle's narrator and people (helper/cast.go), from --voices. Never the helper's logs, speechqueue.txt or backups,
  and never general.ini (strangers don't get the console).

The gates. Any one of them stops the build, and no zip is made:
  1. what is installed is what the repository has: scripts, settings file,
     strings, the audio description's clips; the lines the mod writes before
     [MOVIES] in the kept session logs are the ones release_scripts.py keeps;
     the four mod folders hold the files of ALLOWED, all of them and no
     others; every clip is a 16-bit PCM WAV, or an Ogg Vorbis mono at 24 kHz (574),
     with a name the helper accepts, and no clip is there as both
  2. one version number: tools/release/VERSION, helper/version.go,
     installer/version.go, their Windows version, --version, Read me.txt;
     (815) What's new.txt's first section is this version, it has no "Next
     update" section, and the game's What's new script matches it
  3. the installed helper was built from the helper in the repository
  4. the release scripts: nothing uses what is taken out, no words name a
     console command or the mod's builders
  5. the release scripts compile with the game's compiler
  6. the leak check (leaks.py) over every file, then over the finished zip;
     and nothing else of the repository's docs, tools or sound building is in it
  7. the finished zip holds exactly the manifest's files
  8. the network (575): only helper/online.go imports net, net/...,
     golang.org/x/net or crypto/tls; no other file of the helper or the
     installer (vendored code may import "net" for its types, never a net/...
     package); os/exec only in helper/single.go; winhttp and wininet named
     nowhere; the report service's address in online.go is filled in (on
     workers.dev or reportDomain, no placeholder) and so is wrangler.toml's
     account_id
  9. the update key (598): helper/updsig/key.go's public key is a real
     Ed25519 key; the finished zip is signed with the private key (outside the
     repository, SIGNING below), over a statement of its version, name, size
     and SHA-256, and the signature checked against the built-in key by
     tools/release/sign before the zip counts as made
     (--no-sign for a test zip only: the mod's updater refuses it)

It reads the game folder only; it writes under the output folder (default
C:\Mods\release, outside the repository).

--check-only runs the gates that need only the repository (2's version
numbers and the What's new script, the release texts, the credits, the
network) and stops: no game folder, no build. The placeholder address and
account are only noted there.

--dry DIR makes everything in DIR/Witcher-Access-<version> except the zip. The
gates on what is installed (1 and 3) then only say what they would stop on, and
a helper that isn't the repository's is built fresh; every other gate stops.

--test-update DIR (598) makes a signed zip for testing an update on this PC,
DIR/Witcher-Access-<test version>.zip and its .sig: the version in its name
is --test-version (default: VERSION with ".1" added, 1.0 giving 1.0.1), newer
than VERSION, which isn't changed (the exes inside still say VERSION). The
zip is signed with the update-test key (--test-key), never the real one,
under the test statement: the helper and the installer take it only when the
helper was started with -updatetest, and a normal update refuses it. The
helper inside is always built from the working tree, and the gates on what
is installed (1 and 3) only say what they would stop on, as for --dry. Never
publish a test zip. RELEASING.md, "Testing an update on your own PC", says
how to use it.

--dev-payload (with --test-update only) packs mod/scripts/local and
mod/config/wa-keys.txt unchanged (the dev scripts and the test key lines)
instead of the release copies, so the test leaves a dev build as it was; the
leak and contents checks only note what they find.

Usage: python tools/release/make_release.py [--game DIR] [--out DIR]
           [--version 1.0] [--no-build] [--dry DIR] [--no-compile (dry only)]
           [--ad DIR] [--expansions DIR] [--check-only] [--key FILE] [--no-sign]
           [--test-update DIR [--test-version 1.0.1] [--test-key FILE] [--dev-payload]]

Publishing (by hand, only on the owner's yes): tools/release/RELEASING.md.
"""
import argparse
import base64
import hashlib
import os
import re
import shutil
import subprocess
import sys
import urllib.parse
import zipfile

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import cues as cuelib  # 591
import leaks
import make_version_syso
import release_scripts
import whatsnew_ws  # 815

REPO = os.path.abspath(os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", ".."))
GAME = r"E:\SteamLibrary\steamapps\common\The Witcher 3"
GO = r"C:\Tools\go\bin\go.exe"

FOLDERS = [r"mods\modWitcherAccess", r"mods\modWitcherAccessPics", r"dlc\dlcwitcheraccess"]
EXPANSIONS = r"mods\modWitcherAccessExpansions"  # 570: its own mod folder, from --expansions
# the audio description's clips (572): made by the audio description's tools
# outside the repository, shipped to WitcherAccessSpeech\ad
AD = r"C:\Mods\Witcher3-Access-ad\tools\ad\out\ship\ad"
AD_REL = r"WitcherAccessSpeech\ad"
# 1.1: the characters' and the lessons' narrator's recorded voices (992, 993):
# made outside the repository, shipped to WitcherAccessSpeech\voices
# (helper/cast.go: voices\index.txt and voices\<who>\<vid>.ogg)
VOICES = r"C:\Mods\Witcher3-Access-research\voices\out\ship\voices"
VOICES_REL = r"WitcherAccessSpeech\voices"
AD_NAME = re.compile(r"^[A-Za-z0-9_-]{1,64}$")  # helper/ad.go's adName: nothing that leaves the folder, at most 64
SCRIPTS = r"mods\modWitcherAccess\content\scripts\local"
STRINGS = r"mods\modWitcherAccess\content"
XML = r"bin\config\r4game\user_config_matrix\pc\witcheraccess.xml"
HELPER = r"WitcherAccessSpeech\WitcherAccessSpeech.exe"
NVDA = [("nvdaControllerClient.dll", r"WitcherAccessSpeech\nvdaControllerClient64.dll",
         "41160c1a1b2cf753d9fa51075eef9da0ca48415d59b1d0015affe5fcea42285c"),
        ("license.txt", r"WitcherAccessSpeech\NVDA licence.txt",
         "36b6d3fa47916943fd5fec313c584784946047ec1337a78b440e5992cb595f89")]
LOGS = r"WitcherAccessSpeech\logs"
HELPER_INI = r"WitcherAccessSpeech\WitcherAccessSpeech.ini"
INSTALLER = "Install Witcher Access.exe"
UPDATER = r"WitcherAccessSpeech\Update Witcher Access.exe"  # 598: the installer, kept in the game's folder for updates
# 598: the update key's private half (never in the repository), and the tool that signs
SIGNING = r"C:\Mods\signing\witcher-access-update.key"  # not under C:\Mods\release, which gets cleaned
SIGNING_TEST = r"C:\Mods\signing\witcher-access-update-test.key"  # --test-update's own key, never the real one
KEY_GO = os.path.join(REPO, "helper", "updsig", "key.go")
SIGN_TOOL = os.path.join(REPO, "tools", "release", "sign")
TEXTS = ["manual.html", "credits.txt", "licence.txt", "known-faults.txt"]
WHATSNEW = "What's new.txt"  # 815: beside the Read me, from tools/release
TOP = [INSTALLER, "Read me.txt", WHATSNEW, "payload"] + TEXTS
# the modding tool's licence asks for this at the start of the read me, word for word
NOTICE = ("Made with the Witcher III Modding Tool, developed and released by CD PROJEKT RED for use with The Witcher III: "
          "Wild Hunt. \u00a9 2014 and \u2122 CD PROJEKT RED. All rights reserved. Check out the Witcher III Modding Tool here: "
          "[http://redkit.cdprojektred.com/]")
UNOFFICIAL = "This is an unofficial fan work and is not approved or endorsed by CD PROJEKT RED."
# all that the four mod folders may hold, beside the scripts: anything else
# there, or one of these missing, stops the build
_M = r"mods\modWitcherAccess\content"
_P = r"mods\modWitcherAccessPics\content"
_D = r"dlc\dlcwitcheraccess\content"
ALLOWED = {_M + "\\" + n + ".w3strings" for n in
           "ar br cn cz de en es esmx fr hu it jp kr pl ru tr ua zh".split()}
ALLOWED |= {_M + "\\" + n for n in ("blob0.bundle", "metadata.store", "shaderDx12_0.cache", "soundspc.cache")}
ALLOWED |= {_P + "\\" + n for n in ("blob0.bundle", "metadata.store", "texture.cache")}
ALLOWED |= {_D + "\\" + n for n in ("blob0.bundle", "buffers0.bundle", "collision.cache", "metadata.store", "texture.cache")}
ALLOWED |= {EXPANSIONS + "\\content\\" + n for n in ("blob0.bundle", "metadata.store")}


class Stop(Exception):
    pass


def md5(path):
    h = hashlib.md5()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def md5_text(path):
    # line endings ignored: a Windows checkout has CRLF, the installed copy may have LF
    with open(path, "rb") as f:
        return hashlib.md5(f.read().replace(b"\r\n", b"\n")).hexdigest()


def copy(src, dst):
    os.makedirs(os.path.dirname(dst), exist_ok=True)
    shutil.copyfile(src, dst)


def sha256(path):
    with open(path, "rb") as f:
        return hashlib.sha256(f.read()).hexdigest()


def sh(*cmd, **kw):
    return subprocess.run(list(cmd), capture_output=True, text=True, errors="replace", **kw)


def compared(what, game, repo, names_g, names_r):
    """gate 1 for one set of files: the differences"""
    out = []
    for n in sorted(set(names_g) | set(names_r)):
        if n not in names_g:
            out.append("%s: not installed: %s" % (what, n))
        elif n not in names_r:
            out.append("%s: installed, but not in the repository: %s" % (what, n))
        elif md5_text(os.path.join(game, n)) != md5_text(os.path.join(repo, n)):
            out.append("%s: not the repository's: %s" % (what, n))
    return out


def gate_installed(game):
    g, r = os.path.join(game, SCRIPTS), os.path.join(REPO, "mod", "scripts", "local")
    bad = compared("scripts", g, r, os.listdir(g), os.listdir(r))
    top = os.path.dirname(g)
    bad += ["scripts: an extra thing beside the local folder: " + n for n in os.listdir(top) if n != "local"]
    g, r = os.path.join(game, STRINGS), os.path.join(REPO, "mod", "content")
    ends = lambda d: [n for n in os.listdir(d) if n.endswith(".w3strings")]
    bad += compared("strings", g, r, ends(g), ends(r))
    with open(os.path.join(REPO, "mod", "strings", "cooked.md5")) as f:
        if f.read(32) != md5_text(os.path.join(REPO, "mod", "strings", "strings.csv")):
            bad.append("strings: strings.csv changed since the strings were made")
    if md5_text(os.path.join(game, XML)) != md5_text(os.path.join(REPO, "mod", "config", "witcheraccess.xml")):
        bad.append("settings: not the repository's: witcheraccess.xml")
    return bad


def gate_early(game):
    """the mod's lines before the game's first [MOVIES] line, in the kept session logs"""
    folder = os.path.join(game, LOGS)
    logs = [os.path.join(folder, n) for n in os.listdir(folder) if n.endswith(".txt")] if os.path.isdir(folder) else []
    logs.sort(key=os.path.getmtime)
    seen, used, unknown = set(), 0, {}
    for f in logs[-20:]:
        early, movie = [], False
        with open(f, encoding="utf-8", errors="replace") as h:
            for l in h:
                if l.startswith("[MOVIES]"):
                    movie = True
                    break
                m = re.match(r"\[(WA\w*|WitcherAccess)\] ?(.*)", l)
                if m:
                    early.append(m.groups())
        if not movie or not early:
            continue
        used += 1
        for chan, words in early:
            hit = [e for e in release_scripts.EARLY if e[0] == chan and words.startswith(e[1])]
            seen.update(hit)
            if not hit:
                unknown["[%s] %s" % (chan, words[:60].strip())] = os.path.basename(f)
    if not used:
        return ["early log lines: no kept session log shows one, so they can't be checked"]
    print("Early log lines: %d kept session logs; before [MOVIES]: %s" %
          (used, ", ".join("[%s] %s..." % e for e in sorted(seen)) or "none of the known ones"))
    bad = ["early log lines: %s (%s) isn't in release_scripts.EARLY" % x for x in sorted(unknown.items())]
    return bad + ["early log lines: [%s] %s is in no kept session log" % e for e in release_scripts.EARLY if e not in seen]


def gate_contents(stage):
    """only what belongs in the zip: no more of docs, tools or the sound building"""
    bad = []
    for n in sorted(set(os.listdir(stage)) ^ set(TOP)):
        bad.append("at the top of the zip: %s %s" % (n, "is missing" if n in TOP else "must not be there"))
    with open(os.path.join(stage, "Read me.txt"), "rb") as f:
        if not f.read().startswith((NOTICE + "\r\n" + UNOFFICIAL + "\r\n").encode("utf-8")):
            bad.append("Read me.txt doesn't begin with the modding tool's message and the unofficial line")
    for n in TEXTS:
        if os.path.exists(os.path.join(stage, n)) and md5(os.path.join(stage, n)) != md5(os.path.join(REPO, "docs", "release", n)):
            bad.append(n + " isn't the repository's")
    up = os.path.join(stage, "payload", UPDATER)
    if not os.path.isfile(up) or md5(up) != md5(os.path.join(stage, INSTALLER)):
        bad.append("payload\\%s isn't the installer at the top of the zip" % UPDATER)
    own = {}
    for n in sh("git", "ls-files", "docs", "tools", "audio/build_sounds.bat", cwd=REPO).stdout.splitlines():
        p = os.path.join(REPO, n)
        if os.path.isfile(p) and os.path.getsize(p):
            own[md5_text(p)] = n
    if len(own) < 50:
        bad.append("the repository's own docs and tools couldn't be listed")
    for d, _, names in os.walk(stage):
        for n in names:
            rel = os.path.relpath(os.path.join(d, n), stage)
            if rel in TEXTS or rel in ("Read me.txt", WHATSNEW):
                continue
            parts = rel.lower().split("\\")
            if set(parts[:-1]) & {"docs", "tools"} or n.lower().endswith((".bat", ".cmd", ".ps1", ".sh")):
                bad.append(rel + " must not be in the zip")
            h = md5_text(os.path.join(d, n))
            if h in own and not (os.path.normcase(rel) == os.path.normcase(os.path.join("payload", VOICES_REL, "index.txt"))
                                 and own[h] == "tools/voices/out/ship/voices/index.txt"):  # 1.1: the voices' index, kept in both
                bad.append("%s is the repository's %s: it must not be in the zip" % (rel, own[h]))
    return bad


def file_version(path):
    """the Windows version in an exe's resource, such as 1.0.0.0, or None"""
    with open(path, "rb") as f:
        b = f.read()
    i = b.find(b"\xbd\x04\xef\xfe")
    if i < 0:
        return None
    w = [int.from_bytes(b[i + 8 + k * 2:i + 10 + k * 2], "little") for k in range(4)]
    return "%d.%d.%d.%d" % (w[1], w[0], w[3], w[2])


def four(v):
    n = [int(x) for x in v.split(".")]
    return ".".join(str(x) for x in (n + [0, 0, 0, 0])[:4])


def zip_name(version):
    """598: the zip's name, which is also the GitHub release's asset name the
    helper looks for (helper/online.go's zipName)"""
    return "Witcher-Access-" + version


def version_tuple(v):
    return tuple(int(x) for x in (v.split(".") + ["0", "0", "0"])[:4])


def test_version(version, wanted):
    """598: --test-update's version: wanted, or VERSION with ".1" added
    (a fourth number: the last one up by one); it must be newer"""
    if not wanted:
        n = version.split(".")
        wanted = ".".join(n + ["1"]) if len(n) < 4 else ".".join(n[:3] + [str(int(n[3]) + 1)])
    if not make_version_syso.VERSION_RE.match(wanted) or len(wanted.split(".")) > 4:
        raise Stop("--test-version %s isn't two to four numbers with dots" % wanted)
    if version_tuple(wanted) <= version_tuple(version):
        raise Stop("--test-version %s isn't newer than %s: the updater would refuse it" % (wanted, version))
    return wanted


def gate_version(version):
    bad = []
    if make_version_syso.read_version() != version:
        bad.append("version: tools/release/VERSION says %s, not %s" % (make_version_syso.read_version(), version))
    if not make_version_syso.VERSION_RE.match(version):
        bad.append("version: %s isn't numbers and dots (the helper would never see it as newer)" % version)
    for d in ("helper", "installer"):
        with open(os.path.join(REPO, d, make_version_syso.GO_NAME), encoding="utf-8") as f:
            m = re.search(r'^const version = "([^"]+)"', f.read(), re.M)
        if not m or m.group(1) != version:
            bad.append("version: %s/%s says %s, not %s: run make_version_syso.py" % (d, make_version_syso.GO_NAME, m.group(1) if m else "nothing", version))
        with open(os.path.join(REPO, d, "main.go"), encoding="utf-8") as f:
            if re.search(r'^const version\b', f.read(), re.M):
                bad.append("version: %s/main.go has its own const version: it comes from version.go only" % d)
        v = file_version(os.path.join(REPO, d, make_version_syso.NAME))
        if v != four(version):
            bad.append("version: %s/%s says %s, not %s: run make_version_syso.py" % (d, make_version_syso.NAME, v, four(version)))
    with open(os.path.join(REPO, "tools", "release", "Read me.txt"), encoding="utf-8") as f:
        if ("Witcher Access " + version + "\n") not in f.read():
            bad.append("version: tools/release/Read me.txt doesn't name Witcher Access %s on a line of its own" % version)
    bad += gate_whatsnew_version(version)
    return bad


def update_key(name="PublicKey"):
    """598: the public update key in helper/updsig/key.go (or the update-test
    key, TestPublicKey), as bytes, or None"""
    with open(KEY_GO, encoding="utf-8") as f:
        m = re.search(r'^const ' + name + r' = "([A-Za-z0-9+/=]+)"', f.read(), re.M)
    if not m:
        return None
    try:
        k = base64.b64decode(m.group(1), validate=True)
    except ValueError:
        return None
    return k if len(k) == 32 else None


def gate_update_key():
    """598: the helper has a real public key (32 bytes, not all zero)"""
    k = update_key()
    if k is None:
        return ["update key: helper/updsig/key.go has no 32-byte PublicKey"]
    if k == bytes(32):
        return ["update key: helper/updsig/key.go's PublicKey is all zeros: run the sign tool's keygen (tools/release/RELEASING.md)"]
    t = update_key("TestPublicKey")
    if t is None or t == bytes(32):
        return ["update key: helper/updsig/key.go has no real 32-byte TestPublicKey: run the sign tool's keygen -test (tools/release/RELEASING.md)"]
    if t == k:
        return ["update key: helper/updsig/key.go's TestPublicKey is the release key: the update-test key must be a key of its own"]
    return []


def sign_zip(zpath, key, test=False):
    """598: zpath.sig made with the private key, then checked against the
    public key built into the helper and the installer (test: the update-test
    key and statement); True when both went well"""
    t = ["-test"] if test else []
    r = sh(GO, "run", ".", "sign", *t, "-key", key, "-embedded", KEY_GO, zpath, cwd=SIGN_TOOL)
    print((r.stdout + r.stderr).strip())
    if r.returncode:
        return False
    r = sh(GO, "run", ".", "verify", *t, "-embedded", KEY_GO, zpath, cwd=SIGN_TOOL)
    print((r.stdout + r.stderr).strip())
    return r.returncode == 0


def mod_files(game, expansions):
    """all files in the four mod folders, the scripts aside: (where it is read
    from, its path in the game folder); three from the game folder, the
    Expansions folder from expansions"""
    out = []
    for folder, src in [(f, os.path.join(game, f)) for f in FOLDERS] + [(EXPANSIONS, expansions)]:
        for dirpath, _, names in os.walk(src):
            for n in sorted(names):
                rel = os.path.join(folder, os.path.relpath(os.path.join(dirpath, n), src))
                if not os.path.normcase(rel).startswith(os.path.normcase(SCRIPTS + os.sep)):
                    out.append((os.path.join(dirpath, n), rel))
    return out


def parse_timing(b):
    """a film's timing.txt, by the helper's rules (helper/adfilm.go
    parseTiming): offset, length, then NN|seconds|dB|hold. The clips named,
    or why it can't be used."""
    if len(b) > 64 << 10:
        raise ValueError("too big")
    try:
        s = b.decode("utf-8")
    except UnicodeDecodeError:
        raise ValueError("not UTF-8 text")
    if s.startswith("\ufeff"):
        s = s[1:]
    lines = [(i + 1, l.strip()) for i, l in enumerate(s.split("\n"))]
    lines = [x for x in lines if x[1]]

    def num(t):
        if t.count(",") > 1 or ("," in t and "." in t) or not re.match(r"^[+-]?(\d+([.,]\d*)?|[.,]\d+)([eE][+-]?\d+)?$", t):
            raise ValueError("not a number: " + t)
        return float(t.replace(",", "."))

    if len(lines) < 3:
        raise ValueError("it needs an offset line, a length line and at least one clip")

    def head(k, word):
        n, l = lines[k]
        f = l.split()
        if len(f) != 2 or f[0] != word:
            raise ValueError("line %d: not %s and a number" % (n, word))
        try:
            return num(f[1])
        except ValueError as e:
            raise ValueError("line %d: %s" % (n, e))

    offset, length = head(0, "offset"), head(1, "length")
    if abs(offset) > 600:
        raise ValueError("line %d: the offset is over 600 s" % lines[0][0])
    if not 0 < length <= 3600:
        raise ValueError("line %d: the length is not between 0 and 3600 s" % lines[1][0])
    clips, last = [], None
    for n, l in lines[2:]:
        f = [x.strip() for x in l.split("|")]
        if len(f) != 4:
            raise ValueError("line %d: not NN|seconds|dB|hold" % n)
        if not AD_NAME.match(f[0]) or f[0].lower() in [c.lower() for c in clips]:
            raise ValueError("line %d: an odd or repeated clip name: %s" % (n, f[0]))
        try:
            at, db = num(f[1]), num(f[2])
        except ValueError as e:
            raise ValueError("line %d: %s" % (n, e))
        if not 0 <= at <= length or (last is not None and at <= last):
            raise ValueError("line %d: the time is outside the film or not after the clip before it" % n)
        if not 0 <= db <= 40:
            raise ValueError("line %d: the dB is not between 0 and 40" % n)
        if f[3] not in ("0", "1"):
            raise ValueError("line %d: hold is not 0 or 1" % n)
        clips.append(f[0])
        last = at
    return clips


def ogg_head(head):
    """574: the start of an Ogg Vorbis clip as the helper plays it: the first
    page holds the Vorbis identification header, 1 channel at 24000 Hz. What
    is wrong, or "" """
    if len(head) < 28 or head[:4] != b"OggS" or head[4] != 0:
        return "not an Ogg file"
    p = 27 + head[26]  # the page header, then its segment table
    if len(head) < p + 30 or head[p:p + 7] != b"\x01vorbis":
        return "not Ogg Vorbis (no identification header first)"
    if int.from_bytes(head[p + 7:p + 11], "little") != 0:
        return "an unknown Vorbis version"
    ch, rate = head[p + 11], int.from_bytes(head[p + 12:p + 16], "little")
    if ch != 1 or rate != 24000:
        return "not mono at 24000 Hz (%d channels, %d Hz)" % (ch, rate)
    return ""


def ad_files(ad):
    """the audio description's clips: (where it is read from, its path in the
    game folder), and what is wrong with them"""
    out, bad = [], []
    if not os.path.isdir(ad):
        return out, ["audio description: no clips folder: " + ad + " (give it with --ad)"]
    for cut in sorted(os.listdir(ad)):
        d = os.path.join(ad, cut)
        if not os.path.isdir(d) or not AD_NAME.match(cut):
            bad.append("audio description: not a cutscene's folder: " + cut)
            continue
        names = sorted(os.listdir(d))
        if "timing.txt" in names:
            # a film the helper times itself (573): every clip it names is here
            f = os.path.join(d, "timing.txt")
            try:
                with open(f, "rb") as h:
                    for c in parse_timing(h.read()):
                        if c + ".ogg" not in names and c + ".wav" not in names:
                            bad.append("audio description: %s\\timing.txt names clip %s, which isn't there" % (cut, c))
                out.append((f, os.path.join(AD_REL, cut, "timing.txt")))
            except ValueError as e:
                bad.append("audio description: %s\\timing.txt can't be used: %s" % (cut, e))
        for n in names:
            f = os.path.join(d, n)
            if n == "timing.txt":
                continue
            if not re.match(r"^\d\d\.(ogg|wav)$", n) or not os.path.isfile(f):
                bad.append("audio description: not a clip: %s\\%s" % (cut, n))
                continue
            if n.endswith(".wav") and n[:2] + ".ogg" in names:
                bad.append("audio description: clip %s\\%s is there as both .ogg and .wav" % (cut, n[:2]))
                continue
            with open(f, "rb") as h:
                head = h.read(512)
            if n.endswith(".ogg"):
                why = ogg_head(head)
                if why:
                    bad.append("audio description: %s\\%s: %s" % (cut, n, why))
                    continue
                out.append((f, os.path.join(AD_REL, cut, n)))
                continue
            # RIFF....WAVE, then the format: PCM (1) or extensible (0xFFFE), 16 bits
            i = head.find(b"fmt ")
            ok = head[:4] == b"RIFF" and head[8:12] == b"WAVE" and i >= 12 and \
                int.from_bytes(head[i + 8:i + 10], "little") in (1, 0xFFFE) and \
                int.from_bytes(head[i + 22:i + 24], "little") == 16
            if not ok:
                bad.append("audio description: not a 16-bit PCM WAV: %s\\%s" % (cut, n))
                continue
            out.append((f, os.path.join(AD_REL, cut, n)))
    if not out and not bad:
        bad.append("audio description: the clips folder is empty: " + ad)
    return out, bad


def voice_files(voices):
    """1.1: the recorded voices: (where it is read from, its path in the game
    folder), and what is wrong with them. Every line of index.txt has its clip,
    every clip is in index.txt, every clip is Ogg Vorbis mono at 24 kHz."""
    if not os.path.isdir(voices):
        return [], ["voices: no voices folder: " + voices + " (give it with --voices)"]
    idx = os.path.join(voices, "index.txt")
    if not os.path.isfile(idx):
        return [], ["voices: no index.txt in " + voices]
    out, bad, want = [(idx, os.path.join(VOICES_REL, "index.txt"))], [], set()
    with open(idx, encoding="utf-8") as f:
        for n, l in enumerate(f.read().splitlines(), 1):
            if not l.strip() or l.startswith("#"):
                continue
            p = l.split(";")
            if len(p) != 4 or not AD_NAME.match(p[0]) or not AD_NAME.match(p[1]):
                bad.append("voices: index.txt line %d not understood: %s" % (n, l))
                continue
            want.add(os.path.normcase(os.path.join(p[1], p[0] + ".ogg")))
    have = set()
    for who in sorted(os.listdir(voices)):
        d = os.path.join(voices, who)
        if who == "index.txt":
            continue
        if not os.path.isdir(d) or not AD_NAME.match(who):
            bad.append("voices: not a speaker's folder: " + who)
            continue
        for n in sorted(os.listdir(d)):
            f = os.path.join(d, n)
            if not re.match(r"^[A-Za-z0-9_-]{1,64}\.ogg$", n) or not os.path.isfile(f):
                bad.append("voices: not a clip: %s\\%s" % (who, n))
                continue
            with open(f, "rb") as h:
                why = ogg_head(h.read(512))
            if why:
                bad.append("voices: %s\\%s: %s" % (who, n, why))
                continue
            have.add(os.path.normcase(os.path.join(who, n)))
            out.append((f, os.path.join(VOICES_REL, who, n)))
    bad += ["voices: in index.txt, but no clip: " + x for x in sorted(want - have)]
    bad += ["voices: a clip not in index.txt: " + x for x in sorted(have - want)]
    return out, bad


def gate_shipped(game, files):
    """gate 1 for what isn't read from the game folder: is it what's installed?"""
    bad = []
    for src, rel in files:
        g = os.path.join(game, rel)
        if not os.path.isfile(g):
            bad.append("not installed: " + rel)
        elif os.path.getsize(g) != os.path.getsize(src) or md5(g) != md5(src):
            bad.append("installed, but not the one shipped: " + rel)
    return bad


def gate_ad_extra(game, clips, rel_root=AD_REL, what="--ad"):
    """gate 1: clips installed on the PC that --ad (or --voices) doesn't ship"""
    root = os.path.join(game, rel_root)
    ship = {os.path.normcase(rel) for _, rel in clips}
    bad = []
    for d, _, names in os.walk(root):
        for n in names:
            rel = os.path.relpath(os.path.join(d, n), game)
            if os.path.normcase(rel) not in ship:
                bad.append("installed, but not in %s: %s" % (what, rel))
    return sorted(bad)


def gate_folders(game, expansions):
    """only the files that belong there, and all of them"""
    have = {x.lower(): x for _, x in mod_files(game, expansions)}
    want = {x.lower(): x for x in ALLOWED}
    return (["mod folders: not in the list of allowed files: " + have[k] for k in sorted(set(have) - set(want))] +
            ["mod folders: missing: " + want[k] for k in sorted(set(want) - set(have))])


def gate_credits():
    """574: every library the helper and the installer are built with is in
    credits.txt, by name and version (its licence text goes there too)"""
    try:
        with open(os.path.join(REPO, "docs", "release", "credits.txt"), encoding="utf-8") as f:
            lines = f.read().splitlines()
    except OSError:
        return []  # missing: said by the TEXTS check
    bad = []
    for part in ("helper", "installer"):
        mods = os.path.join(REPO, part, "vendor", "modules.txt")
        if not os.path.isfile(mods):
            continue
        with open(mods, encoding="utf-8") as f:
            for l in f:
                m = re.match(r"^# (\S+) v(\S+)", l)
                if m:
                    name, ver = m.group(1).rsplit("/", 1)[-1], m.group(2)
                    if not any(name in x and ver in x for x in lines):
                        bad.append("credits.txt doesn't list %s %s (%s/vendor)" % (m.group(1), ver, part))
    return bad


def gate_helper(exe, version):
    """the installed helper was built from the repository's helper"""
    bad = []
    if not os.path.isfile(exe):
        return ["helper: it isn't in the game folder: " + exe]
    if file_version(exe) != four(version):
        bad.append("helper: the installed one's Windows version is %s, not %s" % (file_version(exe), four(version)))
    info = sh(GO, "version", "-m", exe).stdout
    m = re.search(r"vcs\.revision=([0-9a-f]{40})", info)
    if not m:
        bad.append("helper: the installed one doesn't say what it was built from")
    elif sh("git", "diff", "--quiet", m.group(1), "HEAD", "--", "helper", ":(exclude)helper/nvda", cwd=REPO).returncode:
        bad.append("helper: the installed one was built from %s, and the helper has changed since" % m.group(1)[:8])
    if "vcs.modified=true" in info:
        bad.append("helper: the installed one was built with changes that weren't committed")
    if sh("git", "status", "--porcelain", "--", "helper", cwd=REPO).stdout.strip():
        bad.append("helper: the repository's has changes that aren't committed")
    return bad


def build(folder, exe):
    env = dict(os.environ, CGO_ENABLED="0")
    # never -s -w: Smart App Control blocks stripped builds on Agon's PC
    r = subprocess.run([GO, "build", "-trimpath", "-o", exe, "."], cwd=os.path.join(REPO, folder), env=env)
    if r.returncode:
        raise Stop("the %s didn't build" % folder)


def compile_scripts(folder):
    """gate 5; compile.py takes the build-tools lock by itself, and waits for it"""
    r = sh(sys.executable, os.path.join(REPO, "tools", "checks", "compile.py"), folder)
    print((r.stdout + r.stderr).strip())
    if r.returncode == 3:
        raise Stop("the compiler is in use by another build: run this again later")
    if r.returncode:
        raise Stop("the release scripts don't compile")


def check_zip(zpath, stage, leaks_noted=False):
    """gates 6 and 7 on the finished zip (leaks_noted: --dev-payload, the
    leak finds are only printed)"""
    bad, n = leaks.zipped(zpath)
    if leaks_noted:
        for l in bad:
            print("DEV PAYLOAD, would stop a release: " + l)
        bad = []
    with zipfile.ZipFile(zpath) as z:
        inside = {i.filename.replace("/", "\\"): hashlib.md5(z.read(i)).hexdigest() for i in z.infolist()}
    want = {n: md5(os.path.join(stage, n)) for n in TOP if n != "payload"}
    want |= {"payload\\manifest.txt": md5(os.path.join(stage, "payload", "manifest.txt")),
            "payload\\wa-keys.txt": md5(os.path.join(stage, "payload", "wa-keys.txt"))}
    with open(os.path.join(stage, "payload", "manifest.txt"), encoding="utf-8") as f:
        for l in f.read().splitlines():
            if l and not l.startswith(";"):
                h, _, rel = l.split(" ", 2)
                want["payload\\" + rel] = h
    for k in sorted(set(inside) | set(want)):
        if inside.get(k) != want.get(k):
            bad.append("the zip and the manifest don't agree about " + k)
    print("The zip: %d files looked at, %d finds" % (n, len(bad)))
    return bad


# The same rules as helper/netgate_test.go (keep the two in step).
NET_ALLOWED = {"helper/online.go", "helper/online_test.go"}  # net, net/..., crypto/tls
EXEC_ALLOWED = {"helper/single.go"}  # os/exec: starts the game with -debugscripts
# winhttp or wininet named in a file: only the vendored error-code table
DLL_ALLOWED = {"helper/vendor/golang.org/x/sys/windows/zerrors_windows.go"}
XSYS = "helper/vendor/golang.org/x/sys/windows/"
# other names a Go file may use only where listed (any case), exact paths
NAMED_ONLY = [
    ("shellexecute", "only installer/shortcut.go may start a program this way",
     {"installer/shortcut.go", XSYS + "syscall_windows.go", XSYS + "zsyscall_windows.go"}),
    ("startprocess", "nothing may start a program this way", set()),
    ("createprocess", "only helper/single.go may start another program (through os/exec)",
     {XSYS + f for f in ("exec_windows.go", "syscall_windows.go", "types_windows.go", "zerrors_windows.go", "zsyscall_windows.go")}),
    ("ws2_32", "only helper/online.go may use the network", {XSYS + "syscall_windows.go", XSYS + "zsyscall_windows.go"}),
    ("mswsock", "only helper/online.go may use the network", {XSYS + "syscall_windows.go", XSYS + "zsyscall_windows.go"}),
    ("wsock32", "only helper/online.go may use the network", set()),
]
# a raw socket call (through x/sys/windows, syscall or an alias), outside vendor
SOCK_CALL = re.compile(r"\.(?:Socket|WSAStartup|WSASocket\w*|Connect|Bind|Listen|Accept\w*|Sendto|Recvfrom|"
                       r"WSASend\w*|WSARecv\w*|GetAddrInfoW|Setsockopt|Getsockopt|Closesocket|WSAIoctl)\(")
IMPORT_BLOCK = re.compile(r'(?:^|;)[ \t]*import[ \t]*\(([^)]*)\)', re.M)
IMPORT_ONE = re.compile(r'(?:^|;)[ \t]*import[ \t]+(?:[\w.]+[ \t]+)?["`]([^"`]+)["`]', re.M)
IMPORT_PATH = re.compile(r'["`]([^"`]+)["`]')


def go_imports(text):
    """every import path in a Go file: in a block or alone, indented or not,
    in double quotes or backticks"""
    text = re.sub(r"/\*.*?\*/", "", text, flags=re.S)
    text = re.sub(r"//[^\n]*", "", text)
    found = IMPORT_ONE.findall(text)
    for block in IMPORT_BLOCK.findall(text):
        found += IMPORT_PATH.findall(block)
    return found


def net_problems(rel, text):
    """what a Go file does against the network gate"""
    bad = []
    vendored = "/vendor/" in rel
    for imp in go_imports(text):
        netty = imp == "net" or imp.startswith("net/") or imp == "golang.org/x/net" or imp.startswith("golang.org/x/net/") or imp == "crypto/tls"
        if netty and not (rel in NET_ALLOWED or (vendored and imp == "net")):
            bad.append('network: %s imports "%s": only helper/online.go may use the network' % (rel, imp))
        if imp == "os/exec" and rel not in EXEC_ALLOWED:
            bad.append('network: %s imports "os/exec": only helper/single.go may start another program' % rel)
    low = text.lower()
    for dll in ("winhttp", "wininet"):
        if dll in low and rel not in DLL_ALLOWED:
            bad.append("network: %s names %s: only helper/online.go may use the network" % (rel, dll))
    for name, why, allowed in NAMED_ONLY:
        if name in low and rel not in allowed:
            bad.append("network: %s names %s: %s" % (rel, name, why))
    m = SOCK_CALL.search(text)
    if m and not vendored:
        bad.append("network: %s makes a socket call (%s): only helper/online.go may use the network, through net/http" % (rel, m.group(0)))
    return bad


HOST_LABEL = re.compile(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?")


def report_host(url):
    """The host of an address of exactly the form https://<host>/, parsed
    (the same rules as reportHost in helper/online.go), or "" for anything
    else: a placeholder, #, ?, %, @, a port, a path, an empty or odd label."""
    if "REPLACE-ME" in url or re.search(r'[#?%@<>"\'\\\s]', url):
        return ""
    try:
        p = urllib.parse.urlsplit(url)
        port = p.port
    except ValueError:
        return ""
    host = p.hostname or ""
    if (p.scheme != "https" or p.username is not None or p.password is not None or port is not None
            or p.path != "/" or p.query or p.fragment or not host or url != "https://" + host + "/"):
        return ""
    if not all(HOST_LABEL.fullmatch(l) for l in host.split(".")):
        return ""
    return host


def report_address_ok(url, domain):
    host = report_host(url)
    if not host:
        return False
    return host.endswith(".workers.dev") or bool(domain and (host == domain or host.endswith("." + domain)))


def report_address_problems(online_go, wrangler_toml):
    """575: the report service's address in online.go and the account in
    wrangler.toml are filled in, in the shape the helper accepts"""
    bad = []
    m = re.search(r'^const reportBaseURL = "([^"]*)"', online_go, re.M)
    d = re.search(r'^const reportDomain = "([^"]*)"', online_go, re.M)
    domain = d.group(1) if d else ""
    if not m:
        bad.append("network: helper/online.go has no reportBaseURL")
    else:
        url = m.group(1)
        if not report_address_ok(url, domain):
            bad.append("network: helper/online.go's reportBaseURL is %s: fill in the Worker's address, https://<name>.workers.dev/ or on reportDomain (tools/cloud/DEPLOY.md)" % url)
    a = re.search(r'^account_id\s*=\s*"([^"]*)"', wrangler_toml, re.M)
    if not a or "REPLACE-ME" in a.group(1) or not re.fullmatch(r"[0-9a-f]{32}", a.group(1)):
        bad.append("network: tools/cloud/witcher-access/wrangler.toml's account_id is %s: fill in the account (tools/cloud/DEPLOY.md)" % (a.group(1) if a else "missing"))
    return bad


def gate_network(placeholder_stops=True):
    """575: only helper/online.go may use the network (the same rules as
    helper/netgate_test.go), and the address and account must be filled in"""
    bad, checked = [], 0
    for part in ("helper", "installer"):
        for root, _, files in os.walk(os.path.join(REPO, part)):
            for n in files:
                if not n.endswith(".go"):
                    continue
                full = os.path.join(root, n)
                rel = os.path.relpath(full, REPO).replace(os.sep, "/")
                with open(full, encoding="utf-8", errors="replace") as f:
                    bad += net_problems(rel, f.read())
                checked += 1
    if checked < 20:
        bad.append("network: only %d Go files found: the gate isn't looking in the right place" % checked)
    with open(os.path.join(REPO, "helper", "online.go"), encoding="utf-8") as f:
        online_go = f.read()
    with open(os.path.join(REPO, "tools", "cloud", "witcher-access", "wrangler.toml"), encoding="utf-8") as f:
        wrangler_toml = f.read()
    for line in report_address_problems(online_go, wrangler_toml):
        if placeholder_stops:
            bad.append(line)
        else:
            print("NOTE: " + line)
    return bad


def gate_whatsnew():
    """815: the game's What's new script is made from What's new.txt and VERSION"""
    bad = whatsnew_ws.check()
    return [bad] if bad else []


def gate_whatsnew_version(version):
    """815: What's new names the version being built in its first heading"""
    try:
        bad = whatsnew_ws.release_problems(version)
    except whatsnew_ws.WhatsNewError as e:
        bad = "What's new.txt: %s" % e
    return [bad] if bad else []


def check_only(a):
    """the gates that need only the repository"""
    hard = gate_version(a.version)
    hard += ["missing: docs/release/" + n for n in TEXTS if not os.path.isfile(os.path.join(REPO, "docs", "release", n))]
    hard += gate_credits()
    hard += gate_network(placeholder_stops=False)
    hard += gate_update_key()
    hard += gate_whatsnew()
    if hard:
        raise Stop("\n  ".join(hard))
    print("Check only: the version numbers, What's new, the release texts, the credits, the network gate and the update key pass.")


def release(a):
    dry = a.dry is not None
    test = a.test_update is not None
    if test and (dry or a.no_sign):
        raise Stop("--test-update makes a signed zip: not with --dry or --no-sign")
    dev = a.dev_payload
    if dev and not test:
        raise Stop("--dev-payload is for --test-update only: a release never carries the dev scripts")
    name = zip_name(test_version(a.version, a.test_version) if test else a.version)
    out = os.path.abspath(a.test_update if test else a.dry if dry else a.out)
    key = os.path.abspath(a.test_key if test else a.key)
    if test and os.path.normcase(key) == os.path.normcase(os.path.abspath(a.key)):
        raise Stop("--test-update is signed with the update-test key, never the real one")
    if not dry and not a.no_sign and not os.path.isfile(key):
        raise Stop("the update%s key's private half isn't at %s: the zip must be signed (tools/release/RELEASING.md), or --no-sign for a test zip" % ("-test" if test else "", key))
    for inside, what in ((REPO, "repository"), (os.path.abspath(a.game), "game folder")):
        if os.path.normcase(out + os.sep).startswith(os.path.normcase(inside + os.sep)):
            raise Stop("the output folder must be outside the " + what)
    if a.no_compile and not dry:
        raise Stop("--no-compile is for --dry only")

    # gates 1 to 3
    expansions = os.path.abspath(a.expansions or os.path.join(a.game, EXPANSIONS))
    clips, hard = ad_files(os.path.abspath(a.ad))
    voices, voice_bad = voice_files(os.path.abspath(a.voices))
    hard += voice_bad
    cues, cue_bad = cuelib.cue_files()
    hard += cue_bad
    soft = gate_installed(a.game)
    shipped = list(clips) + list(voices)
    if os.path.normcase(expansions) != os.path.normcase(os.path.join(a.game, EXPANSIONS)):
        shipped += [x for x in mod_files(a.game, expansions) if x[1].startswith(EXPANSIONS + os.sep)]
    soft += gate_shipped(a.game, shipped) + gate_ad_extra(a.game, clips) + \
        gate_ad_extra(a.game, voices, VOICES_REL, "--voices") + cuelib.gate(a.game, cues)
    hard += gate_early(a.game) + gate_folders(a.game, expansions)
    helper_bad = gate_helper(os.path.join(a.game, HELPER), a.version)
    soft += helper_bad
    hard += gate_version(a.version)
    for src, _, want in NVDA:
        p = os.path.join(REPO, "helper", "nvda", src)
        if not os.path.isfile(p):
            hard.append("missing: helper/nvda/" + src)
        elif sha256(p) != want:
            hard.append("helper/nvda/%s isn't NV Access's own file: its checksum is %s" % (src, sha256(p)))
    hard += ["missing: docs/release/" + n for n in TEXTS if not os.path.isfile(os.path.join(REPO, "docs", "release", n))]
    hard += gate_credits()
    hard += gate_network()
    hard += gate_update_key()
    hard += gate_whatsnew()
    if soft and not dry and not test:
        hard = soft + hard
    for l in soft if dry or test else []:
        print("WOULD STOP: " + l if dry else "TEST UPDATE, would stop a release: " + l)
    if hard:
        raise Stop("\n  ".join(hard))
    print("Installed against the repository: " + ("%d things to put right before the real build" % len(soft) if soft else "the same"))

    stage = os.path.join(out, name) if dry else os.path.join(out, "build", name)
    if os.path.exists(stage):
        shutil.rmtree(stage)
    payload = os.path.join(stage, "payload")
    os.makedirs(payload)

    # gates 4 and 5: the scripts
    scripts = os.path.join(payload, SCRIPTS)
    if dev:
        # the dev scripts as they are, so the test leaves a dev build as it was
        src = os.path.join(REPO, "mod", "scripts", "local")
        os.makedirs(scripts)
        for n in sorted(os.listdir(src)):
            if os.path.isfile(os.path.join(src, n)):
                copy(os.path.join(src, n), os.path.join(scripts, n))
        print("DEV PAYLOAD: %d scripts from mod/scripts/local, unchanged (never publish it)" % len(os.listdir(scripts)))
    else:
        try:
            problems = release_scripts.make(os.path.join(REPO, "mod", "scripts", "local"), scripts)
        except release_scripts.Stop as e:
            raise Stop("the release scripts: %s" % e)
        if problems:
            raise Stop("the release scripts:\n  " + "\n  ".join(problems))
    if not a.no_compile:
        compile_scripts(scripts)

    # the installer
    exe = os.path.join(stage, INSTALLER)
    if a.no_build:
        copy(os.path.join(REPO, "installer", INSTALLER), exe)
    else:
        build("installer", exe)
    if file_version(exe) != four(a.version):
        raise Stop("the installer's Windows version is %s, not %s" % (file_version(exe), four(a.version)))
    with open(os.path.join(REPO, "tools", "release", "Read me.txt"), encoding="utf-8") as f:
        readme = f.read()
    with open(os.path.join(stage, "Read me.txt"), "w", encoding="utf-8", newline="\r\n") as f:
        f.write(readme)  # Windows line ends, whatever the checkout has
    with open(os.path.join(REPO, "tools", "release", WHATSNEW), encoding="utf-8") as f:
        news = f.read()
    with open(os.path.join(stage, WHATSNEW), "w", encoding="utf-8", newline="\r\n") as f:
        f.write(news)  # 815: the same, as the Read me
    for n in TEXTS:
        copy(os.path.join(REPO, "docs", "release", n), os.path.join(stage, n))

    # the payload, read from the game folder
    files = [os.path.join(SCRIPTS, n) for n in os.listdir(scripts)]
    for src, rel in mod_files(a.game, expansions) + clips + voices:
        copy(src, os.path.join(payload, rel))
        files.append(rel)
    cuelib.write(os.path.join(payload, cuelib.CUES_REL), cues)  # 591: one per sound event, with its volume
    files += [os.path.join(cuelib.CUES_REL, n) for n, _ in cues]
    print("Cues heard in the settings: %d sounds, %.1f MB, one per sound event" % (
        len(cues), sum(len(p) for _, p in cues) / 1e6))
    print("Audio description: %d clips (%d Ogg, %d WAV), %d timing files from %s" % (
        sum(r.endswith((".ogg", ".wav")) for _, r in clips), sum(r.endswith(".ogg") for _, r in clips),
        sum(r.endswith(".wav") for _, r in clips), sum(r.endswith("timing.txt") for _, r in clips), os.path.abspath(a.ad)))
    print("Recorded voices: %d clips, %.1f MB, from %s" % (
        len(voices) - 1, sum(os.path.getsize(s) for s, _ in voices) / 1e6, os.path.abspath(a.voices)))
    for rel in (XML, HELPER):
        if rel == HELPER and (helper_bad or test):
            # dry or a test update only (a real build has stopped): the helper
            # of the working tree, the one under test
            os.makedirs(os.path.join(payload, os.path.dirname(HELPER)), exist_ok=True)
            build("helper", os.path.join(payload, HELPER))
        elif rel == XML:
            copy(os.path.join(REPO, "mod", "config", "witcheraccess.xml"), os.path.join(payload, rel))
        else:
            copy(os.path.join(a.game, rel), os.path.join(payload, rel))
        files.append(rel)
    copy(os.path.join(REPO, "helper", "WitcherAccessSpeech.ini"), os.path.join(payload, HELPER_INI))
    files.append(HELPER_INI)
    for src, rel, _ in NVDA:
        copy(os.path.join(REPO, "helper", "nvda", src), os.path.join(payload, rel))
        files.append(rel)
    copy(exe, os.path.join(payload, UPDATER))  # 598: the helper starts this one for an update
    files.append(UPDATER)
    with open(os.path.join(REPO, "mod", "config", "wa-keys.txt"), encoding="utf-8") as f:
        keys = f.read()
    if dev:
        print("Key list: unchanged, with the dev key lines (--dev-payload)")
    else:
        keys, gone = release_scripts.release_keys(keys)
        if not gone:
            raise Stop("the key list: the test lines to take out weren't found")
        print("Key list: %d test lines taken out" % gone)
    with open(os.path.join(payload, "wa-keys.txt"), "w", encoding="utf-8", newline="\r\n") as f:
        f.write(keys)

    # the manifest: md5 size path
    lines = ["; Witcher Access %s payload: md5, size in bytes, path in the game folder" % a.version]
    total = 0
    for rel in sorted(files, key=str.lower):
        f = os.path.join(payload, rel)
        size = os.path.getsize(f)
        total += size
        lines.append("%s %d %s" % (md5(f), size, rel))
    with open(os.path.join(payload, "manifest.txt"), "w", encoding="utf-8", newline="\r\n") as f:
        f.write("\n".join(lines) + "\n")
    print("Payload: %d files, %.1f MB" % (len(files), total / 1e6))

    # gate 6
    bad, n = leaks.folder(stage)
    print("Leak check: %d files looked at, %d finds" % (n, len(bad)))
    extra = gate_contents(stage)
    print("Contents check: %d things wrong" % len(extra))
    bad += extra
    if dev:
        for l in bad:
            print("DEV PAYLOAD, would stop a release: " + l)
        bad = []
    if bad:
        raise Stop("the leak check:\n  " + "\n  ".join(bad))
    if dry:
        print("Dry run: no zip. Everything else is in " + stage)
        return

    # the zip, files at its top, checked before it gets its name
    zpath = os.path.join(out, name + ".zip")
    part = zpath + ".part"
    write_zip(stage, part)
    bad = check_zip(part, stage, leaks_noted=dev)
    if bad:
        os.remove(part)
        raise Stop("the finished zip:\n  " + "\n  ".join(bad))
    os.replace(part, zpath)
    print("Zip: %s (%.1f MB)" % (zpath, os.path.getsize(zpath) / 1e6))
    if os.path.exists(zpath + ".sig"):
        os.remove(zpath + ".sig")  # never an old signature beside a new zip
    if a.no_sign:
        print("NOT SIGNED (--no-sign): a test zip only; the mod's updater would refuse it")
        return
    if not sign_zip(zpath, key, test):
        if os.path.exists(zpath + ".sig"):
            os.remove(zpath + ".sig")
        raise Stop("the zip is made but its signature isn't right: no .sig was kept. Don't publish it")
    print("Signed: %s.sig, checked against the helper's %skey" % (zpath, "update-test " if test else ""))
    if test:
        print("TEST UPDATE ONLY, never publish it: signed with the update-test key, which a normal update refuses. "
              "Use it with the helper's -updatetest: "
              "tools/release/RELEASING.md, \"Testing an update on your own PC\"")


def write_zip(stage, zpath):
    with zipfile.ZipFile(zpath, "w", zipfile.ZIP_DEFLATED, compresslevel=9) as z:
        for dirpath, _, names in os.walk(stage):
            for n in sorted(names):
                f = os.path.join(dirpath, n)
                z.write(f, os.path.relpath(f, stage))


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--game", default=GAME)
    ap.add_argument("--out", default=r"C:\Mods\release")
    ap.add_argument("--version", default=make_version_syso.read_version(), help="default: tools/release/VERSION")
    ap.add_argument("--no-build", action="store_true", help="use installer/Install Witcher Access.exe as it is")
    ap.add_argument("--dry", metavar="DIR", help="everything but the zip, in DIR")
    ap.add_argument("--no-compile", action="store_true", help="dry only: leave the compiler out")
    ap.add_argument("--ad", default=AD, help="the audio description's clips: a folder of <cutscene>\\NN.ogg (or NN.wav)")
    ap.add_argument("--voices", default=VOICES, help="1.1: the recorded voices: index.txt and <who>\\<vid>.ogg")
    ap.add_argument("--expansions", help="the modWitcherAccessExpansions folder (default: the game folder's)")
    ap.add_argument("--check-only", action="store_true", help="only the gates that need the repository alone, then stop")
    ap.add_argument("--key", default=SIGNING, help="the update key's private half (598)")
    ap.add_argument("--no-sign", action="store_true", help="a test zip: no signature (the updater refuses it)")
    ap.add_argument("--test-update", metavar="DIR", help="598: a signed zip at a newer version, in DIR, to test an update on this PC (RELEASING.md)")
    ap.add_argument("--test-version", help="--test-update's version (default: VERSION with .1 added)")
    ap.add_argument("--test-key", default=SIGNING_TEST, help="--test-update's key: the update-test key's private half, never the real one")
    ap.add_argument("--dev-payload", action="store_true",
                    help="--test-update only: mod/scripts/local and wa-keys.txt unchanged (the dev build), not the release copies")
    a = ap.parse_args()
    try:
        if a.check_only:
            check_only(a)
            return
        release(a)
    except Stop as e:
        print("STOPPED, no zip was made: %s" % e)
        sys.exit(1)


if __name__ == "__main__":
    main()
