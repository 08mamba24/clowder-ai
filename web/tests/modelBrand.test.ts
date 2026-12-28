import assert from "node:assert/strict";
import test from "node:test";
import { resolveAvatarCornerBrand, resolveModelBrand } from "../src/lib/modelBrand.ts";

const MODEL_CASES: ReadonlyArray<readonly [string, string]> = [
  ["deepseek-v4.1-flash", "deepseek"],
  ["custom_provider:provider-bf746e/deepseek-v4.1-flash-1214", "deepseek"],
  ["minimax/DeepSeek-Flash", "deepseek"],
  ["custom_provider:volcengine-ark/deepseek-v4-1-flash-261214", "deepseek"],
  ["custom_provider:zhipu-ai-coding-plan/glm-5.4", "glm"],
  ["glm-5.3", "glm"],
  ["glm-5.3-flash", "glm"],
  ["zhipuai-coding-plan/glm-5.3", "glm"],
  ["custom_provider:provider-bf746e/qwen4-max", "qwen"],
  ["qfmodel", "qwen"],
  ["qmodel_latest", "qwen"],
  ["qmodel_38max", "qwen"],
  ["minimax/MiniMax-M4", "minimax"],
  ["minimax/MiniMax-M3#none-thinking", "minimax"],
  ["minimax/MiniMax-M3.1-Flash", "minimax"],
  ["kimi-k3.2-flash", "kimi"],
  ["kmodel", "kimi"],
  ["dfmodel", "deepseek"],
  ["hy4flash-free", "hunyuan"],
  ["hy4.1-flash", "hunyuan"],
  ["hy4std", "hunyuan"],
  ["claude-opus-5-5", "claude"],
  ["claude-sonnet-5-5", "claude"],
  ["gemini-4-neon", "gemini"],
  ["gpt-6.2-sol", "openai"],
  ["custom_provider:openai/gpt-6-luna", "openai"],
  ["gpt-6.1-terra", "openai"],
  ["gpt-6.3-astra", "openai"],
  ["grok-4.7", "grok"],
];

test("resolveModelBrand maps real agent model ids to vendor brands", () => {
  for (const [model, expected] of MODEL_CASES) {
    assert.equal(resolveModelBrand(model), expected, model);
  }
  for (const unknown of ["", "   ", "space-bunny", "minimax/space-bunny"]) {
    assert.equal(resolveModelBrand(unknown), null, JSON.stringify(unknown));
  }
});

test("other unknown Qoder short names fall back to the channel Qoder brand", () => {
  for (const model of ["gmodel", "dmodel"]) {
    assert.equal(resolveModelBrand(model), null, model);
    assert.equal(resolveAvatarCornerBrand("qoder-cn", model), "qoder", `qoder-cn ${model}`);
    assert.equal(resolveAvatarCornerBrand("qoder", model), "qoder", `qoder ${model}`);
  }
});

test("resolveAvatarCornerBrand prefers model vendor and falls back to CLI channel brand", () => {
  assert.equal(resolveAvatarCornerBrand("antigravity", "claude-opus-5-5"), "claude");
  assert.equal(resolveAvatarCornerBrand("antigravity", "gemini-4-neon"), "gemini");
  assert.equal(resolveAvatarCornerBrand("mcode", "custom_provider:provider-bf746e/qwen4-max"), "qwen");
  assert.equal(resolveAvatarCornerBrand("codex", "gpt-6.2-sol"), "openai");
  assert.equal(resolveAvatarCornerBrand("codebuddy", "kimi-k3.2-flash"), "kimi");
  for (const model of ["", "space-bunny"]) {
    assert.equal(resolveAvatarCornerBrand("codebuddy", model), "codebuddy", `codebuddy ${model}`);
    assert.equal(resolveAvatarCornerBrand("qoder-cn", model), "qoder", `qoder-cn ${model}`);
    assert.equal(resolveAvatarCornerBrand("qoder", model), "qoder", `qoder ${model}`);
    assert.equal(resolveAvatarCornerBrand("gpt-pro", model), "openai", `gpt-pro ${model}`);
    assert.equal(resolveAvatarCornerBrand("mcode", model), "harness", `mcode ${model}`);
  }
});
