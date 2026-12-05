/**
 * HTTP Basic authentication in front of the site's static assets.
 *
 * Secrets (Settings > Variables and Secrets, type "Secret"):
 *   SITE_PASSWORD  password. Required.
 *   SITE_USER      user name. Optional, "kbridge" by default.
 *
 * Without SITE_PASSWORD every request is refused: a closed site beats an open one.
 */

const REALM = "kbridge";
const DEFAULT_USER = "kbridge";

/** Compares two strings in constant time, so that timing reveals nothing. */
function secureEquals(a, b) {
  const encoder = new TextEncoder();
  const bufA = encoder.encode(a);
  const bufB = encoder.encode(b);
  if (bufA.byteLength !== bufB.byteLength) {
    return false;
  }
  return crypto.subtle.timingSafeEqual(bufA, bufB);
}

/** Extracts the user and password of a Basic Authorization header, or null. */
export function parseBasicCredentials(header) {
  if (!header || !header.startsWith("Basic ")) {
    return null;
  }
  let decoded;
  try {
    decoded = atob(header.slice(6));
  } catch {
    return null;
  }
  const separator = decoded.indexOf(":");
  if (separator === -1) {
    return null;
  }
  return { user: decoded.slice(0, separator), password: decoded.slice(separator + 1) };
}

/** Asks the browser to show its authentication dialog. */
function unauthorized() {
  return new Response("Authentication required.\n", {
    status: 401,
    headers: {
      "WWW-Authenticate": `Basic realm="${REALM}", charset="UTF-8"`,
      "Content-Type": "text/plain; charset=utf-8",
      "Cache-Control": "no-store",
      "X-Robots-Tag": "noindex, nofollow",
    },
  });
}

export default {
  /** Serves the assets to authenticated requests only. */
  async fetch(request, env) {
    if (!env.SITE_PASSWORD) {
      return new Response("Incomplete configuration: the SITE_PASSWORD secret is missing.\n", {
        status: 503,
        headers: { "Content-Type": "text/plain; charset=utf-8", "Cache-Control": "no-store" },
      });
    }
    const credentials = parseBasicCredentials(request.headers.get("Authorization"));
    if (!credentials) {
      return unauthorized();
    }
    // Both comparisons always run, so that timing does not tell which field is wrong.
    const userOk = secureEquals(credentials.user, env.SITE_USER || DEFAULT_USER);
    const passwordOk = secureEquals(credentials.password, env.SITE_PASSWORD);
    if (!(userOk && passwordOk)) {
      return unauthorized();
    }
    // A private site stays out of search engines.
    const response = await env.ASSETS.fetch(request);
    const headers = new Headers(response.headers);
    headers.set("X-Robots-Tag", "noindex, nofollow");
    return new Response(response.body, { status: response.status, headers });
  },
};
