# Deploying the report service (build 575)

The Worker `witcher-access` and its R2 bucket `witcher-access-reports` take the
speech helper's problem reports and answer its update check. Only the Release
Manager runs these commands, after Agon's yes. Build sessions never do.

**They go on Agon's existing Cloudflare account, which is on Workers Paid and
already runs another project's Workers. Nothing here touches them:** every
command names `witcher-access` or `witcher-access-reports` and nothing else.
Never run `wrangler delete`, `r2 bucket delete`, `secret` or `lifecycle set`
commands without checking the name, and check `whoami` first.

**Cost, not a cut-off.** On Workers Paid there is no shared daily limit that
stops the account's Workers, so a flood of reports would be billed rather
than switched off. The Worker's own caps keep that cost tiny: 2 a minute and
about 5 an hour from one address (an IPv6 address counts by its /64), 200
reports and 100 MB a day in all. Every refusal (411, 413, 415, 429, 503)
comes before a byte of the body is read; a full day costs at most one R2
list a minute in each copy of the Worker, and only a stored report costs a
write. Each copy keeps its own count of the day for up to a minute, so when
several copies run at once each can store a few past the cap once before it
lists again; that small overshoot (a handful of reports, a few MB) is
accepted.

All commands are run in PowerShell from `tools\cloud\witcher-access\`, with
Wrangler 4.36 or later (the `[[ratelimits]]` block needs it). `npx wrangler@4`
fetches Wrangler on first use; nothing is added to the repository.

## Steps

1. **Look at the account's workers.dev subdomain, before anything else.** In
   the dashboard, open Workers and Pages: the account's subdomain is shown
   there as `<subdomain>.workers.dev`. It becomes part of the address every
   player's helper uses, so it must contain nothing personal: no name of
   Agon's or anyone's, no email. (The account's subdomain names Agon's other
   project; on 9 December 2026 Agon chose to keep that.) If it
   does, or if the account has no subdomain yet, **stop and tell the
   Release Manager.** Never rename it: it is the one name for every Worker
   on the account, so renaming it moves the other project's Workers to new
   addresses too.

2. **Confirm the plan is Workers Paid.** In the dashboard, Workers and Pages,
   then Plans (or Manage Account, Billing, Subscriptions): it must show
   Workers Paid. If it shows Free, stop and tell the Release Manager: the
   caps and the cost note above are written for the paid plan.

3. **Check the account and fill it in.**
   ```
   npx wrangler@4 --version
   npx wrangler@4 whoami
   ```
   The version must be 4.36 or later. `whoami` must show Agon's account. Put
   that account's id (32 letters and digits) in `wrangler.toml` in place of
   `account_id = "REPLACE-ME-ACCOUNT"`. While it is the placeholder, wrangler
   refuses to deploy and `make_release.py` refuses to build a release. If
   `$env:CLOUDFLARE_ACCOUNT_ID` is set, it must be the same id.

4. **Check the names are free.** In the dashboard's Workers and Pages list
   there must be no Worker called `witcher-access`, and
   ```
   npx wrangler@4 r2 bucket list
   ```
   must not list `witcher-access-reports`. If either exists, stop and tell
   the Release Manager: deploying would replace it.

5. **Run the tests.** No dependencies to install.
   ```
   node --test
   ```
   All 19 pass.

6. **Pick the rate limiter's namespace.** `namespace_id = "57501"` in
   `wrangler.toml` must not be one another Worker on the account uses. Look
   at the other project's `wrangler.toml` for a `[[ratelimits]]` block. If
   one uses 57501, choose another whole number.

7. **Make the bucket.**
   ```
   npx wrangler@4 r2 bucket create witcher-access-reports
   ```

8. **Delete reports after 90 days.** Look at the bucket's rules first, then
   add the one rule, then look again:
   ```
   npx wrangler@4 r2 bucket lifecycle list witcher-access-reports
   npx wrangler@4 r2 bucket lifecycle add witcher-access-reports delete-reports-after-90-days reports/ --expire-days 90
   npx wrangler@4 r2 bucket lifecycle list witcher-access-reports
   ```
   The last list must show the new rule (prefix `reports/`, 90 days) and every
   rule the first list showed, such as R2's default rule that ends unfinished
   multipart uploads after 7 days. `lifecycle.cmd` runs the same three.
   Use `add` only. Don't use `lifecycle set`: it replaces every rule on the
   bucket. (`lifecycle.json` records both rules, the default multipart one
   included, for comparing with the list; it is not for `set`.)

9. **Deploy.**
   ```
   npx wrangler@4 deploy --dry-run
   npx wrangler@4 deploy
   ```
   The dry run shows the bindings `REPORTS` (R2), `REPORT_LIMITER` (rate
   limit) and the four vars, without uploading. If `deploy` asks to register
   a workers.dev subdomain, answer no and stop (see step 1).

10. **Find the address.** `deploy` prints it at the end:
    `https://witcher-access.<subdomain>.workers.dev`. To see it again, open
    the dashboard, then Workers and Pages, then witcher-access, then
    Settings, then Domains and Routes. Then check it:
    ```
    curl.exe -s https://witcher-access.<subdomain>.workers.dev/version
    curl.exe -s -o NUL -w "%{http_code}\n" https://witcher-access.<subdomain>.workers.dev/anything
    ```
    The first gives `{"version":"1.0"}` and the second `404`.

11. **Put the address in the helper.** In `helper/online.go`, set
    `const reportBaseURL = "https://witcher-access.<subdomain>.workers.dev/"`.
    Keep the slash at the end. The helper and `make_release.py` take only an
    address on workers.dev or on `reportDomain` (empty unless Agon gives a
    domain), with no `<`, `>` or `REPLACE-ME` left in it. Then build the
    helper as usual (make_release.py). Until this is done the helper sends
    nothing and checks nothing, and says so. One real report from the built
    helper (Enter at the send question) should be answered "Report sent.
    Your reference is …".

12. **Reading reports.** In the dashboard, make an API token with the single
    permission **Account, Workers R2 Storage, Read** for Agon's account. Then:
    ```
    $env:CLOUDFLARE_API_TOKEN = "<the token>"
    $env:CLOUDFLARE_ACCOUNT_ID = "<the account id>"
    python tools\cloud\fetch_reports.py --list
    python tools\cloud\fetch_reports.py
    ```
    Reports go to `Witcher3-Access-research\reports-online\<date>\` next to the
    main checkout (`C:\Mods\Witcher3-Access-research`), never into a
    repository: an `--out` inside any git work tree is refused. A player's
    reference code is in the file name.

## Later

- **A new release:** from build 598 the helper no longer reads `/version`: it
  asks GitHub's releases (see `tools/release/RELEASING.md`). `/version` and
  `LATEST_VERSION` can stay for older helpers; the Worker is for reports.
- **Stop taking reports at once:** set `MAX_REPORTS_PER_DAY = "0"` (or
  `MAX_BYTES_PER_DAY = "0"`), then deploy. The helper then says "Could not
  send: the report service is full or down for now", and the report stays on
  the player's PC.
- **Limits:** at most 2 a minute from one address in each location (the
  binding), about 5 an hour from one address (best effort, see
  `src/index.js`), `MAX_REPORTS_PER_DAY` (200) and `MAX_BYTES_PER_DAY`
  (100 MB) in all. An IPv6 address counts by its /64. A report must give its
  size (the helper always does). The day's totals are checked before a
  report is read, from a count at most a minute old. Kept 90 days, 100 MB a
  day stays under about 9 GB, inside R2's free 10 GB. Every report is 4 MB
  at most; real reports are far smaller (one game's log, zipped).
- **Watch the bill:** now and then, look at the account's Workers and R2
  usage in the dashboard. The caps above keep this Worker's share to a
  small fraction of the plan's included requests.
- **Logs:** `[observability] enabled = false`. Leave Workers Logs and Logpush
  off for this Worker, and don't run `wrangler tail` on it while players send
  reports.
