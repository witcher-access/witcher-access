// node --test (Node 20 or later): the Worker with an in-memory R2 bucket and
// rate limiter. Nothing here reaches Cloudflare.
import { test, beforeEach } from "node:test";
import assert from "node:assert/strict";
import worker, { handle, limitKey, looksLikeZip, makeRef, readCapped, MAX_BYTES, _resetForTests } from "../src/index.js";

class FakeBucket {
  constructor() {
    this.objects = new Map();
    this.fail = false;
    this.listFail = false;
    this.lists = 0;
  }
  async put(key, value, opts) {
    if (this.fail) throw new Error("R2 down");
    this.objects.set(key, { value: new Uint8Array(value), opts });
  }
  async list({ prefix = "", limit = 1000, cursor } = {}) {
    this.lists++;
    if (this.listFail) throw new Error("R2 list down");
    const keys = [...this.objects.keys()].filter((k) => k.startsWith(prefix)).sort();
    const start = cursor ? Number(cursor) : 0;
    const page = keys.slice(start, start + limit);
    const truncated = start + limit < keys.length;
    return { objects: page.map((key) => ({ key, size: this.objects.get(key).value?.length ?? 0 })), truncated, cursor: truncated ? String(start + limit) : undefined };
  }
}

class FakeLimiter {
  constructor(n) {
    this.n = n;
    this.seen = new Map();
    this.keys = [];
  }
  async limit({ key }) {
    this.keys.push(key);
    const c = (this.seen.get(key) || 0) + 1;
    this.seen.set(key, c);
    return { success: c <= this.n };
  }
}

const NOW = new Date("2026-12-09T15:30:45Z");

function env(over = {}) {
  return {
    REPORTS: new FakeBucket(),
    REPORT_LIMITER: new FakeLimiter(100),
    LATEST_VERSION: "1.0",
    MAX_REPORTS_PER_DAY: "200",
    MAX_BYTES_PER_DAY: "100000000",
    HOURLY_LIMIT_PER_IP: "5",
    ...over,
  };
}

// zip: the smallest thing that passes the check (a local header, an end record)
function zip(size = 200) {
  const b = new Uint8Array(Math.max(size, 60));
  b.set([0x50, 0x4b, 0x03, 0x04], 0);
  b.set([0x50, 0x4b, 0x05, 0x06], b.length - 22);
  return b;
}

function post(body, { type = "application/zip", ip = "203.0.113.9", length = true } = {}) {
  const headers = { "Content-Type": type, "CF-Connecting-IP": ip, "User-Agent": "WitcherAccessSpeech/1.0" };
  if (length && body) headers["Content-Length"] = String(body.byteLength ?? body.length);
  return new Request("https://witcher-access.example.workers.dev/report", { method: "POST", headers, body, duplex: "half" });
}

beforeEach(() => _resetForTests());

test("GET /version gives the version from wrangler.toml", async () => {
  const r = await handle(new Request("https://x.dev/version"), env(), NOW);
  assert.equal(r.status, 200);
  assert.deepEqual(await r.json(), { version: "1.0" });
  const r2 = await handle(new Request("https://x.dev/version"), env({ LATEST_VERSION: "1.2.3" }), NOW);
  assert.deepEqual(await r2.json(), { version: "1.2.3" });
});

test("everything else is 404, wrong methods 405", async () => {
  for (const p of ["/", "/reports", "/version/", "/report/x", "/favicon.ico"]) {
    const r = await handle(new Request("https://x.dev" + p), env(), NOW);
    assert.equal(r.status, 404, p);
  }
  assert.equal((await handle(new Request("https://x.dev/report"), env(), NOW)).status, 405);
  assert.equal((await handle(new Request("https://x.dev/version", { method: "POST", body: "x" }), env(), NOW)).status, 405);
});

test("a report is stored and its reference sent back", async () => {
  const e = env();
  const r = await handle(post(zip(5000)), e, NOW);
  assert.equal(r.status, 201);
  const { ref } = await r.json();
  assert.match(ref, /^[2-9BCDFGHJKMNPQRSTVWXYZ]{6}$/);
  assert.equal(e.REPORTS.objects.size, 1);
  const [[key, obj]] = [...e.REPORTS.objects];
  assert.match(key, new RegExp(`^reports/2026-12-09/153045-${ref}-[0-9a-f]{16}\\.zip$`));
  assert.equal(obj.value.length, 5000);
  assert.equal(obj.opts.httpMetadata.contentType, "application/zip");
  // nothing about the sender is stored
  const stored = JSON.stringify({ key, meta: obj.opts });
  assert.ok(!stored.includes("203.0.113.9"), stored);
  assert.deepEqual(Object.keys(obj.opts.customMetadata).sort(), ["helper", "received", "ref"]);
});

test("the default export answers too", async () => {
  const r = await worker.fetch(new Request("https://x.dev/version"), env());
  assert.equal(r.status, 200);
});

test("only application/zip", async () => {
  for (const type of ["application/octet-stream", "text/plain", ""]) {
    const r = await handle(post(zip(), { type }), env(), NOW);
    assert.equal(r.status, 415, type);
  }
  const ok = await handle(post(zip(), { type: "Application/Zip; charset=binary" }), env(), NOW);
  assert.equal(ok.status, 201);
});

test("not a zip is refused", async () => {
  const notZip = new TextEncoder().encode("hello, this is not a zip file at all, but long enough".repeat(3));
  assert.equal((await handle(post(notZip), env(), NOW)).status, 400);
  const noEnd = zip(500);
  noEnd.fill(0, 400); // the end record is gone
  assert.equal((await handle(post(noEnd), env(), NOW)).status, 400);
  assert.equal(looksLikeZip(new Uint8Array([0x50, 0x4b, 3, 4])), false);
});

test("over 4 MB is refused, by the header and by the stream", async () => {
  const e = env();
  const big = zip(MAX_BYTES + 1);
  assert.equal((await handle(post(big), e, NOW)).status, 413);
  assert.equal((await handle(post(big, { length: false }), e, NOW)).status, 411);
  // a lying Content-Length: the stream's cap still holds
  const req = new Request("https://x.dev/report", {
    method: "POST",
    headers: { "Content-Type": "application/zip", "Content-Length": "100" },
    body: big,
    duplex: "half",
  });
  assert.equal((await handle(req, e, NOW)).status, 413);
  assert.equal(e.REPORTS.objects.size, 0);
  // exactly 4 MB is fine
  assert.equal((await handle(post(zip(MAX_BYTES)), e, NOW)).status, 201);
});

test("readCapped stops reading past the cap", async () => {
  let pulled = 0;
  const stream = new ReadableStream({
    pull(c) {
      pulled++;
      c.enqueue(new Uint8Array(1024));
      if (pulled > 100) c.close();
    },
  });
  assert.equal(await readCapped(stream, 4096), null);
  assert.ok(pulled < 10, `pulled ${pulled}`);
});

test("the rate limiting binding says no: 429", async () => {
  const e = env({ REPORT_LIMITER: new FakeLimiter(2) });
  assert.equal((await handle(post(zip()), e, NOW)).status, 201);
  assert.equal((await handle(post(zip()), e, NOW)).status, 201);
  assert.equal((await handle(post(zip()), e, NOW)).status, 429);
  // its key is a hash, not the address
  assert.ok(e.REPORT_LIMITER.keys.every((k) => /^[0-9a-f]{24}$/.test(k)));
  // another address is fine
  assert.equal((await handle(post(zip(), { ip: "198.51.100.7" }), e, NOW)).status, 201);
});

test("at most 5 an hour from one address (best effort)", async () => {
  const e = env();
  for (let i = 0; i < 5; i++) {
    assert.equal((await handle(post(zip()), e, new Date(NOW.getTime() + i * 1000))).status, 201);
  }
  assert.equal((await handle(post(zip()), e, NOW)).status, 429);
  assert.equal((await handle(post(zip(), { ip: "198.51.100.7" }), e, NOW)).status, 201);
  // an hour on, again
  const later = new Date(NOW.getTime() + 61 * 60 * 1000);
  assert.equal((await handle(post(zip()), e, later)).status, 201);
});

test("the daily cap: 503 once it is reached; 0 stops all", async () => {
  const e = env({ MAX_REPORTS_PER_DAY: "3", HOURLY_LIMIT_PER_IP: "100" });
  for (let i = 0; i < 3; i++) assert.equal((await handle(post(zip()), e, NOW)).status, 201);
  assert.equal((await handle(post(zip()), e, NOW)).status, 503);
  // the next day counts again
  assert.equal((await handle(post(zip()), e, new Date("2026-12-10T00:00:01Z"))).status, 201);
  assert.equal((await handle(post(zip()), env({ MAX_REPORTS_PER_DAY: "0" }), NOW)).status, 503);
  // counting goes past one page of the list
  const e2 = env({ MAX_REPORTS_PER_DAY: "1500", HOURLY_LIMIT_PER_IP: "100000" });
  for (let i = 0; i < 1500; i++) e2.REPORTS.objects.set(`reports/2026-12-09/x${i}.zip`, {});
  assert.equal((await handle(post(zip()), e2, NOW)).status, 503);
});

test("R2 failing: 503, nothing counted against the sender", async () => {
  const e = env();
  e.REPORTS.fail = true;
  assert.equal((await handle(post(zip()), e, NOW)).status, 503);
});

test("reference codes use only the letters meant, and differ", () => {
  const seen = new Set();
  for (let i = 0; i < 2000; i++) {
    const r = makeRef();
    assert.match(r, /^[2-9BCDFGHJKMNPQRSTVWXYZ]{6}$/);
    seen.add(r);
  }
  assert.ok(seen.size > 1990);
});

test("IPv6: the limits count by the /64", async () => {
  assert.equal(limitKey("2001:db8:1:2:aaaa::1"), "2001:db8:1:2::/64");
  assert.equal(limitKey("2001:0db8:0001:0002:ffff:ffff:ffff:ffff"), "2001:db8:1:2::/64");
  assert.equal(limitKey("2001:db8::1"), "2001:db8:0:0::/64");
  assert.equal(limitKey("::1"), "0:0:0:0::/64");
  assert.equal(limitKey("::ffff:203.0.113.9"), "203.0.113.9");
  assert.equal(limitKey("203.0.113.9"), "203.0.113.9");
  // five from one /64 on different addresses, then no more
  const e = env();
  for (let i = 1; i <= 5; i++) {
    assert.equal((await handle(post(zip(), { ip: `2001:db8:1:2::${i}` }), e, NOW)).status, 201);
  }
  assert.equal((await handle(post(zip(), { ip: "2001:db8:1:2:9999::9" }), e, NOW)).status, 429);
  assert.equal((await handle(post(zip(), { ip: "2001:db8:1:3::1" }), e, NOW)).status, 201);
});

test("the daily bytes cap: 503, by the header before reading and by the body", async () => {
  const e = env({ MAX_BYTES_PER_DAY: "1000", HOURLY_LIMIT_PER_IP: "100" });
  assert.equal((await handle(post(zip(600)), e, NOW)).status, 201);
  // 600 + 600 > 1000: refused from the header alone
  assert.equal((await handle(post(zip(600)), e, NOW)).status, 503);
  // with no length given: refused, the size must be known first
  assert.equal((await handle(post(zip(600), { length: false }), e, NOW)).status, 411);
  assert.equal((await handle(post(zip(300)), e, NOW)).status, 201);
  assert.equal((await handle(post(zip()), env({ MAX_BYTES_PER_DAY: "0" }), NOW)).status, 503);
});

test("the daily cap is checked before the body is read, from a list at most once a minute", async () => {
  const e = env({ MAX_REPORTS_PER_DAY: "1", HOURLY_LIMIT_PER_IP: "100" });
  assert.equal((await handle(post(zip()), e, NOW)).status, 201);
  let read = false;
  const body = new ReadableStream({
    pull(c) {
      read = true;
      c.enqueue(zip());
      c.close();
    },
  }, { highWaterMark: 0 }); // no read until someone asks
  const r = new Request("https://x.workers.dev/report", {
    method: "POST",
    headers: { "Content-Type": "application/zip", "Content-Length": "200", "CF-Connecting-IP": "198.51.100.1" },
    body,
    duplex: "half",
  });
  assert.equal((await handle(r, e, NOW)).status, 503);
  assert.equal(read, false, "the body was read before the cap was checked");
  // one list for both (the second used the minute's count)
  assert.equal(e.REPORTS.lists, 1);
  // a minute on, it looks again
  _resetForTests();
  const e2 = env({ HOURLY_LIMIT_PER_IP: "100" });
  await handle(post(zip()), e2, NOW);
  await handle(post(zip()), e2, new Date(NOW.getTime() + 30 * 1000));
  assert.equal(e2.REPORTS.lists, 1);
  await handle(post(zip()), e2, new Date(NOW.getTime() + 61 * 1000));
  assert.equal(e2.REPORTS.lists, 2);
});

test("R2's list failing: 503, not 500", async () => {
  const e = env();
  e.REPORTS.listFail = true;
  const r = await worker.fetch(post(zip()), e);
  assert.equal(r.status, 503);
  assert.equal(e.REPORTS.objects.size, 0);
});

test("no size given: 411 before the body is read, and before any R2 call", async () => {
  const e = env();
  let read = false;
  const body = new ReadableStream({
    pull(c) {
      read = true;
      c.enqueue(zip());
      c.close();
    },
  }, { highWaterMark: 0 });
  const r = new Request("https://x.workers.dev/report", {
    method: "POST",
    headers: { "Content-Type": "application/zip" },
    body,
    duplex: "half",
  });
  assert.equal((await handle(r, e, NOW)).status, 411);
  assert.equal(read, false);
  assert.equal(e.REPORTS.lists, 0);
  for (const bad of ["0", "-5", "1.5", "abc"]) {
    const q = new Request("https://x.workers.dev/report", {
      method: "POST",
      headers: { "Content-Type": "application/zip", "Content-Length": bad },
    });
    assert.equal((await handle(q, e, NOW)).status, 411, bad);
  }
});

test("rate-limited and full days cost no R2 call once the minute's count is held", async () => {
  const e = env({ MAX_REPORTS_PER_DAY: "1", HOURLY_LIMIT_PER_IP: "100" });
  assert.equal((await handle(post(zip()), e, NOW)).status, 201);
  for (let i = 0; i < 20; i++) {
    assert.equal((await handle(post(zip(), { ip: `198.51.100.${i}` }), e, NOW)).status, 503);
  }
  assert.equal(e.REPORTS.lists, 1);
  assert.equal(e.REPORTS.objects.size, 1);
});
