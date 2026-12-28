import assert from "node:assert/strict";
import test from "node:test";
import { quotaBrandId } from "../src/components/usage/quotaBrand.ts";

// F003 测试矩阵 #14：镜像卡品牌映射——7 个接管 id 命中，其余一律 null。
test("quotaBrandId maps the seven takeover ids to brand ids", () => {
  assert.equal(quotaBrandId("zai"), "glm");
  assert.equal(quotaBrandId("um-qianwen"), "qianwen");
  assert.equal(quotaBrandId("um-qoder"), "qoder");
  assert.equal(quotaBrandId("um-qoder-intl"), "qoder");
  assert.equal(quotaBrandId("um-codebuddy"), "codebuddy");
  assert.equal(quotaBrandId("um-trae"), "trae");
  assert.equal(quotaBrandId("um-volcengine"), "volcengine");
});

test("quotaBrandId tolerates case and surrounding whitespace", () => {
  assert.equal(quotaBrandId("  UM-Qoder "), "qoder");
  assert.equal(quotaBrandId("ZAI"), "glm");
});

test("quotaBrandId returns null for native, custom, and unknown ids", () => {
  // 原生卡已有品牌字形（AC-2：不换图标）。
  for (const id of ["codex", "claude", "agy", "antigravity", "gemini", "deepseek", "grok", "kimi", "devin", "google-ai-ultra", "opencode-go"]) {
    assert.equal(quotaBrandId(id), null, id);
  }
  // um-custom 与未知 id 走中性兜底，不猜、不硬贴。
  assert.equal(quotaBrandId("um-custom"), null);
  assert.equal(quotaBrandId("minimax"), null);
  assert.equal(quotaBrandId(""), null);
  assert.equal(quotaBrandId("   "), null);
});
