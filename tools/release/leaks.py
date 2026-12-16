"""The release's leak check: nothing private, and nothing of the workshop, may
be in a file that players get (item 20).

Looked for in every byte of every file, as plain text and as Windows wide
text: names, email addresses, folders of the PC the mod is built on. Looked
for in file names: logs, saves, settings and backup files. Text inside a
packed file (a bundle, a cache) can only be seen where the packer left it
readable; nothing private goes into those.

A find is allowed only when it is written down in ALLOWED.

Usage: python tools/release/leaks.py <folder or zip>
Exit code 0 = nothing found, 1 = something found.
"""
import os
import re
import sys
import zipfile

# private words (576): words that must never be written in this repository,
# because its code is public (the user part of the maker's email address,
# for one), are kept one to a line in a file outside it, next to the
# project: Witcher3-Access-research/release/private-words.txt. Without that
# file the check still runs, without them, and says so.
PRIVATE_FILE = os.path.join(os.path.dirname(os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))),
                            "Witcher3-Access-research", "release", "private-words.txt")


def private_words():
    try:
        with open(PRIVATE_FILE, encoding="utf-8") as f:
            return [w.strip().lower() for w in f if w.strip() and not w.startswith("#")]
    except OSError:
        return []


PRIVATE = private_words()

# what must not be there, in any case; \ and / both count in a path (S below)
NAMES = [r"klinaku", r"\bagon\b", r"\bclaude\b", r"anthropic"] + [re.escape(w) for w in PRIVATE]
PATHS = [r"[a-z]:S+users(?:S|\b)", r"[a-z]:S+mods(?:S|\b)", r"[a-z]:S+redkit", r"[a-z]:S+steamlibrary",
         r"[a-z]:S+tools(?:S|\b)", r"S+onedrive(?:S|\b)", r"S+worktrees(?:S|\b)"]
EMAIL = r"[a-z0-9][a-z0-9._%+-]+@[a-z0-9][a-z0-9-]+(?:\.[a-z0-9-]+)*\.(?:com|org|net|uk|eu|io|co|de|me|gov|edu|info)\b"
# in a packed file a short word turns up by chance: there only the long ones count
PACKED = (".bundle", ".cache", ".store", ".w3strings", ".dll")
SHORT = {r"\bagon\b", r"\bclaude\b"}

# the maker's name, and only in these files; on the island, only these lines
CREDIT = "Witcher Access. Made by Agon Klinaku, built with Claude."
ALLOWED = [
    (r"witcheraccess_islegate\.ws$", "Witcher Access, made by Agon Klinaku."),  # the gate's stone
    (r"witcheraccess_islestone\.ws$", CREDIT),
    (r"^(credits|licence|Read me)\.txt$", "Agon Klinaku"),
    (r"^credits\.txt$", "Claude"),
    # 1.1: the island's words tables (wa_isle_words.csv, wa_isle_narrator_clips.csv,
    # cooked into the add-on, 997) hold the gate's and the stone's two lines
    # above; the bundle is packed, so only the name itself can be seen there
    (r"(^|\\)dlc\\dlcwitcheraccess\\content\\blob0\.bundle$", "Agon Klinaku"),
]

FILE_NAMES = re.compile(r"(^|\\)(general\.ini|input\.settings|user\.settings|dx12user\.settings|mods\.settings|"
                        r"scriptslog[^\\]*|speechqueue\.txt|thumbs\.db|desktop\.ini|who\.txt)$|"
                        r"\.(log|sav|bak|tmp|orig|old|pdb|go|py|pyc|md|dmp|w2mod|csv)$|~$|"
                        r"(^|\\)(logs|gamesaves|screenshots|\.git)\\", re.I)


def pattern(p):
    if p.startswith("[a-z]:"):
        p = "(?<!htt)(?<!http)" + p  # a web address is no drive
    return re.compile(p.replace("S+", r"[\\/]+").replace("S", r"[\\/]"), re.I)


TEXT = [(p, pattern(p)) for p in NAMES + PATHS] + [(EMAIL, re.compile(EMAIL, re.I))]


def in_text(rel, text, packed):
    for p, r in TEXT:
        if packed and p in SHORT:
            continue
        for m in r.finditer(text):
            a = text[max(0, m.start() - 40):m.end() + 40]
            yield "".join(c if c.isprintable() else "." for c in a)


def data(rel, b):
    """the finds in one file's bytes"""
    packed = rel.lower().endswith(PACKED)
    out = []
    t = b.decode("latin-1")
    for pat, words in ALLOWED:
        if re.search(pat, rel.replace("/", "\\"), re.I):
            t = t.replace(words, "")
    out += list(in_text(rel, t, packed))
    for start in (0, 1):  # wide text at even and odd places
        half = b[start:]
        half = half[:len(half) // 2 * 2]
        # a byte over 0 in the high half can't be plain English: a break
        lo, hi = half[0::2], half[1::2]
        if not any(x in lo.lower() for x in (b"klinaku", b"agon", b"claude", b"anthropic", b"users", b"mods", b"redkit",
                                             b"steamlibrary", b"tools", b"onedrive", b"worktrees", b"@")
                   + tuple(w.encode("latin-1", "ignore") for w in PRIVATE)):
            continue
        out += ["(wide) " + x for x in in_text(rel, bytes(l if h == 0 else 1 for l, h in zip(lo, hi)).decode("latin-1"), packed)]
    seen = []
    for x in out:
        if x not in seen:
            seen.append(x)
    return seen


def name(rel):
    return FILE_NAMES.search(rel.replace("/", "\\")) is not None


def folder(root):
    bad, n = [], 0
    for d, _, names in os.walk(root):
        for f in sorted(names):
            p = os.path.join(d, f)
            rel = os.path.relpath(p, root)
            n += 1
            if name(rel):
                bad.append(rel + ": a file of this kind must not be there")
            with open(p, "rb") as h:
                bad += [rel + ": " + x for x in data(rel, h.read())]
    return bad, n


def zipped(path):
    bad, n = [], 0
    with zipfile.ZipFile(path) as z:
        if z.comment:
            bad += ["the zip's comment: " + x for x in data("comment", z.comment)]
        for i in z.infolist():
            n += 1
            if name(i.filename):
                bad.append(i.filename + ": a file of this kind must not be there")
            bad += [i.filename + " (its name): " + x for x in data("name", i.filename.encode("utf-8"))]
            bad += [i.filename + ": " + x for x in data(i.filename, z.read(i))]
            bad += [i.filename + " (extra bytes): " + x for x in data("extra", i.extra + i.comment)]
    return bad, n


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    if not PRIVATE:
        print("note: no private words (%s not found): checked without them" % PRIVATE_FILE)
    found, count = (zipped if os.path.isfile(sys.argv[1]) else folder)(sys.argv[1])
    for x in found:
        print("LEAK: " + x)
    print("%d files looked at, %d finds" % (count, len(found)))
    sys.exit(1 if found else 0)
