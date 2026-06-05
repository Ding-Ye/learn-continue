// Source: core/autocomplete/CompletionProvider.ts  (continuedev/continue @ cb273098d968906d25ee737b454f0b5f13ea2482)
// Permalink: https://github.com/continuedev/continue/blob/cb273098d968906d25ee737b454f0b5f13ea2482/core/autocomplete/CompletionProvider.ts
//
// License: Apache-2.0 © Continue Dev, Inc.
// Reproduced here under Apache-2.0 for study. This is an abbreviated, annotated
// excerpt — comments and elisions are added for teaching; see the permalink for
// the verbatim source.
//
// ---------------------------------------------------------------------------
// WHAT THIS SHOWS
// ---------------------------------------------------------------------------
// Tab autocomplete is fill-in-the-middle (FIM), not chat. provideInlineCompletionItems
// is the orchestrator: prepare the (lightweight) LLM, render a prompt that frames
// the file's prefix AND suffix, stream the completion, then POST-PROCESS the raw
// infill before it can be inserted. Our Go s08 collapses this to four pure pieces:
// extractPrefixSuffix (the cursor split that renderPromptWithTokenLimit does via
// constructInitialPrefixSuffix), buildFimPrompt (the AutocompleteTemplate token
// frame), FimProvider.FIM (BaseLLM.streamFim), and postProcess (postprocessCompletion
// + the stream filters). Everything else here — debouncer, LRU cache, snippet
// retrieval, bracket service, logging — is optimization around that core.

// =====================  core/autocomplete/CompletionProvider.ts  L210-L267  ===
// The heart of provideInlineCompletionItems: render the FIM prompt (prefix +
// suffix), stream the completion, then post-process. (Setup above L150-209:
// _prepareLlm, debounce, HelperVars.create, snippet gathering — all elided.)
const { prompt, prefix, suffix, completionOptions } =
  renderPromptWithTokenLimit({          // ← our buildFimPrompt + the cursor split.
    snippetPayload,                       //   renderPrompt internally calls
    workspaceDirs,                        //   constructInitialPrefixSuffix (the
    helper,                               //   getRangeInString cut we inline as
    llm,                                  //   extractPrefixSuffix).
  });

// Completion
let completion: string | undefined = "";
const cache = await this.getCache();
const cachedCompletion = helper.options.useCache  // ← we drop the cache entirely
  ? await cache.get(helper.prunedPrefix)          //   (a perf layer, not the idea).
  : undefined;
let cacheHit = false;
if (cachedCompletion) {
  cacheHit = true;
  completion = cachedCompletion;
} else {
  const multiline =
    !helper.options.transform || shouldCompleteMultiline(helper);

  // streamCompletionWithFilters wraps BaseLLM.streamFim (or streamComplete) and
  // pipes the deltas through stream transforms (stopAtLines, bracket filter…).
  // Our FimProvider.FIM returns the whole string; postProcess folds the filters.
  const completionStream =
    this.completionStreamer.streamCompletionWithFilters(
      token, llm, prefix, suffix, prompt, multiline, completionOptions, helper,
    );

  for await (const update of completionStream) {  // ← stream → our single string
    completion += update;
  }

  if (token.aborted) {                             // ← don't postprocess if aborted
    return undefined;                              //   (our ctx.Err() check)
  }

  // THE CLEANUP STEP — see the postprocessCompletion excerpt below. This is what
  // turns a noisy infill into a safe insertion (our postProcess).
  const processedCompletion = helper.options.transform
    ? postprocessCompletion({
        completion,
        prefix: helper.prunedPrefix,
        suffix: helper.prunedSuffix,            // ← suffix passed in so cleanup can
        llm,                                    //   de-dup against what follows
      })
    : completion;

  completion = processedCompletion;
}

if (!completion) {       // ← empty completion → no suggestion (our "" return)
  return undefined;
}
// =====================  end CompletionProvider excerpt  =====================

// ---------------------------------------------------------------------------
// THE FIM TOKEN FRAME  (core/autocomplete/templating/AutocompleteTemplate.ts L38-65)
// ---------------------------------------------------------------------------
// Each FIM model has its own sentinel tokens. buildFimPrompt copies these two
// shapes verbatim (the bare <fim_*> form and the pipe-wrapped <|fim_*|> form).
// The template string is the wire format; the `stop` list is what ends a
// completion (our fimStopTokens + stopAtBracket).
//
//   const stableCodeFimTemplate = {                       // StarCoder2 / StableCode
//     template: "<fim_prefix>{{{prefix}}}<fim_suffix>{{{suffix}}}<fim_middle>",
//     completionOptions: { stop: ["<fim_prefix>","<fim_suffix>","<fim_middle>",
//                                 "<file_sep>","<|endoftext|>","</fim_middle>"] },
//   };
//   const qwenCoderFimTemplate = {                        // Codestral / Qwen-Coder
//     template: "<|fim_prefix|>{{{prefix}}}<|fim_suffix|>{{{suffix}}}<|fim_middle|>",
//     completionOptions: { stop: ["<|fim_prefix|>","<|fim_middle|>","<|fim_suffix|>",
//                                 "<|fim_pad|>"] },
//   };

// ---------------------------------------------------------------------------
// THE CLEANUP  (core/autocomplete/postprocessing/index.ts L92-200) — our postProcess
// ---------------------------------------------------------------------------
// postprocessCompletion is a guard chain: reject blanks/whitespace, reject a
// repeat of the line above, reject extreme repetition, then per-model fixups
// (codestral leading space, gemini <|file_separator|>, granite prefix echo…),
// then strip leading-space duplication and markdown backticks. Our postProcess
// keeps the universal moves (strip stop tokens, stop at bracket, trim suffix
// overlap, reject blank) and drops the per-model branches.
//
//   export function postprocessCompletion({ completion, llm, prefix, suffix }) {
//     if (isBlank(completion)) return undefined;            // ← our blank check
//     if (isOnlyWhitespace(completion)) return undefined;   // ← our blank check
//     if (rewritesLineAbove(completion, prefix)) return undefined;
//     if (isExtremeRepetition(completion)) return undefined;
//     // ... per-model fixups elided (codestral / qwen3 / granite / gemini) ...
//     if (prefix.endsWith(" ") && completion.startsWith(" "))
//       completion = completion.slice(1);                   // ← de-dup prefix space
//     completion = removeBackticks(completion);             // strip ``` fences
//     return completion;
//   }
//
// The stop-at-bracket / stop-at-similar-line truncation lives in the stream
// transforms (core/autocomplete/filtering/streamTransforms/lineStream.ts) that
// streamCompletionWithFilters applies BEFORE postprocessCompletion sees the text;
// our stopAtBracket + trimSuffixOverlap fold both into the same pass.

// ---------------------------------------------------------------------------
// THE MODEL CALL  (core/llm/index.ts L607-660) — our FimProvider.FIM
// ---------------------------------------------------------------------------
// streamFim is the FIM-specific sibling of streamChat: same provider, different
// endpoint. It takes (prefix, suffix), logs "Prefix: …\nSuffix: …", and yields
// the model's deltas. Concrete providers implement _streamFim (Codestral,
// StarCoder2 via OpenAI legacy completions). Our FimProvider.FIM is this method,
// minus streaming and logging.
//
//   async *streamFim(prefix, suffix, signal, options) {
//     const fimLog = `Prefix: ${prefix}\nSuffix: ${suffix}`;
//     let completion = "";
//     for await (const chunk of this._streamFim(prefix, suffix, signal, opts)) {
//       completion += chunk;
//       yield chunk;                       // ← our buffered FimResult.Completion
//     }
//     return { prompt: fimLog, completion, completionOptions };
//   }

// ---------------------------------------------------------------------------
// READING MAP  (follow the real source in this order)
// ---------------------------------------------------------------------------
// 1. core/autocomplete/CompletionProvider.ts → provideInlineCompletionItems (L150)
//      — this excerpt: prepare LLM → render prompt → stream → postprocess.
// 2. core/autocomplete/templating/constructPrefixSuffix.ts → constructInitialPrefixSuffix
//      (L12) — the cursor split our extractPrefixSuffix ports (getRangeInString).
//      Then templating/AutocompleteTemplate.ts (L38) for the FIM token frames.
// 3. core/llm/index.ts → streamFim (L607) — the model call; then a concrete
//      provider's _streamFim for the actual endpoint.
// 4. core/autocomplete/postprocessing/index.ts → postprocessCompletion (L92)
//      — the cleanup guard chain; and filtering/streamTransforms/lineStream.ts
//      for the stop-at-bracket / stop-at-similar-line truncation our postProcess
//      folds in.
//
// That trace is the real-source map for s08 (the first non-chat LLM mode, after
// the chat providers of s01/s02).
