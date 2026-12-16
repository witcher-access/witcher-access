"""Make the release copy of the mod's scripts (1.0). The repository's scripts
and the PC's are only read.

What the copy loses:
  - comments
  - whole test files (DROP_FILES), when nothing else uses what they declare;
    else only their unused parts
  - console commands (every "exec function"), when nothing else uses them
  - the settings rows that are only for tests (CODE_OUT)
  - what the test keys do (EMPTY: the functions stay, empty; INSTEAD: they do
    something else)
  - the log lines of the LOG_OUT channels, when making their words has no
    other effect. The channels the helper reads can't be in the list.
  - the WA_ functions nothing reaches any more

Each step is proved on the spot, from whatever scripts are there (never a
fixed count), and a failed proof stops it. Line numbers stay the same as the
repository's, so a script error in a player's report can be looked up.

Known gaps, no case today (541's review): members(), ++ and GAME_SAFE could each misjudge code not written yet.

Usage: python tools/release/release_scripts.py <scripts folder> <new folder>
"""
import collections
import os
import re
import sys

REPO = os.path.abspath(os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", ".."))

# test files nothing else uses
DROP_FILES = ["witcheraccess_menudiag.ws", "witcheraccess_rumbletest.ws",
              "witcheraccess_selftest.ws", "witcheraccess_inmeasure.ws",
              "witcheraccess_isleprobe.ws", "witcheraccess_listtest.ws",
              # 589: HQ's climb probe (665, log only). The climb tone and the gap
              # cue use its look and its gap check, so only its unused parts go,
              # and its channel WAClimb is in LOG_OUT
              "witcheraccess_climbprobe.ws",
              # 1.1: two of Lantern Isle's test tools (997) that nothing else uses;
              # isleprobe9, islerun, isletest and isletestb stay (the lessons
              # use some of what they declare), their console parts taken out
              "witcheraccess_islebatch.ws", "witcheraccess_isletestclips.ws"]
# the overnight tour: every one of these, and the island's part of it, must go
NIGHT_FILES = re.compile(r"witcheraccess_(night\w*|isleprobe)\.ws$")
# its one line in the functions that speak: "if ( WA_NightMuted( ... ) ) { return; }"
NIGHT_MUTE = "WA_NightMuted"
# test machines: only their fields stay (other scripts look at them), no function.
# Nothing can make one: the build stops if "new" one is left
BARE_CLASSES = ["CWATour"]

# test keys: Shift and 0 held (the route test), End and its long press (the
# high contrast lab)
EMPTY = ["WA_HcLab", "WA_HcLabDown", "WA_ItTick", "WA_TourTick"]
# ... but never silent: Shift and 0 held does what the tap does, the sound test
INSTEAD = {"WA_BenchStart": " WA_SoundTest(); "}

# key lines that only start a test
KEY_LINES_OUT = ["IK_End=(Action=WA_HcLab)"]

# words about tests: taken out where found
WORDS_OUT = [("; hold Shift and 0 for a second, the route test", ""),
             ("and Agon's fights;", "and test fights;"),
             ("100 metres, testing", "100 metres")]

# settings rows that are only for tests: code taken out, each found exactly once
CODE_OUT = []  # 591: the picture test row and its code taken out of the repository
# what the settings XML still names (its group is hidden), but no script may
ROWS_GONE = {"WA_PicTest"}
WORDS_GONE = ["Picture test", "Press F12", ", testing", "route test", "Route test"]

# log channels that fill the log and are for building the mod, not for a bug
# report. Kept on purpose: WASpeech and the other speech channels, WAPointer,
# WAHover, WitcherAccess (the version line), and WAGuide, WANav, WAScan and
# WAPlan, which say why a walk went as it did.
LOG_OUT = ["WAMeasure", "WAScope", "WANT", "WAGrid", "WAPing", "WANavKnow", "WAHcMeasure",
           "WANavCheck", "WANavLook", "WATour", "WATest", "WAContrast",
           # 589: the climb probe's channel. The climb tone's and the gap cue's
           # lines share it (WA_ClpLog), so theirs go too, but for the ones that
           # say something went wrong
           "WAClimb"]
# ... but a line of theirs that says something went wrong stays
LOG_KEEP = re.compile(r"not load|n't load|missing|failed|could ?n[o']t|gone|stalled|lost", re.I)

# the mod's lines that come before the game's first [MOVIES] line. The helper
# tells by them that the mod loaded, so they stay whatever their channel, and the
# build stops if one is gone. make_release.py checks this list against the kept
# session logs.
EARLY = [("WAHover", "frames ")]

# a command named in words looked at by hand: they only reach the log
COMMAND_WORDS_OK = {
    ("WA_JumpTest", "waroachjump"),   # WA_RideLog
    ("WA_FcTick", "wacvd"),           # WA_FcCvdOff's reason, WA_FcLog
    ("WA_IbTick", "waisletest"),      # WA_IbStop's reason, WA_IbLog
    ("WA_RoomAsk", "waroom"),         # the reason, to the log or HQ's route notes
}

# the mod's maker is named only here: the island's plaques
CREDIT = "Witcher Access. Made by Agon Klinaku, built with Claude."

TOKEN = re.compile(r"""(?P<ws>\s+)|(?P<com>//[^\n]*|/\*.*?\*/)|(?P<str>"(?:\\.|[^"\\\n])*")|(?P<nam>'[^'\n]*')|"""
                   r"""(?P<id>[A-Za-z_]\w*)|(?P<num>\d[\w.]*)|(?P<op>==|!=|<=|>=|\+=|-=|\*=|/=|&&|\|\||.)""", re.S)
OPEN, CLOSE = {"(": ")", "{": "}", "[": "]"}, {")", "}", "]"}
SETS = ("=", "+=", "-=", "*=", "/=")
KEYWORDS = {"if", "for", "while", "switch", "return", "else", "do", "case", "break", "continue", "new", "delete"}


class Stop(Exception):
    pass


def lex(text, where):
    out = []
    for m in TOKEN.finditer(text):
        k, t = m.lastgroup, m.group()
        if k == "op" and t in "\"'":
            raise Stop("%s line %d: a quote that isn't closed" % (where, text.count("\n", 0, m.start()) + 1))
        if k == "com":
            k, t = "ws", ("\n" * t.count("\n")) or " "
        out.append((k, t))
    return out


def blank(toks):
    """the same number of lines, nothing in them"""
    return "\n" * sum(t.count("\n") for k, t in toks)


def words_of(toks):
    """every name used, in code and in quotes"""
    w = set()
    for k, t in toks:
        if k == "id":
            w.add(t)
        elif k in ("str", "nam"):
            w.update(re.findall(r"[A-Za-z_]\w*", t))
    return w


class Item:
    """One thing at the top of a file: a function, a field, a class..."""

    def __init__(self, f, toks):
        self.file, self.toks = f, toks
        real = [x for x in toks if x[0] != "ws"]
        self.ann = real[1][1] if real[0][1] == "@" else ""
        i, ids = 0, []
        if self.ann:
            i = next(j for j, x in enumerate(real) if x[1] == ")") + 1
        while i < len(real) and real[i][1] not in ("(", "{", ";", "=", ":"):
            if real[i][0] == "id":
                ids.append(real[i][1])
            i += 1
        self.mods = set()
        for w in ("function", "event", "class", "struct", "enum", "state"):
            if w in ids:
                at = ids.index(w)
                self.kind, self.mods = w, set(ids[:at])
                self.name = ids[at + 1] if at + 1 < len(ids) else ""
                return
        self.kind, self.name = "field", ids[-1] if ids else ""

    def body(self):
        """the places of the body's { and } in toks"""
        i = next((i for i, x in enumerate(self.toks) if x == ("op", "{")), None)
        return None if i is None else (i, match(self.toks, i))

    def text(self):
        return "".join(t for k, t in self.toks)

    def words(self):
        return words_of(self.toks)


def match(toks, i):
    want = [OPEN[toks[i][1]]]
    for j in range(i + 1, len(toks)):
        t = toks[j][1] if toks[j][0] == "op" else ""
        if t in OPEN:
            want.append(OPEN[t])
        elif t in CLOSE:
            if t != want.pop():
                raise Stop("brackets that don't match")
            if not want:
                return j
    raise Stop("a bracket that isn't closed")


def split(f, toks):
    """a file's tokens as items, with the blank stretches between as strings"""
    parts, i, n = [], 0, len(toks)
    while i < n:
        if toks[i][0] == "ws" or toks[i] == ("op", ";"):
            parts.append(toks[i][1])
            i += 1
            continue
        j = i
        while True:
            if j >= n:
                raise Stop("%s: an unfinished end" % f)
            t = toks[j][1] if toks[j][0] == "op" else ""
            if t == ";":
                break
            if t == "{":
                j = match(toks, j)
                break
            if t in OPEN:
                j = match(toks, j)
            j += 1
        parts.append(Item(f, toks[i:j + 1]))
        i = j + 1
    return parts


def after_ws(toks, j):
    while j < len(toks) and toks[j][0] == "ws":
        j += 1
    return j


class Scripts:
    def __init__(self, folder):
        self.files, self.report, self.commands = {}, [], set()
        for f in sorted(os.listdir(folder)):
            if not f.endswith(".ws"):
                raise Stop("not a script in the scripts folder: " + f)
            with open(os.path.join(folder, f), "rb") as h:
                b = h.read()
            if b[:2] in (b"\xff\xfe", b"\xfe\xff"):
                raise Stop(f + " is UTF-16: not expected")
            self.files[f] = split(f, lex(b.decode("latin-1").replace("\r\n", "\n"), f))
        self.early = {(p.file, p.name): solid(p) for p in self.items() if early_in(p)}

    def items(self):
        for f in self.files:
            for p in self.files[f]:
                if isinstance(p, Item):
                    yield p

    def say(self, s):
        self.report.append(s)

    def take_out(self, gone):
        gone = set(map(id, gone))
        for f, parts in self.files.items():
            self.files[f] = [blank(p.toks) if id(p) in gone else p for p in parts]

    # --- test files, console commands, test keys, words ----------------------

    def unmute(self):
        """the overnight tour's mute line, out of the functions that speak"""
        want = [x for x in lex(") { return; }", "unmute") if x[0] != "ws"]
        where = []
        for p in self.items():
            if NIGHT_FILES.match(p.file):
                continue
            for i in reversed([i for i, x in enumerate(p.toks) if x == ("id", NIGHT_MUTE)]):
                a = i - 1
                head = []
                while a >= 0 and len(head) < 3:
                    if p.toks[a][0] != "ws":
                        head.insert(0, p.toks[a])
                    if len(head) < 3:
                        a -= 1
                ok = head[1:] == [("id", "if"), ("op", "(")] and head[0][1] in (";", "{", "}")
                j = after_ws(p.toks, i + 1)
                ok = ok and p.toks[j] == ("op", "(")
                e = match(p.toks, j) if ok else j
                args = [x for x in p.toks[j + 1:e] if x[0] != "ws"]
                ok = ok and all(x[0] in ("id", "num") or x == ("op", ",") for x in args)
                end = e
                for w in want:
                    end = after_ws(p.toks, end + 1)
                    ok = ok and end < len(p.toks) and p.toks[end] == w
                if not ok:
                    raise Stop("%s (%s) uses %s in another way than the one line" % (p.name, p.file, NIGHT_MUTE))
                p.toks = p.toks[:a + 1] + [("ws", blank(p.toks[a + 1:end + 1]) or " ")] + p.toks[end + 1:]
                where.append("%s (%s)" % (p.name, p.file))
        self.say("the overnight tour's mute line taken out: %d (%s)" % (len(where), ", ".join(sorted(where)) or "none"))

    def bare_classes(self):
        for name in BARE_CLASSES:
            found = [p for p in self.items() if p.name == name and p.kind == "class"]
            if len(found) != 1:
                raise Stop("test class %s: found %d times" % (name, len(found)))
            p = found[0]
            a, b = p.body()
            new, i, n = p.toks[:a + 1], a + 1, 0
            while i < b:
                s = i  # one thing in the class: to its ";" or its closing "}"
                while i < b and p.toks[i] not in (("op", ";"), ("op", "{")):
                    i += 1
                if i < b and p.toks[i] == ("op", "{"):
                    i = match(p.toks, i)
                part = p.toks[s:i + 1]
                if i < b and {("id", "function"), ("id", "event")} & set(part):
                    part, n = [("ws", blank(part) or " ")], n + 1
                new += part if i < b else p.toks[s:b]
                i += 1
            p.toks = new + p.toks[b:]
            self.say("test class %s: only its fields stay, %d functions taken out" % (name, n))

    def drop_files(self):
        night = [f for f in sorted(self.files) if NIGHT_FILES.match(f)]
        files = [f for f in DROP_FILES if f not in night] + night
        for f in DROP_FILES:
            if f not in self.files:
                self.say("test file already gone: " + f)
        for f in files:
            if f not in self.files:
                continue
            mine = set()
            for p in self.files[f]:
                if not isinstance(p, Item):
                    continue
                if p.ann == "replaceMethod":
                    raise Stop(f + " replaces a game function: it can't be left out")
                if p.ann != "wrapMethod":
                    mine.add(p.name)
                    if p.kind == "enum":
                        mine.update(w for w in p.words() if w.startswith(("WA", "EWA", "wa")))
            used = ["%s (%s) uses %s" % (p.name, p.file, ", ".join(sorted(p.words() & mine)))
                    for p in self.items() if p.file not in files and "exec" not in p.mods and p.words() & mine]
            if used and f in night:
                raise Stop("the overnight tour must go, but the release would still use %s: %s" % (f, "; ".join(used)))
            if used:
                self.say("NOT left out, only its unused parts go: %s, because %s" % (f, "; ".join(used)))
                continue
            self.say("left out: %s (%d things declared, none used elsewhere)" % (f, len(mine)))
            self.commands |= {p.name for p in self.files[f] if isinstance(p, Item) and "exec" in p.mods}
            del self.files[f]

    def drop_exec(self):
        ex = [p for p in self.items() if "exec" in p.mods]
        self.commands |= {p.name for p in ex}
        bad = ["%s is used in %s (%s)" % (t, p.name, p.file)
               for p in self.items() if "exec" not in p.mods for k, t in p.toks if k == "id" and t in self.commands]
        if bad:
            raise Stop("a console command is used by the mod's own code: " + "; ".join(bad))
        self.take_out(ex)
        self.say("console commands taken out: %d, none used by the mod's code" % len(self.commands))

    def empty_tests(self):
        for name in EMPTY + sorted(INSTEAD):
            found = [p for p in self.items() if p.name == name and p.kind == "function"]
            if len(found) != 1:
                raise Stop("test key function %s: found %d times" % (name, len(found)))
            p = found[0]
            a, b = p.body()
            if [t for k, t in p.toks[:a] if k != "ws"][-1] != ")":
                raise Stop(name + " gives an answer: can't be emptied")
            p.toks = p.toks[:a + 1] + [("ws", INSTEAD.get(name, "") + (blank(p.toks[a:b]) or " "))] + p.toks[b:]
            if name in INSTEAD:
                p.toks = p.toks[:a + 1] + lex(p.toks[a + 1][1], name) + p.toks[a + 2:]
        self.say("test keys made to do nothing: " + ", ".join(EMPTY))
        self.say("test keys made to do something else: " + ", ".join("%s {%s}" % x for x in sorted(INSTEAD.items())))

    def words_out(self):
        for a, b in WORDS_OUT:
            n = 0
            for p in self.items():
                for i, (k, t) in enumerate(p.toks):
                    if k == "str" and a in t:
                        p.toks[i] = (k, t.replace(a, b))
                        n += 1
            self.say('words taken out, %d time(s): "%s"' % (n, a))

    def code_out(self):
        for code in CODE_OUT:
            want, found = [x for x in lex(code, "CODE_OUT") if x[0] != "ws"], []
            for p in self.items():
                at = [i for i, x in enumerate(p.toks) if x[0] != "ws"]
                for k in range(len(at) - len(want) + 1):
                    if p.toks[at[k]] == want[0] and [p.toks[i] for i in at[k:k + len(want)]] == want:
                        found.append((p, at[k], at[k + len(want) - 1] + 1))
            if len(found) != 1:
                raise Stop("%s: found %d times, not once" % (code, len(found)))
            p, a, b = found[0]
            p.toks = p.toks[:a] + [("ws", blank(p.toks[a:b]) or " ")] + p.toks[b:]
        self.say("test rows' code taken out: " + ", ".join(sorted(ROWS_GONE)))

    # --- log lines -------------------------------------------------------------

    # the game's own functions that only answer
    GAME_SAFE = re.compile(r"^(Get|Is|Has|Vec|Abs|Round|Floor|Ceil|FloatTo|IntTo|NameTo|Str[A-Z]|StrTo|StringTo|BoolTo|Angle|Deg2Rad|Rad2Deg|"
                           r"Clamp|Min|Max|Sqrt|Pow|Size$|Cos|Sin|Tan|Atan|Acos|NoTrailZeros|EngineTimeTo|GameTime|Matrix|RotForward|"
                           r"Contains$|FindFirst$|LogF$|SqrF$)")

    def purity(self):
        """is_pure(name): is calling it certain to change nothing?"""
        funcs = collections.defaultdict(list)
        for p in self.items():
            if p.kind == "function":
                funcs[p.name].append(p)
            elif p.kind in ("class", "state"):
                members(p, funcs)
        self.funcs = funcs
        pure = {}

        def is_pure(name):
            if name not in pure:
                if name not in funcs:
                    pure[name] = bool(self.GAME_SAFE.match(name))
                else:
                    pure[name] = False  # while it's being looked at: itself isn't proof
                    pure[name] = all(body_pure(p) for p in funcs[name])
            return pure[name]

        def body_pure(p):
            if p.ann in ("wrapMethod", "replaceMethod") or p.mods & {"timer", "latent", "exec", "entry"} or not p.body():
                return False
            real = [x for x in p.toks if x[0] != "ws"]
            a = real.index(("op", "{"))
            head, body = real[:a], real[a:]
            if ("id", "out") in head:
                return False
            own = set()
            for i, x in enumerate(body):
                if x == ("id", "var"):
                    j = i + 1
                    while body[j][1] != ":":
                        if body[j][0] == "id":
                            own.add(body[j][1])
                        j += 1
            given = {x[1] for i, x in enumerate(head) if x[0] == "id" and i + 1 < len(head) and head[i + 1][1] in (":", ",")}
            for i, (k, t) in enumerate(body):
                if k == "op" and t in SETS:
                    left = left_side(body, i)
                    if not left or left[0][1] not in own and not (len(left) == 1 and left[0][1] in given):
                        return False
                    if len(left) > 1 and any(x == ("op", ".") for x in left):
                        return False  # a thing's own value: perhaps not only ours
                if k == "id" and t in ("new", "delete", "super", "parent", "virtual_parent", "wrappedMethod"):
                    return False
                if k == "id" and body[i + 1:i + 2] == [("op", "(")] and t not in KEYWORDS:
                    if t in ("PushBack", "Clear", "Resize", "Grow", "Erase", "Insert", "Remove"):
                        if not (i >= 2 and body[i - 1][1] == "." and body[i - 2][1] in own and body[i - 3][1] != "."):
                            return False
                    elif not is_pure(t):
                        return False
            return True

        self.is_pure = is_pure

    def args_pure(self, toks):
        """"" or what it is that may do more than make words"""
        for i, (k, t) in enumerate(toks):
            if k == "op" and t in SETS:
                return "a value set in it"
            if k == "id" and t in ("new", "delete"):
                return "makes a thing"
            if k == "id":
                j = after_ws(toks, i + 1)
                if j < len(toks) and toks[j] == ("op", "(") and not self.is_pure(t):
                    return t
        return ""

    def logs(self):
        read = helper_channels()
        if not {"WASpeech", "WASpeechQ", "WAPointer"} <= read:
            raise Stop("the helper's channels weren't found in its source: " + ", ".join(sorted(read)))
        bad = (read | {"WAHover", "WitcherAccess"}) & set(LOG_OUT)
        if bad:
            raise Stop("these channels must stay in the log: " + ", ".join(sorted(bad)))
        self.purity()
        chan = {("nam", "'%s'" % c) for c in LOG_OUT} | {("id", c) for c in LOG_OUT} | {("str", '"%s"' % c) for c in LOG_OUT}
        # functions that only write one of these lines
        wrappers = {}
        for p in self.items():
            if p.kind == "function" and p.ann != "wrapMethod" and len(self.funcs[p.name]) == 1 and p.body():
                a, b = p.body()
                real = [x for x in p.toks[a + 1:b] if x[0] != "ws"]
                if real[:2] == [("id", "LogChannel"), ("op", "(")] and real[2] in chan:
                    e = match(real, 1)
                    if real[e + 1:] == [("op", ";")] and not self.args_pure(real[2:e]):
                        wrappers[p.name] = real[2][1].strip("'\"")
        out, kept_bad, kept_word = (collections.Counter() for _ in range(3))
        for p in list(self.items()):
            if p.name not in wrappers:
                self.logs_in(p, chan, wrappers, out, kept_bad, kept_word)
        self.say("log lines taken out: %d (%s)" % (sum(out.values()), ", ".join("%s %d" % x for x in out.most_common())))
        self.say("  kept, they say something went wrong: %d" % sum(kept_word.values()))
        self.say("  kept, making their words might do something: %d (%s)" %
                 (sum(kept_bad.values()), ", ".join("%s %d" % x for x in kept_bad.most_common(12))))

    def logs_in(self, p, chan, wrappers, out, kept_bad, kept_word):
        i, toks, new = 0, p.toks, []
        while i < len(toks):
            t = toks[i][1]
            j = after_ws(toks, i + 1)
            if toks[i][0] == "id" and (t == "LogChannel" or t in wrappers) and j < len(toks) and toks[j] == ("op", "("):
                e = match(toks, j)
                args = toks[j + 1:e]
                first = toks[after_ws(toks, j + 1)]
                end = after_ws(toks, e + 1)
                if (t in wrappers or first in chan) and toks[end] == ("op", ";"):
                    back, prev = statement_start(new, t != "LogChannel")
                    why = self.args_pure(args)
                    if not prev or prev[1] not in (";", "{", "}", ")", "else", ":", "do"):
                        why = why or "not a statement of its own"
                    name = wrappers.get(t) or first[1].strip("'\"")
                    if early_line(name, args):
                        kept_word[name] += 1
                    elif why:
                        kept_bad[why] += 1
                    elif any(x[0] == "str" and LOG_KEEP.search(x[1]) for x in args):
                        kept_word[name] += 1
                    else:
                        cut = new[back:] + toks[i:end + 1]
                        del new[back:]
                        if prev[1] in (")", "else", "do"):  # an if with no brackets
                            new += [("op", "{"), ("op", "}")]
                        new.append(("ws", blank(cut) or " "))
                        out[name] += 1
                        i = end + 1
                        continue
            new.append(toks[i])
            i += 1
        p.toks = new

    # --- what nothing reaches any more -------------------------------------------

    def dead(self, others):
        # taking a timer off doesn't start it: what only that names is emptied
        cand, roots, offs = collections.defaultdict(list), set(others), set()
        for p in self.items():
            if p.kind == "function" and p.name.startswith("WA_") and p.ann in ("", "addMethod") \
                    and not p.mods & {"quest", "storyscene", "reward", "import", "cleanup", "entry"}:
                cand[p.name].append(p)
            else:
                roots |= live_words(p.toks, offs)
        reach, todo = set(), [n for n in cand if n in roots]
        while todo:
            n = todo.pop()
            if n not in reach:
                reach.add(n)
                for p in cand[n]:
                    todo += [w for w in live_words(p.toks, offs) if w in cand]
        only_off = [p for n in cand if n not in reach and n in offs for p in cand[n]]
        for p in only_off:
            if "timer" not in p.mods:
                raise Stop("only RemoveTimer names %s, and it isn't a timer" % p.name)
            a, b = p.body()
            p.toks = p.toks[:a + 1] + [("ws", blank(p.toks[a:b]) or " ")] + p.toks[b:]
            reach.add(p.name)
        gone = [p for n in cand if n not in reach for p in cand[n]]
        self.take_out(gone)
        self.gone = sorted("%s: %s" % (p.file, p.name) for p in gone)
        if only_off:
            self.say("timers nothing starts any more, made empty: " + ", ".join(sorted(p.name for p in only_off)))
        by = collections.Counter(p.file for p in gone)
        self.say("functions nothing reaches any more, taken out: %d of %d (%s)" %
                 (len(gone), sum(map(len, cand.values())), ", ".join("%s %d" % (f[14:-3], n) for f, n in by.most_common())))

    # --- last looks -----------------------------------------------------------------

    def gates(self):
        bad = ["the overnight tour's %s is still there" % f for f in self.files if NIGHT_FILES.match(f)]
        for p in self.items():
            real = solid(p)
            bad += ["%s (%s) still makes a %s" % (p.name, p.file, real[i][1]) for i in range(1, len(real))
                    if real[i - 1] == ("id", "new") and real[i][1] in BARE_CLASSES]
        left = collections.Counter()
        for p in self.items():
            for e in early_in(p):
                left[e] += 1
                if solid(p) != self.early.get((p.file, p.name)):
                    bad.append("%s (%s), which writes the early log line, isn't as it was" % (p.name, p.file))
                elif p.ann != "wrapMethod":
                    bad.append("%s (%s), which writes the early log line, isn't run by the game itself" % (p.name, p.file))
                else:
                    self.say("the early log line [%s] %s... is in the release copy, in %s (%s), word for word as before"
                             % (e[0], e[1], p.name, p.file))
        for e in EARLY:
            if not left[e]:
                bad.append("the mod's early log line is gone: [%s] %s. The helper would say that the mod did not load" % e)
        for p in self.items():
            for w in sorted(p.words() & ROWS_GONE):
                bad.append("%s (%s) still names %s" % (p.name, p.file, w))
            for k, t in p.toks:
                bad += ["%s (%s) still says %s" % (p.name, p.file, t[:80]) for w in WORDS_GONE if k == "str" and w in t]
            for i, (k, t) in enumerate(p.toks):
                if k in ("str", "nam"):
                    for w in sorted(set(re.findall(r"[A-Za-z_]\w*", t)) & self.commands):
                        if (p.name, w) in COMMAND_WORDS_OK:
                            continue
                        if any("Log" in c for c in calls_around(p.toks, i)):
                            continue  # only in the log
                        bad.append("%s (%s) names the console command %s: %s" % (p.name, p.file, w, t[:110]))
                    if "claude" in t.lower() and CREDIT not in t:
                        bad.append("%s (%s) names Claude: %s" % (p.name, p.file, t[:110]))
        return bad

    def write(self, folder):
        os.makedirs(folder)
        for f, parts in self.files.items():
            text = "".join(p if isinstance(p, str) else p.text() for p in parts)
            text = "\n".join(l.rstrip() for l in text.rstrip().split("\n")) + "\n"
            with open(os.path.join(folder, f), "wb") as h:
                h.write(text.replace("\n", "\r\n").encode("latin-1"))


def live_words(toks, offs):
    """words_of, without the names in RemoveTimer( ... ), which go in offs"""
    real = [x for x in toks if x[0] != "ws"]
    use = []
    for i, x in enumerate(real):
        if x[0] == "nam" and i >= 2 and real[i - 1] == ("op", "(") and real[i - 2] == ("id", "RemoveTimer"):
            offs.add(x[1].strip("'"))
        else:
            use.append(x)
    return words_of(use)


def calls_around(toks, i):
    """the functions whose brackets token i is in"""
    found, depth = [], 0
    for j in range(i - 1, -1, -1):
        t = toks[j][1] if toks[j][0] == "op" else ""
        if t in (";", "{", "}"):
            break
        if t == ")":
            depth += 1
        elif t == "(":
            if depth:
                depth -= 1
            else:
                k = j - 1
                while k >= 0 and toks[k][0] == "ws":
                    k -= 1
                if toks[k][0] == "id":
                    found.append(toks[k][1])
    return found


def members(p, funcs):
    """the functions inside a class"""
    a, b = p.body()
    i = a + 1
    while i < b:
        if p.toks[i] in (("id", "function"), ("id", "event")):
            j = i + 1
            while p.toks[j] not in (("op", "{"), ("op", ";")):
                j += 1
            if p.toks[j][1] == "{":
                e = match(p.toks, j)
                it = Item(p.file, [("id", "function")] + p.toks[i + 1:e + 1])
                if p.toks[i][1] == "event":
                    it.mods.add("entry")
                funcs[it.name].append(it)
                i = e
        i += 1


def left_side(body, i):
    """what a = sets: the tokens before it, back to the statement's start"""
    j, depth = i - 1, 0
    while j >= 0:
        k, t = body[j]
        if k == "op" and t in ("]", ")"):
            if depth == 0 and t == ")":
                break  # if ( x ) y = 1
            depth += 1
        elif k == "op" and t in ("[", "("):
            if depth == 0:
                break
            depth -= 1
        elif depth == 0 and (k == "op" and t in (";", "{", "}", ":") or k == "id" and t in ("else", "do")):
            break
        j -= 1
    return body[j + 1:i]


def statement_start(new, receiver):
    """where a call's statement starts (its receiver with it), and what is before"""
    back = len(new)
    while True:
        b = back - 1
        while b >= 0 and new[b][0] == "ws":
            b -= 1
        if b < 0:
            return back, None
        if receiver and new[b] == ("op", "."):
            b -= 1
            while b >= 0 and new[b][0] == "ws":
                b -= 1
            if new[b][0] != "id":
                return back, ("op", "?")
            back = b
            continue
        return back, new[b]


def early_line(chan, args):
    """is this LogChannel line one of EARLY?"""
    first = next((t for k, t in args if k == "str"), "")
    return any(chan == c and first.startswith('"' + w) for c, w in EARLY)


def early_in(p):
    """the EARLY lines an item writes"""
    out = []
    for i, x in enumerate(p.toks):
        j = after_ws(p.toks, i + 1)
        if x == ("id", "LogChannel") and j < len(p.toks) and p.toks[j] == ("op", "("):
            args = p.toks[j + 1:match(p.toks, j)]
            chan = [t for k, t in args if k != "ws"][0].strip("'\"")
            if early_line(chan, args):
                out += [e for e in EARLY if e[0] == chan]
    return out


def solid(p):
    return [x for x in p.toks if x[0] != "ws"]


def helper_channels():
    """the log channels the helper looks for, from its source"""
    found = set()
    folder = os.path.join(REPO, "helper")
    for f in os.listdir(folder):
        if f.endswith(".go") and not f.endswith("_test.go") and f != "selftest.go":
            with open(os.path.join(folder, f), encoding="utf-8") as h:
                found.update(re.findall(r'"\[(WA\w+|WitcherAccess)\]', h.read()))
    return found


def make(src, dst, say=print):
    """write the release copy; returns the problems found in it"""
    s = Scripts(src)
    s.unmute()
    s.bare_classes()
    s.drop_files()
    s.drop_exec()
    s.empty_tests()
    s.words_out()
    s.code_out()
    s.logs()
    others = set()
    for p in ("witcheraccess.xml", "wa-keys.txt"):
        with open(os.path.join(REPO, "mod", "config", p), encoding="utf-8", errors="replace") as h:
            others.update(re.findall(r"[A-Za-z_]\w*", h.read()))
    s.dead(others - ROWS_GONE)
    s.write(dst)
    for l in s.report:
        say(l)
    say("release scripts: %d files" % len(s.files))
    done = Scripts(dst)  # the last looks are at the finished copy, read again
    done.early, done.commands = s.early, s.commands
    bad = done.gates()
    for l in done.report:
        say(l)
    return bad


def release_keys(text):
    """wa-keys.txt without the lines that only start a test, and without the
    builders' notes; returns the text and how many test lines went"""
    lines = text.replace("\r\n", "\n").split("\n")
    keep = [l for l in lines if not any(x in l for x in KEY_LINES_OUT)]
    gone = len(lines) - len(keep)
    keep = ["; Witcher Access key list, for the installer."] + [l for l in keep if not l.lstrip().startswith(";")]
    return "\n".join(keep), gone


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    if os.path.exists(sys.argv[2]):
        sys.exit("The new folder is there already: " + sys.argv[2])
    try:
        problems = make(sys.argv[1], sys.argv[2])
    except Stop as e:
        sys.exit("STOPPED: %s" % e)
    for b in problems:
        print("PROBLEM: " + b)
    sys.exit(1 if problems else 0)
