// Witcher Access: the report service (build 575).
//
// A plain module Worker with no dependencies. Two addresses, nothing else:
//   POST /report   a problem report from the speech helper: a zip of at most
//                  4 MB. Stored in R2 under a random name with the date and
//                  a short reference code, which is sent back as JSON.
//   GET  /version  the newest release, {"version":"1.0"}, from LATEST_VERSION
//                  in wrangler.toml.
// Everything else is 404.
//
// Privacy: the body is never logged (there is no console output at all, and
// observability is off in wrangler.toml). No IP address, and nothing else
// about the sender, is stored with a report. The rate limits look at a
// hash of the IP address (of an IPv6 address's /64, the part one home or
// phone has), held in memory only.

export const MAX_BYTES = 4 * 1024 * 1024;
const REF_LETTERS = "23456789BCDFGHJKMNPQRSTVWXYZ"; // no 0/O, 1/I/L, no vowels (no words)
const HOUR_MS = 60 * 60 * 1000;

// Best effort only: each Cloudflare location runs its own copies of the
// Worker, and a copy can be restarted at any time, so this counts the
// reports one copy has seen from one address in the last hour. The global
// daily cap (MAX_REPORTS_PER_DAY) is the hard limit.
const recent = new Map(); // hashed address -> times (ms) of its reports

// The day's count and bytes, looked up at most once a minute (each copy of
// the Worker counts its own reports on top in between). Held by the module,
// not by the bucket binding, so a refusal while the day is full costs no R2
// call even if the binding object is a new one on each request.
let dayCache = null; // { day, n, bytes, at }
const DAY_CACHE_MS = 60 * 1000;

export function _resetForTests() {
  recent.clear();
  dayCache = null;
}

export default {
  async fetch(request, env) {
    try {
      return await handle(request, env, new Date());
    } catch {
      return json({ error: "server" }, 500);
    }
  },
};

export async function handle(request, env, now) {
  const url = new URL(request.url);
  if (url.pathname === "/version") {
    if (request.method !== "GET" && request.method !== "HEAD") {
      return json({ error: "method" }, 405, { Allow: "GET" });
    }
    return json({ version: String(env.LATEST_VERSION || "1.0") }, 200, {
      "Cache-Control": "public, max-age=300",
    });
  }
  if (url.pathname === "/report") {
    if (request.method !== "POST") {
      return json({ error: "method" }, 405, { Allow: "POST" });
    }
    return report(request, env, now);
  }
  return new Response("Not found\n", { status: 404, headers: { "Content-Type": "text/plain" } });
}

async function report(request, env, now) {
  const type = (request.headers.get("Content-Type") || "").split(";")[0].trim().toLowerCase();
  if (type !== "application/zip") {
    return json({ error: "type" }, 415);
  }
  // the size must be given (the helper always gives it), so every refusal
  // below comes before a single byte of the body is read
  const declared = Number(request.headers.get("Content-Length") || NaN);
  if (!Number.isInteger(declared) || declared <= 0) {
    return json({ error: "length" }, 411);
  }
  if (declared > MAX_BYTES) {
    return json({ error: "size" }, 413);
  }

  // rate limits, before the body is read
  const who = await hashAddress(limitKey(request.headers.get("CF-Connecting-IP") || "unknown"));
  if (env.REPORT_LIMITER) {
    const { success } = await env.REPORT_LIMITER.limit({ key: who });
    if (!success) return json({ error: "busy" }, 429);
  }
  const perHour = intVar(env.HOURLY_LIMIT_PER_IP, 5);
  const t = now.getTime();
  const times = (recent.get(who) || []).filter((x) => t - x < HOUR_MS);
  if (times.length >= perHour) {
    recent.set(who, times);
    return json({ error: "busy" }, 429);
  }

  // the hard limits, before the body is read: reports and bytes a day,
  // across every location
  const day = now.toISOString().slice(0, 10);
  const perDay = intVar(env.MAX_REPORTS_PER_DAY, 200);
  const bytesPerDay = intVar(env.MAX_BYTES_PER_DAY, 100 * 1000 * 1000);
  if (perDay <= 0 || bytesPerDay <= 0) return json({ error: "full" }, 503);
  let today;
  try {
    today = await dayTotals(env.REPORTS, day, t, perDay);
  } catch {
    return json({ error: "store" }, 503);
  }
  if (today.n >= perDay || today.bytes + declared > bytesPerDay) {
    return json({ error: "full" }, 503);
  }

  const body = await readCapped(request.body, MAX_BYTES);
  if (body === null) return json({ error: "size" }, 413);
  if (!looksLikeZip(body)) return json({ error: "notzip" }, 400);
  if (today.bytes + body.byteLength > bytesPerDay) return json({ error: "full" }, 503);

  const ref = makeRef();
  const time = now.toISOString().slice(11, 19).replaceAll(":", "");
  const key = `reports/${day}/${time}-${ref}-${randomHex(8)}.zip`;
  const meta = { ref, received: now.toISOString() };
  const ua = request.headers.get("User-Agent") || "";
  if (/^WitcherAccessSpeech\/[0-9.]{1,12}$/.test(ua)) meta.helper = ua.slice(ua.indexOf("/") + 1);
  try {
    await env.REPORTS.put(key, body, {
      httpMetadata: { contentType: "application/zip" },
      customMetadata: meta,
    });
  } catch {
    return json({ error: "store" }, 503);
  }
  today.n += 1;
  today.bytes += body.byteLength;
  times.push(t);
  recent.set(who, times);
  if (recent.size > 5000) prune(t);
  return json({ ref }, 201);
}

// readCapped: the whole body, or null once it passes max bytes (the rest is
// never read)
export async function readCapped(stream, max) {
  if (!stream) return new Uint8Array(0);
  const reader = stream.getReader();
  const parts = [];
  let total = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    total += value.byteLength;
    if (total > max) {
      await reader.cancel().catch(() => {});
      return null;
    }
    parts.push(value);
  }
  const out = new Uint8Array(total);
  let at = 0;
  for (const p of parts) {
    out.set(p, at);
    at += p.byteLength;
  }
  return out;
}

// looksLikeZip: starts with a local file header (PK 3 4) and has the end of
// central directory record (PK 5 6) in its last 64 KB + 22 bytes
export function looksLikeZip(b) {
  if (b.length < 22 + 30) return false;
  if (b[0] !== 0x50 || b[1] !== 0x4b || b[2] !== 0x03 || b[3] !== 0x04) return false;
  const stop = Math.max(0, b.length - 22 - 0xffff);
  for (let i = b.length - 22; i >= stop; i--) {
    if (b[i] === 0x50 && b[i + 1] === 0x4b && b[i + 2] === 0x05 && b[i + 3] === 0x06) return true;
  }
  return false;
}

// dayTotals: the day's reports and bytes so far, from the cache when it was
// looked up less than a minute ago. The object returned is the cache's own,
// so a stored report adds to it. A failed list throws.
async function dayTotals(bucket, day, t, stopAt) {
  const c = dayCache;
  if (c && c.day === day && t - c.at < DAY_CACHE_MS && t >= c.at) return c;
  let n = 0;
  let bytes = 0;
  let cursor;
  do {
    const page = await bucket.list({ prefix: `reports/${day}/`, limit: 1000, cursor });
    n += page.objects.length;
    for (const o of page.objects) bytes += Number(o.size) || 0;
    cursor = page.truncated ? page.cursor : undefined;
  } while (cursor && n < stopAt);
  dayCache = { day, n, bytes, at: t };
  return dayCache;
}

// limitKey: what the per-address limits count by: an IPv4 address as it is,
// an IPv6 address's first 64 bits (one home or phone gets a whole /64, so
// counting single addresses would let it send without end)
export function limitKey(ip) {
  let s = String(ip).trim().toLowerCase().split("%")[0];
  if (!s.includes(":")) return s;
  if (s.includes(".")) return s.slice(s.lastIndexOf(":") + 1); // ::ffff:1.2.3.4
  let groups;
  if (s.includes("::")) {
    const [head, tail] = s.split("::", 2);
    const h = head ? head.split(":") : [];
    const tl = tail ? tail.split(":") : [];
    groups = [...h, ...Array(Math.max(0, 8 - h.length - tl.length)).fill("0"), ...tl];
  } else {
    groups = s.split(":");
  }
  return groups.slice(0, 4).map((g) => (parseInt(g || "0", 16) || 0).toString(16)).join(":") + "::/64";
}

export function makeRef() {
  const out = [];
  while (out.length < 6) {
    const bytes = crypto.getRandomValues(new Uint8Array(12));
    for (const x of bytes) {
      // 252 = 9 * 28: no letter more likely than another
      if (x < 252 && out.length < 6) out.push(REF_LETTERS[x % 28]);
    }
  }
  return out.join("");
}

function randomHex(n) {
  const b = crypto.getRandomValues(new Uint8Array(n));
  return Array.from(b, (x) => x.toString(16).padStart(2, "0")).join("");
}

async function hashAddress(ip) {
  const d = await crypto.subtle.digest("SHA-256", new TextEncoder().encode("witcher-access:" + ip));
  return Array.from(new Uint8Array(d).slice(0, 12), (x) => x.toString(16).padStart(2, "0")).join("");
}

function prune(t) {
  for (const [k, v] of recent) {
    if (!v.some((x) => t - x < HOUR_MS)) recent.delete(k);
  }
}

function intVar(v, fallback) {
  const n = parseInt(v, 10);
  return Number.isFinite(n) ? n : fallback;
}

function json(obj, status, headers = {}) {
  return new Response(JSON.stringify(obj), {
    status,
    headers: { "Content-Type": "application/json", "Cache-Control": "no-store", ...headers },
  });
}
