// Writes share.json: what lafish's own code copies for each 红包 below.
// In the local test site's checkout (node scripts/dev-site.mjs makes it):
//
//   bun internal/share/testdata/generate.ts .dev-site/upstream > internal/share/testdata/share.json
import { resolve } from "node:path";

const root = resolve(process.argv[2] ?? ".dev-site/upstream");
const c = await import(`${root}/packages/contracts/src/index.ts`);
const { hongbaoOf } = await import(`${root}/apps/web/src/lib/hongbao.ts`);
const { coverTags } = await import(`${root}/apps/web/src/lib/cover-tags.ts`);

const origin = "https://hb.lafi.sh";
const zh = (n: number) => "红".repeat(n);
const user = (username: string) => ({ username });
const base = {
  id: "550e8400-e29b-41d4-a716-446655440000",
  title: "周末红包",
  rewardType: "ldc",
  participationMode: "direct",
  status: "active",
  author: { id: "u", username: "neo", displayName: "空喵", avatarUrl: null },
  forceDedicated: false,
  topicUrl: null,
  openedAt: "2026-12-21T00:00:00.000Z",
  deadlineAt: "2026-12-22T00:00:00.000Z",
  quantity: { mode: "exact", total: 3, claimed: 0, remaining: 3 },
  reward: { mode: "random", algorithm: "double_mean_v1", totalAmount: "3.00", count: 3 },
  beforeInfo: "",
};
const judge = { protocol: 1, prompt: "输入 flag", fingerprint: "f".repeat(64), seedCommitment: "c".repeat(64), judged: 0 };
const cases = [
  {},
  { participationMode: "password" },
  { participationMode: "password", forceDedicated: true, funding: "balance" },
  { participationMode: "password", reward: { ...base.reward, mode: "timed_draw", algorithm: "bounded_mean_v1" }, forceDedicated: true, scope: { levels: [2, 3, 4], users: [user("a")] } },
  { title: `"><b>&'A' ${zh(12)}`, author: { ...base.author, displayName: `  "<i>&'  两  个 ` } },
  { author: { ...base.author, displayName: "" }, reward: { ...base.reward, mode: "fixed", algorithm: undefined } },
  { title: zh(15), beforeInfo: zh(29) },
  { title: zh(16), beforeInfo: zh(30) },
  { title: "a".repeat(32), beforeInfo: `一\n\n  \n二\n${"a".repeat(59)}`, participationMode: "password" },
  { humanCheck: true, humanCheckMethod: "cap", reward: { ...base.reward, mode: "custom", algorithm: undefined } },
  { scope: { levels: [1, 3] }, points: { id: "6f0b1c1e-6a8e-4b8f-9d1e-2c3b4a5d6e7f", name: "星星", unit: "星星", step: 100, host: "a.example" }, funding: "points" },
  { scope: { levels: [4], users: [user("a"), user("b")] }, humanCheck: true, forceDedicated: true, participationMode: "password", funding: "balance", beforeInfo: zh(200) },
  { scope: { users: [user("a")] }, beforeInfo: "说明" },
  { scope: { levels: [0, 1, 2] }, participationMode: "password" },
  { participationMode: "code", reward: { mode: "code", totalAmount: "5.00" }, funding: "balance", judge },
  { participationMode: "code", reward: { mode: "code", totalAmount: "5.00" }, funding: "balance", judge: { ...judge, prompt: "", network: ["a.example"] } },
];

const out = cases.map((extra) => {
  const raw = { ...base, ...extra };
  const a = hongbaoOf(raw);
  const url = `${origin}/🧧/${c.encodeActivityEmoji(a.id)}`;
  const shared = { id: a.id, title: a.title, draw: a.mode === "timed_draw", pageOnly: a.pageOnly };
  const linked = { ...shared, ...(a.judge ? { codePrompt: a.judge.prompt } : {}) };
  const image = (link: string, size: unknown) =>
    c.createActivityImageEmbed({ activityId: a.id, origin, sender: a.author.displayName, size, link });
  return {
    packet: raw,
    url,
    link: c.forumShareLink(linked, { page: url }),
    linkPost: c.forumShareLink(linked, { post: c.FORUM_POST_URL }),
    password: c.forumShareWithPassword(shared, "恭喜发财大吉", { page: url }),
    passwordPost: c.forumShareWithPassword(shared, "恭喜发财大吉", { post: c.FORUM_POST_URL }),
    urlPassword: c.plainShareWithPassword(shared, url, "恭喜发财大吉"),
    images: c.ACTIVITY_IMAGE_EMBED_SIZES.map((size: unknown) => image(url, size)),
    imagePost: image(c.FORUM_POST_URL, undefined),
    mini: c.forumMiniAppEmbed(
      a.id,
      a.title,
      // share-dialog.tsx's embedShape
      c.miniAppEmbedHeight({
        participation: a.participation,
        humanCheck: a.humanCheck,
        scoped: Boolean(a.scope?.levels?.length || a.scope?.users?.length),
        title: a.title,
        beforeInfo: a.beforeInfo,
        tags: coverTags(a).map((tag: { text: string }) => tag.text),
      }),
    ),
  };
});
console.log(JSON.stringify(out, null, 1));
