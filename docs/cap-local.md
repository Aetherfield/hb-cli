# Cap verification on localhost

When lafish asks for Cap, hb runs the original Cap widget on a temporary loopback page and opens it in the person's
own default browser. Nothing starts until they click; the page runs the real proof of work and the site's browser
checks unchanged, and hb then continues the pending submission once with the accepted token. hb does not solve Cap
by itself, and it changes neither the challenge, the detection script, the proof nor the server's verifier.

Turnstile and reCAPTCHA are not handled: those packets are claimed on the original site. The MCP server never opens
the verification page.

## Where it is used

```sh
hb claim <packet>                    # a one-click packet
hb claim <packet> --code <口令>       # a 口令 on the packet's own page
hb redeem <口令>                      # a 首页 lookup, then the chosen packet
hb play <packet> --input "one input" # a code-judged packet
```

Reading a packet never starts verification. Only an HTTP 403 `HUMAN_CHECK_REQUIRED` answer with a Cap challenge for
the same packet does.

## The flow

1. Send the claim with a new submissionId (for `hb redeem`: the lookup's claim submissionId and discoveryId).
2. On `HUMAN_CHECK_REQUIRED` with a valid Cap challenge for this packet and action, start the local page.
3. The page posts to two local routes, challenge and redeem. Go forwards the body unchanged to the scoped
   `https://cap.lafi.sh/<siteKey>/scope/<action>:<packet>/` endpoint. It sends no Origin, cookies, credentials or
   forwarding headers to Cap. There is no general-purpose proxy.
4. A successful redeem token stays in Go memory; the page only acknowledges completion and cannot supply a token.
5. Send the same body and submissionId once more, adding only `humanToken`. An error, a cancellation or a second
   challenge ends the flow; nothing is retried.

The upstream Cap service restricts CORS to registered origins, so a page on localhost cannot read its answers
directly; the loopback relay is the transport for that, and nothing more.

## Local boundaries

- IPv4 loopback, a random port and a random 256-bit path. The link lives at most five minutes; Ctrl+C, cancelling on
  the page or the timeout closes the server. If the browser does not open, the terminal prints the link.
- Exact Host, Origin and path checks; cross-site requests are refused. Every POST needs the local Origin.
- The endpoint must be on the site's own Cap (`https://cap.lafi.sh`; for a test site, `HB_LAFISH_CAP_ORIGIN`) and match the challenged site key, packet and action. Redirects are
  not followed. Request bodies are capped at 64 KiB, responses at 2 MiB.
- Cookies, personal tokens and CSRF values stay in the Go process and never reach the page or Cap.
- One upstream operation at a time; completion is single-use.
- No-store responses, no-referrer, frame denial and a CSP limited to the bundled files. WASM needs `unsafe-eval` and
  blob workers.

## Protocol sources

Read at LeUKi/hb commit `6314c6ccf04b87e0e8d83249241887d9cf37c5ca`: `apps/api/src/activities/human-check.ts`
(the `humanCheck` answer and the `action:cData` scope), `apps/cap/src/index.ts` (the public challenge and redeem
routes; tokens are single-use and live five minutes), and `apps/web/src/lib/cap.ts` with `apps/web/package.json`
(the pinned browser dependencies bundled here).

## Bundled files

Retrieved from npm, checked against the published SHA-512 integrity, copied without running install scripts, and
not modified. Their licenses are beside them in `internal/capbridge/web/vendor/`.

| Local file | npm package path | SHA-256 |
| --- | --- | --- |
| `cap.min.js` | `cap-widget@0.1.58/cap.min.js` | `97ed03b905a0bdb104f58fb971cfc1ffad72fa35c0b57dd6833f7fc3b48c77d7` |
| `cap.wasm` | `@cap.js/wasm@0.0.8/browser/cap_wasm_bg.wasm` | `e4f3c00246a775193661f9277ca1288cd310a6514de166ecc2176ccd26fb06a9` |
| `pako.min.js` | `pako@2.1.0/dist/pako_inflate.min.js` | `fa226c8e1e3556993260e6a5c1fe94e225da59b3418a06811fdc51d308f8bb43` |

## What is verified

`go test ./...` covers the preserved submissionId and body, refusal of foreign scopes and endpoints, no continuation
after a cancellation or a second rejection, credential isolation, forged and duplicate callbacks, cross-origin
requests, size limits, upstream errors, redirect refusal and listener shutdown. No live packet has been claimed
through this page; acceptance by the production service is not verified.