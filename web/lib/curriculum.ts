// The locked curriculum from the plan. SessionNav and the landing page both
// read from this single source of truth. Slugs match docs/{zh,en}/<slug>.md.
//
// "available: false" means the chapter exists in the curriculum but its
// docs aren't written yet — the link will render but go to a placeholder.

export type ChapterMeta = {
  slug: string;
  num: string; // "s01", "s02", "s_full"
  title: { zh: string; en: string };
  available: boolean;
};

export const CURRICULUM: ChapterMeta[] = [
  {
    slug: "s01-minimum-chat-loop",
    num: "s01",
    title: { zh: "最小聊天循环", en: "Minimum chat loop" },
    available: true,
  },
  {
    slug: "s02-provider-abstraction",
    num: "s02",
    title: { zh: "提供方抽象", en: "Provider abstraction" },
    available: false,
  },
  {
    slug: "s03-config-system",
    num: "s03",
    title: {
      zh: "配置系统与按角色选模型",
      en: "Config system & models-by-role",
    },
    available: false,
  },
  {
    slug: "s04-context-providers",
    num: "s04",
    title: {
      zh: "上下文提供方（@-提及插件）",
      en: "Context providers (@-mention plugins)",
    },
    available: false,
  },
  {
    slug: "s05-codebase-indexing-retrieval",
    num: "s05",
    title: {
      zh: "代码库索引与检索",
      en: "Codebase indexing & retrieval",
    },
    available: false,
  },
  {
    slug: "s06-tool-calling",
    num: "s06",
    title: { zh: "工具调用与执行", en: "Tool calling & execution" },
    available: false,
  },
  {
    slug: "s07-slash-commands",
    num: "s07",
    title: {
      zh: "斜杠命令与提示词组装",
      en: "Slash commands & prompt composition",
    },
    available: false,
  },
  {
    slug: "s08-autocomplete-fim",
    num: "s08",
    title: {
      zh: "自动补全（中间填充）",
      en: "Autocomplete (fill-in-the-middle)",
    },
    available: false,
  },
  {
    slug: "s09-streaming-diff-edit",
    num: "s09",
    title: {
      zh: "流式 diff 与编辑应用",
      en: "Streaming diff & edit apply",
    },
    available: false,
  },
  {
    slug: "s10-mcp-integration",
    num: "s10",
    title: {
      zh: "MCP 集成与工具路由",
      en: "MCP integration & tool routing",
    },
    available: false,
  },
  {
    slug: "s_full-integration",
    num: "s_full",
    title: { zh: "全流程集成体", en: "Full integration" },
    available: false,
  },
  {
    slug: "appendix-a-context-providers-plugin-system",
    num: "A",
    title: {
      zh: "附录A：上下文提供方插件系统",
      en: "Appendix A: context providers as a plugin system",
    },
    available: false,
  },
  {
    slug: "appendix-b-upstream-map",
    num: "B",
    title: {
      zh: "附录B：上游对照表",
      en: "Appendix B: upstream map",
    },
    available: false,
  },
];

export type Locale = "zh" | "en";

export function chapterTitle(c: ChapterMeta, locale: Locale): string {
  return c.title[locale];
}
