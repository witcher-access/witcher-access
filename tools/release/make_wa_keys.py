"""Make mod/config/wa-keys.txt, the installer's key list (build 526).

Compares an input.settings that has the mod's keys with the player's copy
from before the mod (Agon's input.settings and input.settings.wa-backup of
16 October). Reads both, writes neither.

Per context ([Exploration] and so on) the list has:
  +line  a line the mod adds (every Action=WA_ line)
  -line  a game line the mod took away (in the backup, not in the current file)
  =line  a game line that shares a key with one of ours (allowed: the
         installer adds our line beside it; any other game line on that key
         is the player's own choice, and the installer leaves the key alone)

Usage: python tools/release/make_wa_keys.py <current input.settings> <backup> [--extra FILE] [-o OUT]
--extra adds hand-written lines (same format, with [context] headings) on
top, for keys a build adds that the current file doesn't have yet.
Default OUT is mod/config/wa-keys.txt.
"""
import argparse
import collections
import os
import sys

HEADER = """; Witcher Access key list for the installer (build 526).
; Made by tools/release/make_wa_keys.py from Agon's input.settings and his
; pre-mod backup, then read by hand. Per [context]:
;   +line  a line the mod adds (the WA_ prefix marks every one)
;   -line  a game line the mod takes away (only if it is still exactly there)
;   =line  a game line that may share a key with one of ours
; A line starting with ; is a note.
"""


def parse(path):
    secs = collections.OrderedDict()
    cur = None
    with open(path, encoding="utf-8-sig") as f:
        for line in f.read().splitlines():
            line = line.strip()
            if line.startswith("["):
                cur = line
                secs.setdefault(cur, [])
            elif line and cur is not None:
                secs[cur].append(line)
    return secs


def key_of(line):
    return line.split("=", 1)[0]


def is_wa(line):
    return "Action=WA_" in line


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("current")
    ap.add_argument("backup")
    ap.add_argument("--extra")
    here = os.path.dirname(os.path.abspath(__file__))
    ap.add_argument("-o", default=os.path.join(here, "..", "..", "mod", "config", "wa-keys.txt"))
    a = ap.parse_args()

    cur, bak = parse(a.current), parse(a.backup)
    extra = parse(a.extra) if a.extra else {}
    out = [HEADER]
    counts = collections.Counter()
    for ctx in list(cur) + [c for c in extra if c not in cur]:
        lines = cur.get(ctx, [])
        before = bak.get(ctx, [])
        adds = [l for l in lines if is_wa(l)]
        adds += [l[1:] for l in extra.get(ctx, []) if l.startswith("+") and l[1:] not in adds]
        removed = []
        for l in before:
            if not is_wa(l) and l not in lines and l not in removed:
                removed.append(l)
        wa_keys = {key_of(l) for l in adds}
        shared = []
        for l in lines:
            if not is_wa(l) and key_of(l) in wa_keys and l not in shared:
                shared.append(l)
        if not (adds or removed):
            continue
        out.append("\n" + ctx + "\n")
        out += ["+" + l + "\n" for l in adds]
        out += ["-" + l + "\n" for l in removed]
        out += ["=" + l + "\n" for l in shared]
        counts["+"] += len(adds)
        counts["-"] += len(removed)
        counts["="] += len(shared)
        print("%-28s add %3d  take away %2d  share %2d" % (ctx, len(adds), len(removed), len(shared)))
    with open(a.o, "w", encoding="utf-8", newline="\n") as f:
        f.write("".join(out))
    print("Wrote %s: %d to add, %d to take away, %d sharing a key" % (a.o, counts["+"], counts["-"], counts["="]))


if __name__ == "__main__":
    sys.exit(main())
