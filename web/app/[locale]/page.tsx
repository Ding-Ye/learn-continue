import Link from "next/link";
import { notFound } from "next/navigation";
import { CURRICULUM, chapterTitle, type Locale } from "@/lib/curriculum";

export default async function Landing({
  params,
}: {
  params: Promise<{ locale: string }>;
}) {
  const { locale } = await params;
  if (locale !== "zh" && locale !== "en") notFound();
  const l = locale as Locale;

  const intro = l === "zh" ? INTRO_ZH : INTRO_EN;
  const ctaLabel = l === "zh" ? "从 s01 开始 →" : "Start at s01 →";

  return (
    <article className="prose-doc">
      <h1>learn-continue</h1>
      <p className="text-[var(--fg-muted)]">
        {l === "zh"
          ? "用 Go 渐进式重新实现 Continue 的核心引擎（core/），每章末尾对照上游 TypeScript 源码。"
          : "A progressive Go re-implementation of Continue's core engine (core/) — each chapter ends with a reading of the upstream TypeScript source."}
      </p>

      {intro.map((p, i) => (
        <p key={i}>{p}</p>
      ))}

      <p>
        <Link
          href={`/${l}/s/s01-minimum-chat-loop`}
          className="inline-block mt-2 px-4 py-2 rounded border border-[var(--accent-soft)] hover:border-[var(--accent)]"
        >
          {ctaLabel}
        </Link>
      </p>

      <h2>{l === "zh" ? "课程" : "Curriculum"}</h2>
      <ul>
        {CURRICULUM.map((c) => (
          <li key={c.slug}>
            <span className="font-mono text-[var(--fg-muted)] mr-2">
              {c.num}
            </span>
            {c.available ? (
              <Link href={`/${l}/s/${c.slug}`}>{chapterTitle(c, l)}</Link>
            ) : (
              <span className="text-[var(--fg-muted)]">
                {chapterTitle(c, l)}{" "}
                <span className="text-xs">
                  ({l === "zh" ? "未发布" : "not yet"})
                </span>
              </span>
            )}
          </li>
        ))}
      </ul>
    </article>
  );
}

const INTRO_ZH = [
  "这个仓库的目标不是教你「用」 Continue 这款 IDE 插件，而是教你它的核心引擎（那个被 VS Code 和 JetBrains 共享的 core/ 大脑）是怎么一层层长出来的。",
  "我们从最小的聊天循环起步，每一章只孤立上游 core/ 里的一个机制，用一份可运行的精简 Go 代码重新实现它：聊天循环、提供方抽象、配置系统、上下文提供方（@-提及插件）、代码库索引与检索、工具调用、斜杠命令、自动补全（中间填充）、流式 diff 编辑，直到最进阶的 MCP 集成。每章都是一个自包含的 Go module，看完你会发现这套引擎不再是黑魔法。",
  "Go 实现是教学骨架，Continue 上游是 TypeScript 生产实现。每章末尾的「上游源码阅读」把两边对照起来——你能从 mini 版顺着指针读到 core/ 里真正的源码，最后由 s_full 把所有章节拼成一个端到端的命令行 agent。",
];

const INTRO_EN = [
  "The goal of this repo is not to teach you to *use* Continue the IDE extension — it is to teach you how its core engine (the core/ 'brain' shared by VS Code and JetBrains) grows, one layer at a time.",
  "We start from a minimum chat loop and, chapter by chapter, isolate one mechanism from the upstream core/ tree and re-implement a tiny, runnable Go version: the chat loop, provider abstraction, the config system, context providers (@-mention plugins), codebase indexing & retrieval, tool calling, slash commands, autocomplete (fill-in-the-middle), and streaming diff edits — up to the most advanced topic, MCP integration. Each chapter is a self-contained Go module, and by the end the engine stops being black magic.",
  "Go is the teaching skeleton; the upstream TypeScript is the production implementation. The 'Upstream Source Reading' section at the end of every chapter bridges them — you can follow the pointers from the mini version straight into the real core/ code, and the final s_full chapter wires every chapter into one end-to-end command-line agent.",
];
