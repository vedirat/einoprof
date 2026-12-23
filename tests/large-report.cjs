// Optional browser stress test. Requires Playwright with Chromium.
// Run from the repository root: node tests/large-report.cjs
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { pathToFileURL } = require("node:url");
const os = require("node:os");
const dir = fs.mkdtempSync(path.join(os.tmpdir(), "einoprof-"));
const template = fs
  .readFileSync(path.join(__dirname, "../web/report.html"), "utf8")
  .replace("/* MARKDOWN_IT */", () => fs.readFileSync(path.join(__dirname, "../web/vendor/markdown-it.min.js"), "utf8"))
  .replace("FONT_MONO", fs.readFileSync(path.join(__dirname, "../web/fonts/mono.woff2")).toString("base64"))
  .replace(
    "FONT_LATIN",
    fs.readFileSync(path.join(__dirname, "../web/fonts/inter-latin-wght-normal.woff2")).toString("base64"),
  )
  .replace(
    "FONT_CYR",
    fs.readFileSync(path.join(__dirname, "../web/fonts/inter-cyrillic-wght-normal.woff2")).toString("base64"),
  );

function fixture(merged) {
  const Spans = [],
    Runs = [];
  const Started = "2026-01-01T00:00:00Z";
  const add = (Name, Kind, Parent, Start, End, Input, Output, Prompt = 0, CallID = "") => {
    const ID = Spans.length + 1;
    Spans.push({
      ID,
      Name,
      Kind,
      Type: Kind,
      Parent,
      Start,
      End,
      Input,
      Output,
      Prompt,
      Cached: Prompt ? 20 : 0,
      Completion: Prompt ? 10 : 0,
      Tokens: Prompt ? Prompt + 10 : 0,
      Error: "",
      CallID,
    });
    return ID;
  };
  if (!merged) add("Main", "Agent", 0, 0, 1100, null, null);
  for (let i = 0; i < 300; i++) {
    const t = 1 + i * 0.01;
    const p = add("Worker-" + i, "Agent", merged ? 0 : 1, t, t + 1008, null, null);
    for (let j = 0; j < 100; j++) {
      const start = t + 1 + j * 10;
      add(
        "Model",
        "ChatModel",
        p,
        start,
        start + 4,
        [{ role: "user", content: "Task " + i + " step " + j }],
        { content: "Fetch results" },
        100 + j * 50,
      );
      add(
        "lookup",
        "Tool",
        p,
        start + 5,
        start + 9,
        { worker: i, page: j, query: "distinct-" + i + "-" + j },
        { answer: "reply " + i + " " + j },
        0,
        i + "-" + j,
      );
    }
    if (merged)
      Runs.push({
        First: p,
        Count: 201,
        Name: "Task " + i,
        RunID: "unique-" + i,
        Started,
        Offset: t,
      });
  }
  const file = path.join(dir, merged ? "session.html" : "single.html");
  fs.writeFileSync(
    file,
    template.replace("TRACE_DATA", () => JSON.stringify({ Started, Session: "Test", Spans, Runs })),
  );
  return pathToFileURL(file).href;
}
async function check() {
  const browser = await chromium.launch();
  try {
    const page = await browser.newPage({
      viewport: { width: 1440, height: 960 },
      offline: true,
    });
    const errors = [];
    page.on("pageerror", (e) => errors.push(e.message));
    const measure = async (label, action) => {
      const start = Date.now();
      await action();
      await page.evaluate(
        () => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => done()))),
      );
      console.log(label, Date.now() - start, "ms");
    };
    const tab = (view) => page.locator('[data-view="' + view + '"]').click();
    const count = (selector) => page.locator(selector).count();
    const bottom = (id) => page.locator(id).evaluate((el) => el.scrollTo(el.scrollWidth, el.scrollHeight));
    const file = fixture(false);
    await measure("Open 60,301 events", () => page.goto(file));
    assert.ok((await count("#rows .line")) < 100);
    await bottom("#rows");
    await page.locator('#rows [data-id="60301"]').waitFor();
    await page.fill("#query", "#60301");
    await page.waitForFunction(() => document.querySelector("#count").textContent.startsWith("1 /"));
    await tab("context");
    await page.locator(".growthCard").last().scrollIntoViewIfNeeded();
    await page.locator(".growthCard").last().locator("svg.chart").waitFor();
    assert.ok((await count("svg.chart")) < 40);
    await tab("graph");
    assert.equal(await count(".groupList button"), 0);
    await page.click('[data-group="2"]');
    await page.locator(".graphNode button.link[data-group]").first().click();
    const group = page.locator(".groupList:not([hidden])");
    await group.evaluate((el) => (el.scrollTop = el.scrollHeight));
    await group.locator('[data-jump="201"]').waitFor();
    await page.click('[data-mode="flow"]');
    await measure("Scroll to last branch", () => bottom("#flowViewport"));
    await page.click('[data-node="60301"]');
    assert.ok((await count(".flowCard")) < 160);
    assert.match(await page.innerText("#flowDetails"), /distinct-299-99/);
    await measure("Jump to last event", () =>
      page.evaluate(() => document.querySelector("#flowDetails [data-jump]").click()),
    );
    assert.match(await page.innerText("#aside"), /reply 299 99/);
    await page.goto(fixture(true));
    const usage = () => page.locator("#stats .cell b").allTextContents().then(v => v.slice(-4));
    assert.deepEqual(await usage(), ["77,250,000", "600,000", "300,000", "77,550,000"]);
    await measure("Concurrency across 300 runs", () => tab("concurrency"));
    assert.equal(await page.innerText("#peakCalls"), "300");
    assert.equal(await count("#activeCalls tr"), 300);
    assert.doesNotMatch(await page.innerText("#activeCalls"), /NaN/);
    await page.locator("#loadSlider").press("Home");
    await page.waitForFunction(() => !document.querySelector("#activeCalls tr"));
    await page.click("#firstPeak");
    await page.waitForFunction(() => document.querySelectorAll("#activeCalls tr").length === 300);
    await tab("runs");
    await bottom("#runRows");
    await page.locator('[data-run="299"]').waitFor();
    assert.ok((await count(".lane[data-run]")) < 100);
    await page.click('[data-run="299"]');
    assert.deepEqual(await usage(), ["257,500", "2,000", "1,000", "258,500"]);
    assert.equal(await page.innerText("#title"), "R300 · Task 299");
    await tab("concurrency");
    assert.equal(await page.innerText("#peakCalls"), "1");
    await page.click("#activeCalls button");
    await page.locator("#views [data-view=timeline].active").waitFor();
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
}
check().finally(() => fs.rmSync(dir, { recursive: true, force: true }));
