// F003 D9: usage-monitor 镜像卡（含 zai 兜底槽）的品牌 id 映射。
// 纯数据模块：不 import React 与资产，便于 node --test 直接测。
// 只覆盖「现在没有品牌图」的 7 张卡；未知 id 返回 null，调用方走现有中性兜底字形。
const QUOTA_BRAND_IDS: Record<string, string> = {
  zai: "glm",
  "um-qianwen": "qianwen",
  "um-qoder": "qoder",
  "um-qoder-intl": "qoder",
  "um-codebuddy": "codebuddy",
  "um-trae": "trae",
  "um-volcengine": "volcengine",
};

export function quotaBrandId(provider: string): string | null {
  const key = (provider || "").trim().toLowerCase();
  return Object.prototype.hasOwnProperty.call(QUOTA_BRAND_IDS, key)
    ? QUOTA_BRAND_IDS[key]
    : null;
}
