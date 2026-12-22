// Run with node --test tests/analytics.test.cjs. No npm dependencies.
const { readFileSync } = require("node:fs");
const { test } = require("node:test");
const assert = require("node:assert/strict");
const html = readFileSync(__dirname + "/../web/report.html", "utf8");
const analyze = require("node:vm").runInNewContext(
  "(" +
    html
      .slice(
        html.indexOf("function analyze(spans)"),
        html.indexOf("const { agents, spikes, points, cachedOf } = analyze(all)"),
      )
      .trim() +
    ")",
);
function spans(prompts) {
  return prompts.map((Prompt, i) => ({
    ID: i + 1,
    Parent: 0,
    Start: i * 10,
    End: i * 10 + 5,
    Kind: "ChatModel",
    Name: "Test",
    Prompt,
    Completion: 10,
    Tokens: Prompt + 10,
  }));
}
const base = [100, 200, 300, 400, 500, 600];
test("a single jump produces a single flag with baseline and threshold", () => {
  const a = analyze(spans([...base, 8600, 8700, 8800]));
  assert.equal(a.spikes.size, 1);
  assert.equal(a.spikes.get(7).delta, 8000);
  assert.equal(a.spikes.get(7).typical, 100);
  assert.equal(a.spikes.get(7).threshold, 2048);
});
test("short traces, ordinary variation and modest relative changes stay quiet", () => {
  for (const values of [
    [20, 10000],
    [...base, 2600],
    [...base.map((n) => n + 40000), 45000],
    [100, 1100, 1200, 2100, 2300, 2900, 6200],
    Array.from({ length: 120 }, (_, i) => 1000 + i * 3500),
  ]) {
    assert.equal(analyze(spans(values)).spikes.size, 0);
  }
});
test("do not bridge resets, failed calls, missing data, overlap or model changes", () => {
  for (const patch of [
    { Prompt: 0 },
    { Prompt: 20 },
    { Error: "failed" },
    { End: 0 },
    { End: 61 },
    { Name: "Other" },
  ]) {
    const s = spans([...base, 10000]);
    Object.assign(s[5], patch);
    assert.equal(analyze(s).spikes.size, 0);
  }
});
test("parallel invocations of the same agent stay independent", () => {
  const nodes = [1, 2].map((ID) => ({
    Kind: "Agent",
    Name: "Worker",
    ID,
    Parent: 0,
  }));
  for (const s of spans([...base, 9000])) {
    for (const parent of [1, 2])
      nodes.push({
        ...s,
        ID: nodes.length + 1,
        Parent: parent,
        Prompt: parent === 1 ? s.Prompt : 50000 + s.ID,
      });
  }
  const a = analyze(nodes);
  assert.equal(a.agents[0].alerts.length, 1);
  assert.equal(a.agents[1].alerts.length, 0);
  assert.equal(a.agents[1].peak, 50007);
});
test("nested tools and tokens are attributed once", () => {
  const a = analyze([
    { ID: 1, Parent: 0, Kind: "Agent" },
    { ID: 2, Parent: 1, Kind: "Tool" },
    { ID: 3, Parent: 2, Kind: "Agent" },
    { ...spans([400])[0], Parent: 3, ID: 4, Cached: 128 },
  ]);
  assert.equal(a.agents[0].total, 0);
  assert.equal(a.agents[0].tools.length, 1);
  assert.equal(a.agents[1].total, 410);
  assert.equal(a.agents[0].cached, 0);
  assert.equal(a.agents[1].cached, 128);
  assert.equal(a.agents[1].input, 400);
  assert.equal(a.agents[1].output, 10);
});

const flowPlan = require("node:vm").runInNewContext(
  "(" +
    html
      .slice(
        html.indexOf("function flowPlan(roots, children)"),
        html.indexOf("let execution ="),
      )
      .trim() +
    ")",
);
test("execution flow preserves each repeated call and its arguments in chronological order", () => {
  const calls = Array.from({ length: 1000 }, (_, i) => ({
    ID: i + 2,
    Name: "lookup",
    Kind: "Tool",
    Start: i,
    End: i + 1,
    Input: { page: i },
  }));
  const plan = flowPlan([{ ID: 1 }], new Map([[1, calls.reverse()]]));
  assert.equal(plan.width, 1001);
  assert.equal(plan.height, 1);
  assert.equal(plan.nodes[1000].s.Input.page, 999);
  assert.equal(plan.nodes[1].s.Input.page, 0);
  assert.equal(plan.links.length, 1000);
});
test("parallel subtrees join before the next call and separate runs have no cross edges", () => {
  const p = flowPlan(
    [{ ID: 1 }, { ID: 7 }],
    new Map([
      [
        1,
        [
          { ID: 2, Start: 1, End: 10 },
          { ID: 3, Start: 2, End: 7 },
          { ID: 6, Start: 11, End: 15 },
        ],
      ],
      [
        2,
        [
          { ID: 4, Start: 2, End: 4 },
          { ID: 5, Start: 5, End: 8 },
        ],
      ],
    ]),
  );
  const at = (id) => p.nodes.find((n) => n.s.ID === id);
  assert.equal(at(2).col, at(3).col);
  assert.notEqual(at(2).row, at(3).row);
  assert.equal(at(6).col, at(5).col + 1);
  assert.equal(p.links.find((l) => l.entries[0].s.ID === 6).exits.length, 2);
  assert.ok(p.links.every((l) => ![...l.exits, ...l.entries].includes(at(7))));
});

const concurrency = require("node:vm").runInNewContext(
  "(" + html.slice(html.indexOf("function concurrency("), html.indexOf("let loadSeries;")) + ")",
);
test("concurrency measures overlap, ignores missing ends and preserves short peaks", () => {
  const call = (Start, End) => ({ Kind: "ChatModel", Start, End });
  const result = concurrency([
    call(0, 4), call(4, 8), { ...call(5, 5.25), Error: "failed" },
    call(5, 5), call(1, 0), { Kind: "Tool", Start: 0, End: 10 },
  ], 10, 2);
  assert.deepEqual([...result.counts], [1, 2]);
  assert.equal(result.times[result.first], 5);
  assert.equal(result.peak, 2);
  assert.equal(result.parallel, 0.25);
  assert.equal(result.mean, 0.825);
  assert.equal(result.missing, 1);
  assert.equal(concurrency([], 0).mean, 0);
});

const { currentInput, messageCards } = require("node:vm").runInNewContext(
  html.slice(html.indexOf("const json = (v)"), html.indexOf("function details()")) +
    "({currentInput, messageCards})",
  { esc: (s) => String(s).replaceAll("<", "&lt;") },
);
test("model details keep only the latest input or the final batch of tool results", () => {
  const messages = [{ role: "system" }, { role: "user" }];
  assert.deepEqual(currentInput(messages).visible, messages.slice(1));
  messages.push({ role: "assistant" }, { role: "tool" }, { role: "tool" });
  assert.equal(currentInput(messages).hidden, 3);
  assert.deepEqual(currentInput(messages).visible, messages.slice(3));
  assert.equal(currentInput("plain").visible, "plain");
});
test("model cards escape text, parse tool arguments and omit response metadata", () => {
  const cards = messageCards([
    { role: "user", content: "", user_input_multi_content: [{ text: "<img>" }] },
    { role: "assistant", tool_calls: [{ function: { name: "lookup", arguments: '{"q":1}' } }],
      response_meta: { extra: "internal" } },
    { role: "tool", tool_name: "lookup", content: "{invalid" },
  ]);
  assert.match(cards, /&lt;img>/);
  assert.match(cards, /Tool call.*lookup/);
  assert.match(cards, /class="key">"q"/);
  assert.match(cards, /\{invalid/);
  assert.doesNotMatch(cards, /internal|<img>/);
});

test("compact inputs expand lazily and export as ordinary arrays after summarization", () => {
  const attachInputs = require("node:vm").runInNewContext(
    "(" + html.slice(html.indexOf("function attachInputs("), html.indexOf("attachInputs(source);")) + ")",
  );
  const messages = ["system", "question", "summary"];
  const trace = {
    Messages: messages,
    Nodes: [
      { Prev: 0, Message: 1 },
      { Prev: 1, Message: 2 },
      { Prev: 1, Message: 3 },
      { Prev: 3, Message: 2 },
    ],
    Spans: [{ History: 2, Input: null }, { History: 4, Input: null }, { Input: "legacy" }],
  };
  attachInputs(trace);
  assert.equal(typeof Object.getOwnPropertyDescriptor(trace.Spans[0], "Input").get, "function");
  assert.deepEqual(JSON.parse(JSON.stringify(trace)), {
    Spans: [
      { Input: ["system", "question"] },
      { Input: ["system", "summary", "question"] },
      { Input: "legacy" },
    ],
  });
});

const spikeEvidence = require("node:vm").runInNewContext(
  "(" + html.slice(html.indexOf("function spikeEvidence("), html.indexOf("function exchange(g, p)")) + ")",
  { TextEncoder },
);
const previousCall = {
  Completion: 11460,
  Output: { response_meta: { usage: { completion_token_details: { reasoning_tokens: 11095 } } } },
};
test("spike diagnostics separate carried reasoning, text, calls and tool results", () => {
  const result = spikeEvidence(previousCall, [
    { role: "assistant", content: "ok", reasoning_content: "я".repeat(5000), tool_calls: [{ id: "1" }] },
    { role: "tool", tool_name: "lookup", content: "small" },
  ]);
  assert.equal(result.output, 11460);
  assert.equal(result.reasoning, 11095);
  assert.equal(result.largest.kind, "reasoning");
  assert.equal(result.largest.bytes, 10000);
  assert.equal(result.parts.map((p) => p.kind).join(), "reasoning,text,calls,tool");
});
test("generation usage alone is never counted as added input", () => {
  const result = spikeEvidence(previousCall, [
    { role: "assistant", content: "", response_meta: previousCall.Output.response_meta },
    { role: "tool", content: "ok" },
  ]);
  assert.equal(result.parts.length, 1);
  assert.equal(result.largest.bytes, 2);
  assert.equal(spikeEvidence(previousCall, null).largest, null);
  assert.equal(spikeEvidence({ Reasoning: 300 }, []).reasoning, 300);
});
