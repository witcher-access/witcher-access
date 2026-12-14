"""Fetch new Witcher Access reports from the R2 bucket (build 575).

Lists the bucket through Cloudflare's REST API (wrangler has no command that
lists R2 objects), then downloads each report not yet fetched with
`npx wrangler@4 r2 object get ... --remote`. Read only: it never deletes or
changes anything in the account. The bucket's lifecycle rule deletes reports
after 90 days.

Needs two environment variables (see DEPLOY.md, step 12):
  CLOUDFLARE_API_TOKEN   a token with "Workers R2 Storage: Read" only
  CLOUDFLARE_ACCOUNT_ID  the account's id
wrangler uses the same two for the downloads.

Usage:
  python tools/cloud/fetch_reports.py              list and download new reports
  python tools/cloud/fetch_reports.py --list       list only
  python tools/cloud/fetch_reports.py --since 2026-12-20
  python tools/cloud/fetch_reports.py --out D:\\somewhere

Reports go to Witcher3-Access-research\\reports-online\\<date>\\ next to the
main checkout (found with `git rev-parse --git-common-dir`, so a worktree
gives the same place), or C:\\Mods\\Witcher3-Access-research if git can't
say. Never into a repository (they hold players' logs): an --out inside any
git work tree is refused. A report already in that folder is not fetched again.
"""

import argparse
import datetime
import json
import os
import re
import shutil
import subprocess
import sys
import urllib.parse
import urllib.request
from pathlib import Path

BUCKET = "witcher-access-reports"
PREFIX = "reports/"
HERE = Path(__file__).resolve().parent
FIXED_RESEARCH = Path(r"C:\Mods\Witcher3-Access-research")
API = "https://api.cloudflare.com/client/v4/accounts/{account}/r2/buckets/{bucket}/objects"


def research_folder():
    """The research folder next to the main checkout, never next to a worktree."""
    try:
        r = subprocess.run(["git", "-C", str(HERE), "rev-parse", "--git-common-dir"],
                           capture_output=True, text=True, timeout=20)
        common = r.stdout.strip()
        if r.returncode == 0 and common:
            common = Path(common)
            if not common.is_absolute():
                common = HERE / common
            # <main checkout>/.git -> <main checkout>/../Witcher3-Access-research
            return common.resolve().parent.parent / "Witcher3-Access-research"
    except (OSError, subprocess.SubprocessError):
        pass
    return FIXED_RESEARCH


def in_work_tree(folder):
    """The git work tree the folder is in (it or a parent holds .git), else None."""
    p = Path(folder).resolve()
    for d in (p, *p.parents):
        if (d / ".git").exists():
            return d
    return None


def env(name):
    v = os.environ.get(name, "").strip()
    if not v:
        sys.exit(f"{name} isn't set. See tools/cloud/DEPLOY.md, step 12.")
    return v


def list_reports(token, account):
    """Every report's key, size and time, oldest first."""
    out, cursor = [], None
    while True:
        q = {"prefix": PREFIX, "per_page": "1000"}
        if cursor:
            q["cursor"] = cursor
        url = API.format(account=account, bucket=BUCKET) + "?" + urllib.parse.urlencode(q)
        req = urllib.request.Request(url, headers={"Authorization": "Bearer " + token})
        with urllib.request.urlopen(req, timeout=30) as r:
            ans = json.load(r)
        if not ans.get("success"):
            sys.exit("Cloudflare said no: " + json.dumps(ans.get("errors")))
        for o in ans.get("result") or []:
            out.append({"key": o["key"], "size": o.get("size", 0), "when": o.get("last_modified", "")})
        info = ans.get("result_info") or {}
        cursor = info.get("cursor")
        if not info.get("is_truncated") or not cursor:
            break
    return sorted(out, key=lambda o: o["key"])


# the Worker's key: reports/<YYYY-MM-DD>/<HHMMSS>-<reference>-<16 hex>.zip
KEY_DAY = re.compile(r"[0-9]{4}-[0-9]{2}-[0-9]{2}")
KEY_NAME = re.compile(r"[0-9A-Za-z][0-9A-Za-z-]{0,79}\.zip")


def local_path(out_dir, key):
    # reports/2026-12-09/153045-K7M4Q2-ab12cd34ef56ab78.zip -> <out>/2026-12-09/153045-K7M4Q2-....zip
    # Anything else (another folder, a name the Worker doesn't make, a path
    # that would land outside --out) is skipped.
    parts = key.split("/")
    if len(parts) != 3 or parts[0] != "reports" or not KEY_NAME.fullmatch(parts[2]):
        return None
    if not KEY_DAY.fullmatch(parts[1]):
        return None
    try:
        datetime.date.fromisoformat(parts[1])
    except ValueError:
        return None
    root = Path(out_dir).resolve()
    dest = (root / parts[1] / parts[2]).resolve()
    if dest.parent.parent != root:
        return None
    return dest


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--list", action="store_true", help="list only, download nothing")
    ap.add_argument("--since", help="only reports from this date on (YYYY-MM-DD)")
    ap.add_argument("--out", type=Path, default=None,
                    help="where reports go (default: Witcher3-Access-research/reports-online next to the main checkout)")
    a = ap.parse_args()
    if a.out is None:
        a.out = research_folder() / "reports-online"
    tree = in_work_tree(a.out)
    if tree:
        sys.exit(f"{a.out} is inside the git work tree {tree}. Reports hold players' logs "
                 "and must never go into a repository: choose a folder outside it.")

    token, account = env("CLOUDFLARE_API_TOKEN"), env("CLOUDFLARE_ACCOUNT_ID")
    reports = list_reports(token, account)
    if a.since:
        reports = [o for o in reports if o["key"][len(PREFIX):len(PREFIX) + 10] >= a.since]
    new = [o for o in reports if (p := local_path(a.out, o["key"])) and not p.exists()]
    print(f"{len(reports)} report(s) in the bucket, {len(new)} not yet fetched.")
    for o in reports:
        mark = "new" if o in new else "   "
        print(f"  {mark} {o['key']}  {o['size']:>9,} bytes  {o['when']}")
    if a.list or not new:
        return

    npx = shutil.which("npx")
    if not npx:
        sys.exit("npx isn't on the PATH: install Node.js to download.")
    failed = 0
    for o in new:
        dest = local_path(a.out, o["key"])
        dest.parent.mkdir(parents=True, exist_ok=True)
        tmp = dest.with_suffix(".part")
        r = subprocess.run([npx, "wrangler@4", "r2", "object", "get", f"{BUCKET}/{o['key']}",
                            "--file", str(tmp), "--remote"], capture_output=True, text=True,
                           encoding="utf-8", errors="replace")
        if r.returncode != 0 or not tmp.exists():
            failed += 1
            print(f"  FAILED {o['key']}: {(r.stderr or r.stdout).strip()[-300:]}")
            tmp.unlink(missing_ok=True)
            continue
        tmp.replace(dest)
        print(f"  got {dest}")
    print(f"Done: {len(new) - failed} fetched, {failed} failed. In {a.out}")
    sys.exit(1 if failed else 0)


if __name__ == "__main__":
    main()
