import { test } from "node:test";
import assert from "node:assert/strict";
import { timingSafeEqual } from "node:crypto";

import worker, { parseBasicCredentials } from "./index.mjs";

// Workers provide crypto.subtle.timingSafeEqual; Node exposes the same check in node:crypto.
crypto.subtle.timingSafeEqual ??= (a, b) => timingSafeEqual(a, b);

/** Builds an assets binding that records whether it was called. */
function assets() {
  const binding = {
    called: false,
    async fetch() {
      binding.called = true;
      return new Response("<h1>kbridge</h1>", { status: 200, headers: { "Content-Type": "text/html" } });
    },
  };
  return binding;
}

/** Builds a request with optional Basic credentials. */
function request(user, password) {
  const headers = user === undefined ? {} : { Authorization: "Basic " + btoa(`${user}:${password}`) };
  return new Request("https://kbridge.example/docs/", { headers });
}

test("refuses every request when SITE_PASSWORD is missing", async () => {
  const env = { ASSETS: assets() };
  const res = await worker.fetch(request("kbridge", "anything"), env);
  assert.equal(res.status, 503);
  assert.equal(env.ASSETS.called, false);
});

test("asks for credentials when none are sent", async () => {
  const env = { SITE_PASSWORD: "s3cret", ASSETS: assets() };
  const res = await worker.fetch(request(), env);
  assert.equal(res.status, 401);
  assert.match(res.headers.get("WWW-Authenticate"), /^Basic realm="kbridge"/);
  assert.equal(env.ASSETS.called, false);
});

test("refuses a wrong password or a wrong user", async () => {
  for (const [user, password] of [["kbridge", "nope"], ["admin", "s3cret"], ["kbridge", "s3cret-longer"]]) {
    const env = { SITE_PASSWORD: "s3cret", ASSETS: assets() };
    const res = await worker.fetch(request(user, password), env);
    assert.equal(res.status, 401, `${user}:${password}`);
    assert.equal(env.ASSETS.called, false);
  }
});

test("serves the assets with noindex to the default user", async () => {
  const env = { SITE_PASSWORD: "s3cret", ASSETS: assets() };
  const res = await worker.fetch(request("kbridge", "s3cret"), env);
  assert.equal(res.status, 200);
  assert.equal(res.headers.get("X-Robots-Tag"), "noindex, nofollow");
  assert.equal(res.headers.get("Content-Type"), "text/html");
  assert.equal(await res.text(), "<h1>kbridge</h1>");
});

test("uses SITE_USER when set", async () => {
  const env = { SITE_PASSWORD: "s3cret", SITE_USER: "tommy", ASSETS: assets() };
  assert.equal((await worker.fetch(request("tommy", "s3cret"), env)).status, 200);
  assert.equal((await worker.fetch(request("kbridge", "s3cret"), env)).status, 401);
});

test("parses Basic credentials and rejects malformed headers", () => {
  assert.deepEqual(parseBasicCredentials("Basic " + btoa("u:p:with:colons")), { user: "u", password: "p:with:colons" });
  for (const header of [null, "", "Bearer abc", "Basic !!!", "Basic " + btoa("no-separator")]) {
    assert.equal(parseBasicCredentials(header), null, String(header));
  }
});
