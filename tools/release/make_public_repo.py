"""Make the public code repository's folder (576): the parts of Witcher Access
that are programs, for Nexus Mods and anyone who wants to see what they do.

What goes in (from this repository's last commit, never from files not yet
committed): helper/, installer/, tools/cloud/ and the release scripts, with
the README, LICENSE and .gitignore kept in tools/release/public/. Nothing
else: no game scripts, docs, sounds, game files or logs.

Then it checks every file for what must never be public (the private words in
Witcher3-Access-research/release/private-words.txt, email addresses, a PC's
user folders, keys and tokens, logs and saves) and, if all is clean, commits
it in the folder's own git repository, as "Witcher Access" with no email.

It never creates anything online and never pushes: publishing is the
maker's yes, done by hand.

Usage: python tools/release/make_public_repo.py [--out FOLDER] [--check-only]
The default folder is Witcher3-Access-public next to the project.
"""
import argparse
import io
import os
import re
import shutil
import subprocess
import sys
import tarfile

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
import leaks  # noqa: E402  (its private words)

REPO = os.path.dirname(os.path.dirname(HERE))
PUBLIC_FILES = os.path.join(HERE, "public")
DEFAULT_OUT = os.path.join(os.path.dirname(REPO), "Witcher3-Access-public")

PATHS = ["helper", "installer", "tools/cloud",
         "tools/release/leaks.py", "tools/release/make_release.py", "tools/release/make_version_syso.py",
         "tools/release/make_wa_keys.py", "tools/release/release_scripts.py", "tools/release/Read me.txt",
         "tools/release/What's new.txt", "tools/release/whatsnew_ws.py",
         "tools/release/make_public_repo.py"]
EXTRA = ["README.md", "LICENSE", ".gitignore"]
AUTHOR = ["-c", "user.name=Witcher Access", "-c", "user.email=noreply@witcher-access.invalid"]

EMAIL = re.compile(r"[a-z0-9][a-z0-9._%+-]*@[a-z0-9][a-z0-9-]*(?:\.[a-z0-9-]+)+", re.I)
# other people's addresses in their own licence files are theirs to show
EMAIL_OK = [(r"^helper/vendor/", None), (r".*", r"^(noreply@anthropic\.com|noreply@witcher-access\.invalid)$")]
USERS = re.compile(r"[a-z]:[\\/]+users[\\/]+([^\\/\"'`\r\n]*)", re.I)
# placeholders in comments and messages; tests (below) use made-up people
USERS_OK = ("(your name)", "(name)", "(folder)", "name")
TOKENS = re.compile(r"gh[opsu]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|sk-ant-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}"
                    r"|-----BEGIN [A-Z ]*PRIVATE KEY-----|(?:api_token|API_TOKEN|apikey|secret)\s*[=:]\s*['\"][^'\"\s]{16,}")
BAD_NAMES = re.compile(r"(^|/)(scriptslog[^/]*|speechqueue\.txt|input\.settings|.*\.settings|who\.txt|desktop\.ini)$|"
                       r"\.(log|sav|bak|tmp|dmp|exe|zip|w2mod|bundle|cache)$|(^|/)(node_modules|\.wrangler)/", re.I)


def git(*a, cwd=REPO, check=True):
    return subprocess.run(["git", *a], cwd=cwd, check=check, capture_output=True)


def export(out):
    """the PATHS as they are in the last commit, into out"""
    tar = git("archive", "--format=tar", "HEAD", "--", *PATHS).stdout
    with tarfile.open(fileobj=io.BytesIO(tar)) as t:
        t.extractall(out, filter="data")
    for f in EXTRA:
        shutil.copyfile(os.path.join(PUBLIC_FILES, f), os.path.join(out, f))


def finds(out):
    bad, n = [], 0
    for d, dirs, names in os.walk(out):
        dirs[:] = [x for x in dirs if x != ".git"]
        for f in sorted(names):
            p = os.path.join(d, f)
            rel = os.path.relpath(p, out).replace("\\", "/")
            n += 1
            # made-up people and addresses are what the tests feed the code:
            # there only the private words count
            is_test = rel.endswith("_test.go") or "/test/" in rel or "/testdata/" in rel
            if BAD_NAMES.search(rel):
                bad.append(rel + ": a file of this kind must not be public")
            b = open(p, "rb").read()
            texts = [b.decode("latin-1")]
            for start in (0, 1):  # Windows wide text, as in leaks.py
                half = b[start:len(b) - (len(b) - start) % 2]
                texts.append(bytes(l if h == 0 else 1 for l, h in zip(half[0::2], half[1::2])).decode("latin-1"))
            for t in texts:
                low = t.lower()
                for w in leaks.PRIVATE:
                    if w in low:
                        bad.append(rel + ": a private word")
                if is_test:
                    continue
                for m in EMAIL.finditer(t):
                    a = m.group(0)
                    if not any(re.search(fp, rel) and (ap is None or re.search(ap, a, re.I)) for fp, ap in EMAIL_OK):
                        bad.append(rel + ": an email address: " + a)
                for m in USERS.finditer(t):
                    who = m.group(1).strip().lower()
                    if who and not who.startswith(USERS_OK):
                        bad.append(rel + ": a user folder: " + m.group(0))
                for m in TOKENS.finditer(t):
                    bad.append(rel + ": what looks like a key or token: " + m.group(0)[:12] + "...")
    seen = []
    for x in bad:
        if x not in seen:
            seen.append(x)
    return seen, n


def main():
    ap = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    ap.add_argument("--out", default=DEFAULT_OUT)
    ap.add_argument("--check-only", action="store_true", help="make and check the folder, don't commit")
    a = ap.parse_args()
    if not leaks.PRIVATE:
        sys.exit("stop: no private words (%s): the check can't be trusted without them" % leaks.PRIVATE_FILE)
    out = os.path.abspath(a.out)
    if os.path.commonpath([out, REPO]) == REPO:
        sys.exit("stop: the public folder can't be inside this repository")
    if os.path.isdir(out) and os.listdir(out) and not os.path.isdir(os.path.join(out, ".git")):
        sys.exit("stop: %s has files and is not the public repository" % out)
    os.makedirs(out, exist_ok=True)
    if not os.path.isdir(os.path.join(out, ".git")):
        git("init", "-q", "-b", "main", cwd=out)
    # a fresh copy each time: everything but .git goes first
    for x in os.listdir(out):
        if x != ".git":
            p = os.path.join(out, x)
            shutil.rmtree(p) if os.path.isdir(p) else os.remove(p)
    export(out)
    bad, n = finds(out)
    for x in bad:
        print("FOUND: " + x)
    print("%d files, %d finds" % (n, len(bad)))
    if bad:
        sys.exit(1)
    if a.check_only:
        return
    src = git("rev-parse", "--short", "HEAD").stdout.decode().strip()
    git("add", "-A", cwd=out)
    if not git("status", "--porcelain", cwd=out).stdout.strip():
        print("nothing changed since the last public commit")
        return
    msg = "Witcher Access: the speech helper, the installer and the report service (project %s)" % src
    git(*AUTHOR, "commit", "-q", "-m", msg, cwd=out)
    print("committed in %s: %s" % (out, git("log", "--oneline", "-1", cwd=out).stdout.decode().strip()))


if __name__ == "__main__":
    main()
