"""The Windows version of the two programs (right-click, Properties, Details;
the installer reads it too), as a .syso file that Go links in by itself.
Nothing to download: this writes the resource and its COFF wrapper.

Run after changing the version below; "const version" in helper/main.go and
installer/main.go must say the same (make_release.py checks that).

Usage: python tools/release/make_version_syso.py
"""
import os
import struct

VERSION = "1.0"
REPO = os.path.abspath(os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", ".."))
PROGRAMS = [
    ("helper", "WitcherAccessSpeech.exe", "Witcher Access speech helper"),
    ("installer", "Install Witcher Access.exe", "Witcher Access installer"),
]
NAME = "version_windows_amd64.syso"


def w(s):
    return (s + "\0").encode("utf-16-le")


def pad(b):
    return b + b"\0" * (-len(b) % 4)


def block(key, value=b"", text=False, kids=()):
    body = pad(b"\0" * 6 + w(key)) + value
    for k in kids:
        body = pad(body) + k
    n = len(value) // 2 if text else len(value)
    return struct.pack("<HHH", len(body), n, 1 if text else 0) + body[6:]


def numbers(v):
    n = [int(x) for x in v.split(".")]
    return (n + [0, 0, 0, 0])[:4]


def version_info(exe, what):
    a, b, c, d = numbers(VERSION)
    full = "%d.%d.%d.%d" % (a, b, c, d)
    fixed = struct.pack("<13I", 0xFEEF04BD, 0x10000, a << 16 | b, c << 16 | d, a << 16 | b, c << 16 | d,
                        0x3F, 0, 0x40004, 1, 0, 0, 0)
    words = [("CompanyName", "Witcher Access"), ("FileDescription", what), ("FileVersion", full),
             ("InternalName", os.path.splitext(exe)[0]), ("OriginalFilename", exe),
             ("ProductName", "Witcher Access"), ("ProductVersion", VERSION)]
    strings = block("StringFileInfo", text=True, kids=[
        block("080904B0", text=True, kids=[block(k, w(v), True) for k, v in words])])
    var = block("VarFileInfo", text=True, kids=[block("Translation", struct.pack("<HH", 0x0809, 1200))])
    return block("VS_VERSION_INFO", fixed, kids=[strings, var])


def syso(data):
    # type 16 (version), name 1, language 0x0809, then the data entry
    def directory(i, offset, sub):
        return struct.pack("<IIHHHHII", 0, 0, 0, 0, 0, 1, i, offset | (0x80000000 if sub else 0))
    tree = directory(16, 24, True) + directory(1, 48, True) + directory(0x0809, 72, False)
    tree += struct.pack("<IIII", 72 + 16, len(data), 0, 0)
    raw = tree + pad(data)
    at = 20 + 40
    reloc = struct.pack("<IIH", 72, 0, 3)  # the data's address, relative to the image
    sym = at + len(raw) + len(reloc)
    head = struct.pack("<HHIIIHH", 0x8664, 1, 0, sym, 1, 0, 0)
    sect = struct.pack("<8sIIIIIIHHI", b".rsrc", 0, 0, len(raw), at, at + len(raw), 0, 1, 0, 0x40000040)
    symbol = struct.pack("<8sIhHBB", b".rsrc", 0, 1, 0, 3, 0)
    return head + sect + raw + reloc + symbol + struct.pack("<I", 4)


def main():
    for folder, exe, what in PROGRAMS:
        p = os.path.join(REPO, folder, NAME)
        with open(p, "wb") as f:
            f.write(syso(version_info(exe, what)))
        print(p)


if __name__ == "__main__":
    main()
