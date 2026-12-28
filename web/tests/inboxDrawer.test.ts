import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import {
  parseDesktopBridgeHash,
  setDesktopBadgeCount,
  setDesktopBridgeForTest,
} from "../src/lib/desktopBridge.ts";
import {
  buildInboxPendingEntries,
  countActionableInboxEntries,
  countUnreadBadgeTopics,
  formatDocumentTitleWithBadge,
  formatInboxQuotaPoolDetail,
  formatInboxQuotaResetCountdown,
  formatInboxQuotaSummaryTitle,
  isPureQuotaStatusEntry,
  resolveTopicAttentionTargets,
  resolveTopicPrimaryAttentionMessageId,
  topicNeedsReadSync,
} from "../src/lib/inbox.ts";
import { makeApproval, makeMessage, makeTopic } from "./_helpers.ts";

test("buildInboxPendingEntries deduplicates approvals, propagates attention IDs, and isolates cat-group ping/error", () => {
  const pending = [
    makeApproval({ id: "apr-1", topicId: "t-1", kind: "action", createdAt: "2026-12-17T06:10:00Z" }),
    makeApproval({ id: "apr-2", topicId: "t-2", kind: "decision", createdAt: "2026-12-17T06:15:00Z" }),
    makeApproval({ id: "apr-grp", topicId: "t-grp-ping", kind: "decision", createdAt: "2026-12-17T06:22:00Z" }),
  ];
  const topics = [
    makeTopic({ id: "t-1", status: "needs_reply", needsReplyNote: "待审批", updatedAt: "2026-12-17T06:10:00Z" }),
    makeTopic({ id: "t-2", status: "error", statusNote: "额度耗尽", attentionMessageId: "msg-err-99", attentionAgentId: "claude", attentionAt: "2026-12-17T06:18:00Z", updatedAt: "2026-12-17T06:20:00Z" }),
    makeTopic({ id: "t-err-dm", status: "error", statusNote: "私聊出错", leadAgentId: "antigravity", attentionAt: "2026-12-17T06:11:00Z", updatedAt: "2026-12-17T06:24:00Z" }),
    makeTopic({ id: "t-3", status: "needs_reply", needsReplyNote: "@了你", attentionMessageId: "msg-ping-42", attentionAgentId: "codex", updatedAt: "2026-12-17T06:12:00Z" }),
    makeTopic({ id: "t-4", status: "needs_reply", archived: true, updatedAt: "2026-12-17T06:25:00Z" }),
    makeTopic({ id: "t-grp-ping", externalKey: "clowder:group:rg_1", status: "needs_reply", needsReplyNote: "群 ping", updatedAt: "2026-12-17T06:21:00Z" }),
    makeTopic({ id: "t-grp-err", externalKey: "clowder:group:rg_2", status: "error", statusNote: "群报错", updatedAt: "2026-12-17T06:21:30Z" }),
  ];

  const entries = buildInboxPendingEntries(pending, topics);
  assert.deepEqual(
    entries.map((e) => e.key),
    ["apr:apr-grp", "err:t-2", "apr:apr-2", "ping:t-3", "err:t-err-dm", "apr:apr-1"],
  );
  assert.equal(entries[1].focusMessageId, "msg-err-99");
  assert.equal(entries[1].agentId, "claude");
  assert.equal(entries[1].timestamp, "2026-12-17T06:18:00Z");
  assert.equal(entries[3].focusMessageId, "msg-ping-42");
  assert.equal(entries[3].agentId, "codex");
  assert.equal(entries[4].focusMessageId, undefined);
  assert.equal(entries[4].agentId, undefined);
  assert.equal(entries[4].timestamp, "2026-12-17T06:11:00Z");
});

test("ping card surfaces eli5 needsReplyNote as title and focuses the actionable message", () => {
  const topic = makeTopic({
    id: "t-loop",
    status: "needs_reply",
    needsReplyNote: "素狸 @了你：Loop V2 过审，5 项拍板待你回字母 P1–P5",
    attentionMessageId: "msg-card-7",
    attentionAgentId: "suzuli",
    updatedAt: "2026-12-28T12:00:00Z",
  });
  const entries = buildInboxPendingEntries([], [topic]);
  assert.equal(entries.length, 1);
  assert.equal(entries[0].kind, "ping");
  assert.equal(entries[0].title, "素狸 @了你：Loop V2 过审，5 项拍板待你回字母 P1–P5");
  assert.equal(entries[0].badgeLabel, "@ 我");
  assert.equal(entries[0].focusMessageId, "msg-card-7");
  assert.equal(entries[0].agentId, "suzuli");
  assert.deepEqual(resolveTopicAttentionTargets(topic, [], []), ["msg-card-7"]);

  const pending = [
    makeApproval({ id: "apr-loop", topicId: "t-loop", kind: "decision", cardMessageId: "msg-card-8" }),
  ];
  assert.deepEqual(resolveTopicAttentionTargets(topic, pending, []), ["msg-card-8", "msg-card-7"]);
  const withApproval = buildInboxPendingEntries(pending, [topic]);
  assert.deepEqual(withApproval.map((e) => e.key), ["apr:apr-loop"]);
  assert.equal(withApproval[0].focusMessageId, "msg-card-8");
});

test("buildInboxPendingEntries aggregates all quota pools into one summary card", () => {
  const topics = [makeTopic({ id: "t-1", status: "needs_reply", updatedAt: "2026-12-17T06:10:00Z" })];
  const qianwenPool = {
    pool: "um-qianwen",
    label: "千问 QTP",
    memberCount: 2,
    exhaustedCount: 2,
    deferredCount: 1,
    members: [
      { agentId: "a", agentName: "云墨", exhausted: true, resetAt: "2027-01-19T09:00:00Z" },
      { agentId: "b", agentName: "银珀", exhausted: true, resetAt: "2027-01-19T09:00:00Z" },
    ],
    resetAt: "2027-01-19T09:00:00Z",
    summary: "2/2 位成员额度耗尽 · 1 项任务已顺延自动送达 · 预计 01-19 17:00 恢复",
    topicId: "t-quota",
    updatedAt: "2026-12-28T10:00:00Z",
  };
  const zaiPool = {
    pool: "zai",
    label: "智谱 GLM",
    memberCount: 1,
    exhaustedCount: 1,
    deferredCount: 0,
    members: [{ agentId: "c", agentName: "素狸", exhausted: true }],
    summary: "1/1 位成员额度耗尽",
    updatedAt: "2026-12-28T09:00:00Z",
  };
  const miniPool = {
    pool: "mcode:minimax",
    label: "MiniMax 5h 窗口",
    memberCount: 4,
    exhaustedCount: 4,
    deferredCount: 0,
    members: [
      { agentId: "m1", agentName: "墨橘", exhausted: true },
      { agentId: "m2", agentName: "蜜橘", exhausted: true },
      { agentId: "m3", agentName: "青橘", exhausted: true },
      { agentId: "m4", agentName: "浅墨", exhausted: true },
    ],
    summary: "4/4 位成员额度耗尽",
    updatedAt: "2026-12-28T08:00:00Z",
  };
  const entries = buildInboxPendingEntries([], topics, [qianwenPool, zaiPool, miniPool]);

  assert.deepEqual(entries.map((e) => e.key), ["quota:summary", "ping:t-1"]);
  const quota = entries[0];
  assert.equal(quota.kind, "quota");
  assert.equal(quota.title, "额度提醒 · 3 个池");
  assert.equal(quota.topicId, "t-quota");
  assert.equal(quota.topicTitle, "千问 QTP");
  assert.equal(quota.badgeLabel, "额度");
  assert.deepEqual(quota.quotaPools?.map((p) => p.pool), ["um-qianwen", "zai", "mcode:minimax"]);
  assert.equal(isPureQuotaStatusEntry(quota), false);
  assert.equal(countActionableInboxEntries(entries), 2);
});

test("buildInboxPendingEntries handles single-pool and zero-pool quota cases", () => {
  const pool = {
    pool: "zai",
    label: "智谱 GLM",
    memberCount: 1,
    exhaustedCount: 1,
    deferredCount: 0,
    members: [{ agentId: "c", agentName: "素狸", exhausted: true }],
    summary: "1/1 位成员额度耗尽",
    updatedAt: "2026-12-28T09:00:00Z",
  };
  const single = buildInboxPendingEntries([], [], [pool]);
  assert.equal(single.length, 1);
  assert.equal(single[0].key, "quota:summary");
  assert.equal(single[0].title, "额度提醒 · 1 个池");
  assert.deepEqual(single[0].quotaPools, [pool]);

  const empty = buildInboxPendingEntries([], [], []);
  assert.deepEqual(empty, []);
});

test("multi-pool quota summary counts as one badge item and resurfaces per pool after dismiss", () => {
  const makePool = (pool: string, label: string, deferredCount = 0) => ({
    pool,
    label,
    memberCount: 1,
    exhaustedCount: 1,
    deferredCount,
    members: [{ agentId: `${pool}-a`, agentName: label, exhausted: true }],
    summary: "1/1 位成员额度耗尽",
    updatedAt: "2026-12-28T10:00:00Z",
  });
  const purePools = [
    makePool("zai", "智谱 GLM"),
    makePool("mcode:minimax", "MiniMax"),
    makePool("um-qianwen", "千问 QTP"),
  ];
  const pureEntries = buildInboxPendingEntries([], [], purePools);
  assert.equal(pureEntries.length, 1);
  assert.equal(countActionableInboxEntries(pureEntries), 0);
  assert.equal(countUnreadBadgeTopics([], [], { quotaPools: purePools }), 0);

  const mixedPools = [...purePools.slice(0, 2), makePool("um-qianwen", "千问 QTP", 2)];
  const mixedEntries = buildInboxPendingEntries([], [], mixedPools);
  assert.equal(mixedEntries.length, 1);
  assert.equal(countActionableInboxEntries(mixedEntries), 1);
  assert.equal(countUnreadBadgeTopics([], [], { quotaPools: mixedPools }), 1);

  // One click dismisses every active pool -> server returns none until state changes.
  assert.deepEqual(buildInboxPendingEntries([], [], []), []);
  // A resurfaced pool (e.g. changed resetAt) returns on its own; two resurfaced pools share one card.
  const oneBack = buildInboxPendingEntries([], [], [purePools[1]]);
  assert.equal(oneBack.length, 1);
  assert.equal(oneBack[0].title, "额度提醒 · 1 个池");
  assert.deepEqual(oneBack[0].quotaPools?.map((p) => p.pool), ["mcode:minimax"]);
  const twoBack = buildInboxPendingEntries([], [], [purePools[0], purePools[2]]);
  assert.equal(twoBack.length, 1);
  assert.equal(twoBack[0].title, "额度提醒 · 2 个池");
  assert.deepEqual(twoBack[0].quotaPools?.map((p) => p.pool), ["zai", "um-qianwen"]);
});

test("formatInboxQuotaPoolDetail lists pool label, members, deferred count, and reset countdown", () => {
  assert.equal(formatInboxQuotaSummaryTitle(3), "额度提醒 · 3 个池");
  assert.equal(formatInboxQuotaSummaryTitle(1), "额度提醒 · 1 个池");
  assert.equal(formatInboxQuotaSummaryTitle(0), "额度提醒");

  const now = new Date(2026, 11, 28, 18, 0, 0);
  const after = (minutes: number) => new Date(now.getTime() + minutes * 60000).toISOString();
  const zai = {
    pool: "zai",
    label: "智谱 GLM",
    memberCount: 1,
    exhaustedCount: 1,
    deferredCount: 0,
    members: [{ agentId: "c", agentName: "素狸", exhausted: true }],
    resetAt: after(45),
    summary: "",
    updatedAt: "2026-12-28T09:00:00Z",
  };
  const minimax = {
    pool: "mcode:minimax",
    label: "MiniMax 5h 窗口",
    memberCount: 4,
    exhaustedCount: 4,
    deferredCount: 0,
    members: [
      { agentId: "m1", agentName: "墨橘", exhausted: true },
      { agentId: "m2", agentName: "蜜橘", exhausted: true },
      { agentId: "m3", agentName: "青橘", exhausted: true },
      { agentId: "m4", agentName: "浅墨", exhausted: true },
    ],
    resetAt: after(150),
    summary: "",
    updatedAt: "2026-12-28T09:00:00Z",
  };
  const qianwen = {
    pool: "um-qianwen",
    label: "千问 QTP",
    memberCount: 1,
    exhaustedCount: 1,
    deferredCount: 2,
    members: [{ agentId: "a", agentName: "云墨", exhausted: true }],
    resetAt: new Date(2027, 0, 18, 23, 59, 0).toISOString(),
    summary: "",
    updatedAt: "2026-12-28T10:00:00Z",
  };
  const recovered = {
    pool: "other",
    label: "其他池",
    memberCount: 2,
    exhaustedCount: 0,
    deferredCount: 1,
    members: [],
    summary: "",
    updatedAt: "2026-12-28T10:00:00Z",
  };

  const unnamed = {
    pool: "unnamed",
    label: "无名单池",
    memberCount: 2,
    exhaustedCount: 2,
    deferredCount: 0,
    members: [],
    resetAt: after(45),
    summary: "",
    updatedAt: "2026-12-28T09:00:00Z",
  };

  assert.equal(formatInboxQuotaPoolDetail(zai, now), "智谱 GLM：素狸 · 45m");
  assert.equal(
    formatInboxQuotaPoolDetail(minimax, now),
    "MiniMax 5h 窗口：墨橘/蜜橘/青橘/浅墨 · 2.5h",
  );
  assert.equal(
    formatInboxQuotaPoolDetail(qianwen, now),
    "千问 QTP：云墨 · 2 项顺延 · 21d",
  );
  assert.equal(formatInboxQuotaPoolDetail(unnamed, now), "无名单池：2/2 · 45m");
  assert.equal(formatInboxQuotaPoolDetail(recovered, now), "其他池：已恢复 · 1 项顺延");

  assert.equal(formatInboxQuotaResetCountdown(after(0.5), now), "1m");
  assert.equal(formatInboxQuotaResetCountdown(after(59), now), "59m");
  assert.equal(formatInboxQuotaResetCountdown(after(61), now), "1h");
  assert.equal(formatInboxQuotaResetCountdown(after(90), now), "1.5h");
  assert.equal(formatInboxQuotaResetCountdown(after(6 * 60), now), "6h");
  assert.equal(formatInboxQuotaResetCountdown(after(23 * 60 + 59), now), "23h");
  assert.equal(formatInboxQuotaResetCountdown(after(24 * 60), now), "1d");
  assert.equal(formatInboxQuotaResetCountdown(after(72 * 60), now), "3d");
  assert.equal(formatInboxQuotaResetCountdown(after(-1), now), "");
  assert.equal(formatInboxQuotaResetCountdown(undefined, now), "");
  assert.equal(formatInboxQuotaResetCountdown("not-a-date", now), "");
});

test("pure quota status cards stay listed but do not keep unread badges lit", () => {
  const purePool = {
    pool: "zai",
    label: "智谱 GLM",
    memberCount: 1,
    exhaustedCount: 1,
    deferredCount: 0,
    members: [{ agentId: "c", agentName: "素狸", exhausted: true }],
    summary: "1/1 位成员额度耗尽",
    updatedAt: "2026-12-28T09:00:00Z",
  };
  const deferredPool = {
    pool: "um-qianwen",
    label: "千问 QTP",
    memberCount: 2,
    exhaustedCount: 2,
    deferredCount: 1,
    members: [
      { agentId: "a", agentName: "云墨", exhausted: true },
      { agentId: "b", agentName: "银珀", exhausted: true },
    ],
    summary: "2/2 位成员额度耗尽 · 1 项任务已顺延自动送达",
    topicId: "t-quota",
    updatedAt: "2026-12-28T10:00:00Z",
  };

  const entries = buildInboxPendingEntries([], [], [purePool, deferredPool]);
  assert.deepEqual(entries.map((e) => e.key), ["quota:summary"]);
  assert.equal(countUnreadBadgeTopics([], [], { quotaPools: [purePool] }), 0);
  assert.equal(countUnreadBadgeTopics([], [], { quotaPools: [deferredPool] }), 1);
  assert.equal(countUnreadBadgeTopics([], [], { quotaPools: [purePool, deferredPool] }), 1);
});

test("resolveTopicAttentionTargets prioritizes newest pending approvals, attentionMessageId, and timeline fallbacks", () => {
  const tpNeeds = makeTopic({ id: "t-1", status: "needs_reply", needsReplyNote: "待拍板", attentionMessageId: "msg-ping-1" });
  const pending = [
    makeApproval({ id: "a-old", topicId: "t-1", cardMessageId: "msg-card-old", createdAt: "2026-12-22T09:00:00Z" }),
    makeApproval({ id: "a-new", topicId: "t-1", cardMessageId: "msg-card-new", createdAt: "2026-12-22T10:00:00Z" }),
    makeApproval({ id: "a-other", topicId: "t-other", cardMessageId: "msg-card-other", createdAt: "2026-12-22T11:00:00Z" }),
  ];
  assert.deepEqual(resolveTopicAttentionTargets(tpNeeds, pending), ["msg-card-new", "msg-card-old", "msg-ping-1"]);
  assert.equal(resolveTopicPrimaryAttentionMessageId(tpNeeds, pending), "msg-card-new");

  // Error topic ignores DM errors and unrelated approvals; unexpected interruption resolves interrupted msg.
  const tpErr = makeTopic({ id: "t-1", status: "error", attentionMessageId: "msg-err-2" });
  const msgs = [
    makeMessage({ id: "msg-err-1", topicId: "t-1", seq: 1, status: "error" }),
    makeMessage({ id: "msg-dm-err", topicId: "t-1", seq: 2, channel: "dm", status: "error" }),
    makeMessage({ id: "msg-err-2", topicId: "t-1", seq: 3, status: "error" }),
  ];
  assert.deepEqual(resolveTopicAttentionTargets(tpErr, pending, msgs), ["msg-err-2", "msg-err-1"]);

  // DM error summary with attentionAt and empty attentionMessageId must not jump to older public errors.
  const tpDMErr = makeTopic({ id: "t-1", status: "error", attentionAt: "2026-12-22T10:05:00Z" });
  assert.deepEqual(resolveTopicAttentionTargets(tpDMErr, pending, msgs), []);

  const tpInt = makeTopic({ id: "t-int", status: "error", statusNote: "上次运行意外中断" });
  assert.deepEqual(
    resolveTopicAttentionTargets(tpInt, [], [makeMessage({ id: "m-int-1", topicId: "t-int", seq: 2, status: "interrupted" })]),
    ["m-int-1"],
  );

  // Needs-reply without attentionMessageId falls back to pingReason; archived yields empty.
  const tpFallback = makeTopic({ id: "t-2", status: "needs_reply", needsReplyNote: "@了你" });
  assert.deepEqual(
    resolveTopicAttentionTargets(tpFallback, [], [makeMessage({ id: "m2", topicId: "t-2", seq: 2, pingReason: "请拍板" })]),
    ["m2"],
  );
  assert.deepEqual(resolveTopicAttentionTargets(makeTopic({ id: "t-1", status: "needs_reply", archived: true }), pending, msgs), []);
});

test("countUnreadBadgeTopics, topicNeedsReadSync, and formatDocumentTitleWithBadge contracts", () => {
  const approvals = [
    makeApproval({ id: "apr-1", topicId: "t-1" }),
    makeApproval({ id: "apr-2", topicId: "t-1", kind: "decision" }),
    makeApproval({ id: "apr-3", topicId: "t-2", status: "approved" }),
  ];
  const topics = [
    makeTopic({ id: "t-1", status: "needs_reply", unreadCount: 4 }),
    makeTopic({ id: "t-2", status: "idle", unreadCount: 3 }),
    makeTopic({ id: "t-3", status: "error", unreadCount: 0 }),
    makeTopic({ id: "t-4", status: "needs_reply", unreadCount: 0 }),
    makeTopic({ id: "t-5", status: "idle", archived: true, unreadCount: 9 }),
    makeTopic({ id: "t-6", status: "idle", unreadCount: 0 }),
  ];
  assert.equal(countUnreadBadgeTopics(approvals, topics), 4);
  // Active viewed topic skips plain unread (t-2) but keeps explicit inbox attention (t-1).
  assert.equal(countUnreadBadgeTopics(approvals, topics, { activeViewedTopicId: "t-2" }), 3);
  assert.equal(countUnreadBadgeTopics(approvals, topics, { activeViewedTopicId: "t-1" }), 4);

  // Cat-group attention counts when not actively viewed and clears when viewed.
  const grpPing = makeTopic({ id: "g1", externalKey: "clowder:group:g1", status: "needs_reply", unreadCount: 0 });
  const grpErr = makeTopic({ id: "g2", externalKey: "clowder:group:g2", status: "error", unreadCount: 0 });
  assert.equal(countUnreadBadgeTopics([], [grpPing, grpErr]), 2);
  assert.equal(countUnreadBadgeTopics([], [grpPing, grpErr], { activeViewedTopicId: "g1" }), 1);

  assert.equal(topicNeedsReadSync(null), false);
  assert.equal(topicNeedsReadSync(makeTopic({ unreadCount: 2, archived: true })), false);
  assert.equal(topicNeedsReadSync(makeTopic({ unreadCount: 0, status: "needs_reply" })), false);
  assert.equal(topicNeedsReadSync(grpPing), true);
  assert.equal(topicNeedsReadSync(makeTopic({ unreadCount: 0, status: "idle", needsReplyNote: "ping", externalKey: "clowder:friend:d1" })), true);

  assert.equal(formatDocumentTitleWithBadge(0), "Clowder AI");
  assert.equal(formatDocumentTitleWithBadge(Number.NaN), "Clowder AI");
  assert.equal(formatDocumentTitleWithBadge(100), "(99+) Clowder AI");
  assert.equal(formatDocumentTitleWithBadge(3, "猫咖 · Clowder"), "(3) 猫咖 · Clowder");
});

test("guard: document.title writes stay confined to useDesktopWindowAndBadges.ts", () => {
  const srcRoot = path.resolve(import.meta.dirname, "../src");
  const writers: string[] = [];

  const walk = (dir: string) => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const fullPath = path.join(dir, entry.name);
      if (entry.isDirectory()) {
        walk(fullPath);
        continue;
      }
      if (!entry.name.endsWith(".ts") && !entry.name.endsWith(".tsx")) continue;
      const content = fs.readFileSync(fullPath, "utf8");
      const matches = content.match(/\bdocument\.title\s*=/g);
      if (matches) {
        const rel = path.relative(srcRoot, fullPath).replaceAll(path.sep, "/");
        for (let i = 0; i < matches.length; i++) writers.push(rel);
      }
    }
  };

  walk(srcRoot);
  assert.deepEqual(writers, ["hooks/useDesktopWindowAndBadges.ts"]);

  const hookSource = fs.readFileSync(
    path.join(srcRoot, "hooks/useDesktopWindowAndBadges.ts"),
    "utf8",
  );
  assert.match(
    hookSource,
    /document\.title\s*=\s*formatDocumentTitleWithBadge\(unreadBadgeCount,\s*brandTitle\)/,
  );
});

test("desktopBridge supportsBadge bootstrap flag and POST /badge payload", async (t) => {
  const payload = Buffer.from(
    JSON.stringify({
      bridgeUrl: "http://127.0.0.1:49211",
      token: "tok_badge",
      platform: "darwin",
      canOpenSettings: true,
      supportsBadge: true,
    }),
    "utf8",
  ).toString("base64url");

  const parsed = parseDesktopBridgeHash(`#__clowder_desktop=${payload}`);
  assert.equal(parsed?.supportsBadge, true);

  setDesktopBridgeForTest(parsed);
  t.after(() => setDesktopBridgeForTest(null));
  const calls: Array<{ url: string; method?: string; body?: string; token?: string }> = [];
  t.mock.method(globalThis, "fetch", async (input: RequestInfo | URL, init?: RequestInit) => {
    const hdrs = (init?.headers ?? {}) as Record<string, string>;
    calls.push({
      url: String(input),
      method: init?.method,
      body: typeof init?.body === "string" ? init.body : undefined,
      token: hdrs["X-Clowder-Desktop-Token"],
    });
    return Response.json({ ok: true, count: 8, label: "8" });
  });

  assert.equal(await setDesktopBadgeCount(8.9), true);
  assert.equal(await setDesktopBadgeCount(-4), true);
  assert.equal(calls[0].url, "http://127.0.0.1:49211/badge");
  assert.equal(calls[0].token, "tok_badge");
  assert.equal(calls[0].body, JSON.stringify({ count: 8 }));
  assert.equal(calls[1].body, JSON.stringify({ count: 0 }));
});
