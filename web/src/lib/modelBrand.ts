/** Pure model-vendor detection for avatar corner badges (no React/assets). */
export type ModelBrand =
  | "claude"
  | "openai"
  | "gemini"
  | "deepseek"
  | "glm"
  | "qwen"
  | "minimax"
  | "kimi"
  | "hunyuan"
  | "grok";

export type AvatarCornerBrand = ModelBrand | "qoder" | "codebuddy" | "harness";

/** Order matters: check specific vendor tokens before broader families. */
const MODEL_BRAND_RULES: ReadonlyArray<readonly [ModelBrand, RegExp]> = [
  ["deepseek", /deepseek|^dfmodel/], // ^dfmodel = Qoder short name for DeepSeek-Flash
  ["glm", /glm|zhipu/],
  ["qwen", /qwen|qianwen|^q(f)?model/], // ^q(f)?model = Qoder CN short-name family, all Qwen: qfmodel=Qwen3.8-Flash, qmodel_latest=Qwen4-Max, qmodel_38max=Qwen3.8-Max
  ["minimax", /minimax|abab/],
  ["kimi", /kimi|moonshot|^kmodel/], // ^kmodel = Qoder short name for Kimi
  ["hunyuan", /hunyuan|^hy[0-9.]/],
  ["claude", /claude|anthropic/],
  ["gemini", /gemini/],
  ["openai", /gpt|^o[134](?:-|$)/],
  ["grok", /grok/],
];

/**
 * Last model segment from provider-prefixed ids:
 * `custom_provider:provider-bf746e/qwen4-max` -> `qwen4-max`,
 * `minimax/MiniMax-M3#none-thinking` -> `minimax-m3`.
 */
export function modelNameSegment(model?: string): string {
  const raw = (model ?? "").trim().toLowerCase();
  if (!raw) return "";
  const tail = raw.slice(raw.lastIndexOf("/") + 1);
  const hashAt = tail.indexOf("#");
  return (hashAt >= 0 ? tail.slice(0, hashAt) : tail).trim();
}

export function resolveModelBrand(model?: string): ModelBrand | null {
  const segment = modelNameSegment(model);
  if (!segment) return null;
  for (const [brand, pattern] of MODEL_BRAND_RULES) {
    if (pattern.test(segment)) return brand;
  }
  return null;
}

/** Model vendor wins; unknown models fall back to the CLI channel brand. */
export function resolveAvatarCornerBrand(adapter?: string, model?: string): AvatarCornerBrand {
  const brand = resolveModelBrand(model);
  if (brand) return brand;
  const channel = (adapter ?? "").trim().toLowerCase();
  if (channel === "qoder" || channel === "qoder-cn") return "qoder";
  if (channel === "codebuddy") return "codebuddy";
  if (channel === "gpt-pro") return "openai";
  return "harness";
}
