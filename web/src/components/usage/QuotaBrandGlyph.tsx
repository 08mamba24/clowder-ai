import type { CSSProperties } from "react";
import codebuddyIcon from "../../assets/agent-icons/codebuddy-color.svg";
import qianwenIcon from "../../assets/agent-icons/qianwen.svg";
import qoderIcon from "../../assets/agent-icons/qoder-color.svg";
import traeIcon from "../../assets/agent-icons/trae.svg";
import volcengineIcon from "../../assets/agent-icons/volcengine-color.png";
import zaiIcon from "../../assets/agent-icons/zai-color.svg";

// F003 D9 退路实现：health 门禁的跨模块耦合水位拦下了
// components/usage -> components/library 的引用，按 D9 预案退回
// usage 模块内自持渲染。沿用 AGENT_BRAND_ICONS 的同一套实现方式：
// 彩色官方原图 <img> 直接贴；单色 mask-image + currentColor 跟随主题
// 文字色（内联样式自包含，不依赖 Library 模块的 CSS 加载时序）。
// 资产单源：qianwen/trae/qoder/volcengine 仅此处引用，
// codebuddy 复用 agent-icons/ 现有 codebuddy-color.svg 同一文件，
// zai 复用 agent-icons/zai-color.svg 同一文件（头像角标、额度卡、
// 供应商选择器三处共用同一 Z 标记），
// 不覆盖、不复制资产；brand id -> 资产的权威表仍在 LibraryAgentIcons。

interface QuotaBrandEntry {
  src: string;
  mono?: boolean;
}

// key 是额度卡 ProviderID（usage-monitor 镜像 id），与 quotaBrandId 同源。
const QUOTA_BRAND_SPECS: Record<string, QuotaBrandEntry> = {
  zai: { src: zaiIcon },
  "um-qianwen": { src: qianwenIcon, mono: true },
  "um-qoder": { src: qoderIcon },
  "um-qoder-intl": { src: qoderIcon },
  "um-codebuddy": { src: codebuddyIcon },
  "um-trae": { src: traeIcon, mono: true },
  "um-volcengine": { src: volcengineIcon },
};

export function QuotaBrandGlyph({ provider, size = 18 }: { provider: string; size?: number }) {
  const spec = QUOTA_BRAND_SPECS[(provider || "").trim().toLowerCase()];
  if (!spec) return null;
  if (spec.mono) {
    const maskStyle: CSSProperties = {
      width: size,
      height: size,
      display: "inline-block",
      backgroundColor: "currentColor",
      maskImage: `url("${spec.src}")`,
      WebkitMaskImage: `url("${spec.src}")`,
      maskSize: "100% 100%",
      WebkitMaskSize: "100% 100%",
      maskRepeat: "no-repeat",
      WebkitMaskRepeat: "no-repeat",
    };
    return <span style={maskStyle} aria-hidden="true" />;
  }
  return (
    <span style={{ width: size, height: size, display: "inline-block" }} aria-hidden="true">
      <img src={spec.src} alt="" width={size} height={size} draggable={false} />
    </span>
  );
}
