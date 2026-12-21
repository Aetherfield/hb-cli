// A local lafish to develop hb against: the real site, API, database and Cap of
// LeUKi/hb at a pinned commit, with its own stand-ins for LINUX DO sign-in and
// LDC. Nothing here reaches the real site, and no money moves.
//
//   node scripts/dev-site.mjs          check out, install, start, seed; Ctrl+C stops it
//   node scripts/dev-site.mjs --seed   new packets and a new token on one already running
//
// It needs git, Node 22.20 or later and Bun. The site is AGPL-3.0 and is not
// part of hb: it is cloned into HB_DEV_SITE_DIR (default .dev-site, about
// 700 MB, git-ignored) and run unchanged.

import { spawn, spawnSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const REPO = "https://github.com/LeUKi/hb.git";
const COMMIT = "9ff75dd0"; // the one hb's contracts were last read at
const ORIGIN = "http://127.0.0.1:4195";
const CAP_ORIGIN = "http://127.0.0.1:4187";
const CONTROL = "http://127.0.0.1:4196";

const root = dirname(dirname(fileURLToPath(import.meta.url)));
const dir = resolve(process.env.HB_DEV_SITE_DIR || join(root, ".dev-site"));
const upstream = join(dir, "upstream");
const seedFile = join(dir, "seed.json");
const tmp = join(dir, "tmp");

function run(command, args, cwd) {
  const r = spawnSync(command, args, { cwd, stdio: "inherit" });
  if (r.error) throw new Error(`${command}: ${r.error.message}`);
  if (r.status !== 0) throw new Error(`${command} ${args[0]} exited with ${r.status}`);
}

function git(...args) {
  const r = spawnSync("git", args, { cwd: upstream, encoding: "utf8" });
  return r.status === 0 ? r.stdout.trim() : "";
}

function prepare() {
  mkdirSync(tmp, { recursive: true });
  if (!existsSync(join(upstream, ".git"))) run("git", ["clone", "--no-checkout", REPO, upstream], dir);
  let want = git("rev-parse", "--verify", `${COMMIT}^{commit}`);
  if (!want) {
    run("git", ["fetch", "origin"], upstream);
    want = git("rev-parse", "--verify", `${COMMIT}^{commit}`);
  }
  if (!want) throw new Error(`${REPO} has no commit ${COMMIT}`);
  if (git("rev-parse", "HEAD") !== want || !existsSync(join(upstream, "package.json")))
    run("git", ["checkout", "--detach", want], upstream); // refuses to drop local changes
  const stamp = join(dir, "installed");
  if (!existsSync(stamp) || readFileSync(stamp, "utf8") !== want) {
    run("bun", ["install", "--frozen-lockfile"], upstream);
    writeFileSync(stamp, want);
  }
  run("bun", ["run", "contracts:build"], upstream);
}

async function ready() {
  try {
    const r = await fetch(`${CONTROL}/ready`, { signal: AbortSignal.timeout(2000) });
    return r.ok && (await r.json()).origin === ORIGIN;
  } catch {
    return false;
  }
}

async function start() {
  if (await ready()) throw new Error(`one is already running at ${ORIGIN}; use --seed for new packets`);
  // Its builds go to the temporary directory: keep them beside the checkout.
  // This is what its `dev:full-app` starts, without the process in between,
  // which on Windows would leave the server behind when stopped.
  const env = { ...process.env, TMPDIR: tmp, TEMP: tmp, TMP: tmp, HB_FULL_APP_LOCAL_EXPERIENCE: "1" };
  const child = spawn(process.execPath, ["scripts/full-app-server.mjs"], {
    cwd: upstream,
    env,
    stdio: "inherit",
  });
  let exited = false;
  child.on("exit", (code) => {
    exited = true;
    process.exitCode = code ?? 1;
  });
  process.on("SIGINT", () => {}); // Ctrl+C reaches the site too: wait for it to close
  process.on("SIGTERM", () => child.kill("SIGTERM"));
  const deadline = Date.now() + 180_000;
  while (!(await ready())) {
    if (exited) throw new Error("the site did not start (its output is above)");
    if (Date.now() > deadline) {
      child.kill();
      throw new Error("the site was not ready after three minutes");
    }
    await new Promise((r) => setTimeout(r, 500));
  }
  return child;
}

/** A signed-in account: through the site's own sign-in, with its stand-in for LINUX DO. */
async function signIn(role) {
  const jar = new Map();
  const send = async (path, init = {}) => {
    const r = await fetch(new URL(path, ORIGIN), {
      ...init,
      redirect: "manual",
      headers: { ...init.headers, Cookie: [...jar].map(([k, v]) => `${k}=${v}`).join("; ") },
    });
    for (const cookie of r.headers.getSetCookie()) {
      const [pair] = cookie.split(";");
      const at = pair.indexOf("=");
      jar.set(pair.slice(0, at), pair.slice(at + 1));
    }
    return r;
  };
  let r = await send(`/__local/full-app/login?role=${role}&returnTo=%2F`);
  for (let i = 0; i < 6 && r.headers.get("location"); i++) {
    const next = new URL(r.headers.get("location"), ORIGIN);
    if (next.origin !== ORIGIN) throw new Error(`sign-in left the local site: ${next.origin}`);
    r = await send(next.href);
  }
  const { user, csrfToken } = await (await send("/api/session")).json();
  if (!user) throw new Error(`could not sign in as ${role}`);
  const api = async (method, path, body) => {
    const answer = await send(`/api${path}`, {
      method,
      // the site wants these on every write, one without a body too
      ...(method !== "GET" && { headers: { "Content-Type": "application/json", Origin: ORIGIN, "X-CSRF-Token": csrfToken } }),
      ...(body && { body: JSON.stringify(body) }),
    });
    const text = await answer.text();
    if (!answer.ok) throw new Error(`${method} ${path}: HTTP ${answer.status} ${text.slice(0, 300)}`);
    return JSON.parse(text);
  };
  const cookies = () => [...jar].map(([name, value]) => ({ name, value }));
  return { user, api, csrfToken, cookies };
}

/** 🐟额 for the recipient, and 转出 and what 红包 can be sent with open: the author is the 站长 here. */
async function fishFor(author, recipient) {
  const { settings, platformApp } = await author.api("GET", "/admin/balance/settings");
  const clientId = "hb_full_app_merchant_00000001"; // a name its stand-in for Credit takes
  if (platformApp?.clientId === clientId) await author.api("POST", "/admin/balance/platform-app/check");
  else
    await author.api("PUT", "/admin/balance/platform-app", {
      requestId: randomUUID(),
      ...(platformApp && { version: platformApp.version }),
      label: "hb-cli 本地测试",
      clientId,
      secret: "full-app-merchant-secret",
    });
  const open = { withdrawEnabled: true, hongbaoEnabled: true, raiseEnabled: true, claimConvertEnabled: true, pageEnabled: true };
  if (Object.keys(open).some((k) => !settings[k])) {
    const { version, updatedAt: _, ...rest } = settings;
    await author.api("PATCH", "/admin/balance/settings", { ...rest, ...open, expectedVersion: version });
  }
  await author.api("POST", `/admin/balance/users/${recipient.user.id}/adjustments`, {
    requestId: randomUUID(),
    direction: "add",
    amount: "20.00",
    reason: "hb-cli 本地测试",
  });
}

async function merchantOf(author) {
  const secret = "full-app-merchant-secret";
  const list = await author.api("GET", "/me/merchants");
  let merchant = list.items.find((m) => m.id === list.currentMerchantId);
  merchant ??= (
    await author.api("POST", "/me/merchants", {
      requestId: randomUUID(),
      label: "hb-cli 本地测试",
      clientId: "hb_full_app_merchant",
      secret,
      mode: "real",
    })
  ).merchant;
  // The site's check of a merchant holds for ten minutes, and the one from an
  // earlier start is kept: saving the secret again has it checked anew.
  if (!merchant.publicationEligibility.allowed && merchant.credentialVerification.status === "passed") {
    const { confirmationToken } = await author.api("GET", `/me/merchants/${merchant.id}/change-impact`);
    const { version, label } = merchant;
    await author.api("PATCH", `/me/merchants/${merchant.id}`, { version, label, secret, confirmationToken });
  }
  const deadline = Date.now() + 30_000;
  while (!merchant.publicationEligibility.allowed) {
    if (Date.now() > deadline) throw new Error(`the stand-in merchant was not verified: ${JSON.stringify(merchant.publicationEligibility)}`);
    await new Promise((r) => setTimeout(r, 300));
    merchant = (await author.api("GET", `/me/merchants/${merchant.id}`)).merchant;
  }
  return merchant;
}

async function seed() {
  const author = await signIn("author");
  const merchant = await merchantOf(author);
  // 代码判定 is off on a new site; the author is its 站长 here
  const { settings } = await author.api("GET", "/admin/judge/settings");
  const { version, updatedAt: _, ...judging } = settings;
  if (!judging.enabled || judging.dailyDeployLimit < 20)
    await author.api("PUT", "/admin/judge/settings", {
      ...judging,
      enabled: true,
      dailyDeployLimit: 20,
      dailyDeployLimitPlus: Math.max(20, judging.dailyDeployLimitPlus),
      expectedVersion: version,
    });
  const tag = randomUUID().slice(0, 6);
  const open = async (title, more) => {
    const { activity } = await author.api("POST", "/activities", {
      requestId: randomUUID(),
      activity: {
        title: `${title} ${tag}`,
        topicUrl: "",
        forceDedicated: false,
        joinSquare: false,
        deadline: { mode: "duration", value: 1, unit: "days" },
        allocation: "sequential",
        passwords: [],
        quantityVisibility: "exact",
        beforeInfo: "",
        afterClaimInfo: "",
        afterEndInfo: "",
        rewardType: "ldc",
        merchantId: merchant.id,
        money: { mode: "fixed", totalAmount: "1.00", count: 10 },
        ...more,
      },
    });
    await author.api("POST", `/me/activities/${activity.id}/open`, { version: activity.version });
    return activity.id;
  };
  const direct = { participationMode: "direct" };
  const password = `单独${tag}`;
  const shared = `共享${tag}`;
  const packets = {
    direct: await open("直接领", direct),
    square: await open("广场直接领", { ...direct, joinSquare: true }),
    password: await open("口令", { passwords: [password] }),
    sharedA: await open("同一个口令甲", { passwords: [shared] }),
    sharedB: await open("同一个口令乙", { passwords: [shared] }),
    cap: await open("Cap 验证", { ...direct, humanCheck: true, humanCheckMethod: "cap" }),
    turnstile: await open("Turnstile 验证", { ...direct, humanCheck: true, humanCheckMethod: "turnstile" }),
    noTokens: await open("不让令牌领", { ...direct, allowTokens: false }),
  };

  const recipient = await signIn("recipient");
  await fishFor(author, recipient);
  const name = "hb-cli dev-site";
  for (const t of (await recipient.api("GET", "/me/personal-tokens")).items)
    if (t.name === name && t.status === "active") await recipient.api("POST", `/me/personal-tokens/${t.id}/revoke`, {});
  const { token } = await recipient.api("POST", "/me/personal-tokens", { name, lifetimeDays: 30 });

  const out = {
    origin: ORIGIN,
    capOrigin: CAP_ORIGIN,
    username: recipient.user.username,
    token,
    session: { cookies: recipient.cookies(), csrf: recipient.csrfToken }, // to move 🐟额: tokens may not
    passwords: { password, shared },
    packets,
  };
  writeFileSync(seedFile, `${JSON.stringify(out, null, 2)}\n`);
  return out;
}

function explain(s) {
  console.log(`
本地测试站  ${s.origin}
换账号登录  ${s.origin}/__local/full-app

这些红包刚造好（每个账号每个红包只能领一次，用完再跑 --seed）：
${Object.entries(s.packets)
  .map(([k, id]) => `  ${k.padEnd(10)} ${id}`)
  .join("\n")}
  口令  password=${s.passwords.password}  shared=${s.passwords.shared}

让 hb 连过来（PowerShell）：
  $env:HB_LAFISH_ORIGIN='${s.origin}'; $env:HB_LAFISH_CAP_ORIGIN='${s.capOrigin}'
  (Get-Content '${seedFile}' | ConvertFrom-Json).token | hb login lafish --token-stdin

跑集成测试（PowerShell）：
  $env:HB_DEV_SITE_SEED='${seedFile}'; go test ./internal/cmd -run DevSite -count=1 -v
`);
}

try {
  if (process.argv.includes("--seed")) {
    if (!(await ready())) throw new Error(`nothing is running at ${ORIGIN}; start it without --seed`);
    explain(await seed());
  } else {
    prepare();
    const child = await start();
    try {
      explain(await seed());
    } catch (error) {
      child.kill();
      throw error;
    }
  }
} catch (error) {
  console.error(`dev-site: ${error.message}`);
  process.exitCode = 1;
}
