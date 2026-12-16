"""What's new: one text for the zip and the game (version 815).

tools/release/What's new.txt is the only place the list is written. It goes
at the top of the release zip beside Read me.txt (make_release.py), and this
tool turns it into the script the game reads it from,
mod/scripts/local/witcheraccess_whatsnew_text.ws (the menu's pages and rows,
witcheraccess_whatsnew.ws). The version the game names after an update comes
from tools/release/VERSION.

    python tools/release/whatsnew_ws.py           write the script
    python tools/release/whatsnew_ws.py --check   exit 1 if it is out of date

The text's shape: a few lines of introduction (not in the game), then
sections, newest first. A section starts with a line "Version 1.2, ...";
inside it a line "Added" or "Fixed" starts a group, and
each change is a line starting "- ". Blank lines are ignored. No double
quotes or backslashes (the game's strings), no tabs. No "Next update"
section: players must not read plans as promises, so the next update's
lines wait in docs/release/whats-new-next.md until its release.
"""
import os
import re
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(HERE))
TEXT = os.path.join(HERE, "What's new.txt")
VERSION_FILE = os.path.join(HERE, "VERSION")
OUT = os.path.join(REPO, "mod", "scripts", "local", "witcheraccess_whatsnew_text.ws")

MAX_LINE = 240      # a row's words; longer lines are hard to follow by ear
MAX_ROWS = 400      # far below the compiler's switch limit (about 800 cases)


class WhatsNewError(Exception):
    pass


def read_version():
    with open(VERSION_FILE, encoding="utf-8") as f:
        v = f.read().strip()
    if not re.fullmatch(r"\d+\.\d+(\.\d+)?", v):
        raise WhatsNewError("VERSION is not like 1.1 or 1.0.1: %r" % v)
    return v


def version_code(v):
    """1.0.1 -> 10001, 1.1 -> 10100: bigger for every later version."""
    parts = [int(x) for x in v.split(".")] + [0]
    major, minor, patch = parts[0], parts[1], parts[2]
    if minor > 99 or patch > 99 or major > 9:
        raise WhatsNewError("version %s does not fit the code (major up to 9, minor and patch up to 99)" % v)
    return major * 10000 + minor * 100 + patch


def parse(path=TEXT):
    """[(title, [(group, [lines])])], newest first."""
    with open(path, encoding="utf-8-sig") as f:
        raw = f.read().replace("\r\n", "\n").split("\n")
    sections = []
    for n, line in enumerate(raw, 1):
        s = line.strip()
        if not s:
            continue
        if '"' in s or "\\" in s or "\t" in line:
            raise WhatsNewError("line %d: no double quotes, backslashes or tabs, please" % n)
        if s.lower().startswith("next update"):
            raise WhatsNewError("line %d: no Next update section in the shipped list; its lines wait in docs/release/whats-new-next.md" % n)
        if s.startswith("Version "):
            sections.append((s, []))
            continue
        if not sections:
            continue    # the introduction
        title, groups = sections[-1]
        if s in ("Added", "Fixed"):
            groups.append((s, []))
            continue
        if s.startswith("- "):
            if not groups:
                raise WhatsNewError("line %d: a change before Added or Fixed in %s" % (n, title))
            item = s[2:].strip()
            if len(item) > MAX_LINE:
                raise WhatsNewError("line %d: longer than %d characters" % (n, MAX_LINE))
            groups[-1][1].append(item)
            continue
        raise WhatsNewError("line %d is not a section, Added, Fixed or a change starting '- ': %r" % (n, s))
    if not sections:
        raise WhatsNewError("no sections found")
    for title, groups in sections:
        if not groups or any(not items for _, items in groups):
            raise WhatsNewError("section %r has an empty group or no changes" % title)
    titles = [t for t, _ in sections]
    if len(set(titles)) != len(titles):
        raise WhatsNewError("two sections with the same title")
    return sections


def rows_of(sections):
    """[(page, words)]: each group's heading row, then its changes."""
    rows = []
    for p, (_, groups) in enumerate(sections):
        for group, items in groups:
            rows.append((p, "%s, %d %s" % (group, len(items), "change" if len(items) == 1 else "changes")))
            for item in items:
                rows.append((p, item))
    if len(rows) > MAX_ROWS:
        raise WhatsNewError("%d rows, more than %d: split the script" % (len(rows), MAX_ROWS))
    return rows


def render(sections, version):
    rows = rows_of(sections)
    first = []
    count = []
    for p in range(len(sections)):
        mine = [i for i, (q, _) in enumerate(rows) if q == p]
        first.append(mine[0])
        count.append(len(mine))
    out = []
    w = out.append
    w("// Witcher Access: What's new, the text (version 815).")
    w("// MADE BY tools/release/whatsnew_ws.py FROM tools/release/What's new.txt")
    w("// AND tools/release/VERSION. Do not edit by hand: change the text and run")
    w("// python tools/release/whatsnew_ws.py (the release checks they match).")
    w("")
    w("// the mod's version, as players see it")
    w("function WA_WnVersion() : string")
    w("{")
    w('\treturn "%s";' % version)
    w("}")
    w("")
    w("// the same as a number, bigger for every later version (1.1 is 10100)")
    w("function WA_WnVersionCode() : int")
    w("{")
    w("\treturn %d;" % version_code(version))
    w("}")
    w("")
    w("// the sections (pages), newest first")
    w("function WA_WnPageCount() : int")
    w("{")
    w("\treturn %d;" % len(sections))
    w("}")
    w("")
    w("function WA_WnPageTitle( p : int ) : string")
    w("{")
    w("\tswitch ( p )")
    w("\t{")
    for p, (title, _) in enumerate(sections):
        w('\t\tcase %d: return "%s";' % (p, title))
    w("\t}")
    w('\treturn "";')
    w("}")
    w("")
    w("// a page's first row and how many rows it has")
    w("function WA_WnPageFirst( p : int ) : int")
    w("{")
    w("\tswitch ( p )")
    w("\t{")
    for p in range(len(sections)):
        w("\t\tcase %d: return %d;" % (p, first[p]))
    w("\t}")
    w("\treturn 0;")
    w("}")
    w("")
    w("function WA_WnPageRows( p : int ) : int")
    w("{")
    w("\tswitch ( p )")
    w("\t{")
    for p in range(len(sections)):
        w("\t\tcase %d: return %d;" % (p, count[p]))
    w("\t}")
    w("\treturn 0;")
    w("}")
    w("")
    w("function WA_WnRowCount() : int")
    w("{")
    w("\treturn %d;" % len(rows))
    w("}")
    w("")
    w("// a row's words: a group's heading (Added, 5 changes) or one change")
    w("function WA_WnRowText( r : int ) : string")
    w("{")
    w("\tswitch ( r )")
    w("\t{")
    for r, (_, words) in enumerate(rows):
        w('\t\tcase %d: return "%s";' % (r, words))
    w("\t}")
    w('\treturn "";')
    w("}")
    w("")
    w("// a row's own tag (the menu finds rows by tag; every row needs its own)")
    w("function WA_WnRowTag( r : int ) : name")
    w("{")
    w("\tswitch ( r )")
    w("\t{")
    for r in range(len(rows)):
        w("\t\tcase %d: return 'WA_Wn%d';" % (r, r))
    w("\t}")
    w("\treturn '';")
    w("}")
    w("")
    return "\r\n".join(out)


def expected():
    return render(parse(), read_version())


def current():
    if not os.path.exists(OUT):
        return None
    with open(OUT, encoding="utf-8", newline="") as f:
        return f.read()


def check():
    """'' when the script matches the text and VERSION, else what is wrong."""
    try:
        want = expected()
    except WhatsNewError as e:
        return "What's new.txt: %s" % e
    have = current()
    # line endings as git left them on this PC do not count
    if have is None or have.replace("\r\n", "\n") != want.replace("\r\n", "\n"):
        return ("mod/scripts/local/witcheraccess_whatsnew_text.ws does not match What's new.txt and VERSION: "
                "run python tools/release/whatsnew_ws.py")
    return ""


def release_problems(version):
    """The list's newest section must be the version being built."""
    sections = parse()
    if not sections:
        return "What's new.txt has no Version section"
    title = sections[0][0]
    if not re.match(r"Version %s(,|$)" % re.escape(version), title):
        return "What's new.txt starts with %r, not Version %s" % (title, version)
    return ""


def main(argv):
    if "--check" in argv:
        bad = check()
        if bad:
            print(bad)
            return 1
        print("What's new: the script matches the text")
        return 0
    try:
        text = expected()
    except WhatsNewError as e:
        print("What's new.txt: %s" % e)
        return 1
    with open(OUT, "w", encoding="utf-8", newline="") as f:
        f.write(text)
    print("wrote %s (%d sections)" % (os.path.relpath(OUT, REPO), len(parse())))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
