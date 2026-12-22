// Run with Playwright and Chromium installed: node tests/history-scroll.cjs
const { chromium } = require("playwright");
const assert = require("node:assert/strict");
const { pathToFileURL } = require("node:url");

async function check() {
  const browser = await chromium.launch();
  try {
    for (const width of [1360, 390]) {
      const page = await browser.newPage({ viewport: { width, height: 850 } });
      page.setDefaultTimeout(4000);
      await page.goto(pathToFileURL(__dirname + "/../examples/reports/long-trace.html").href);
      await page.fill("#query", "#128");
      await page.click('#rows [data-id="128"]');
      await page.evaluate(() => document.fonts.ready);
      const payload = page.locator("#payload");
      const toggle = page.locator("#toggleHistory");
      const past = page.locator("#pastMessages .message");
      const current = page.locator("#payload > .message").first();
      const top = async (el) => (await el.boundingBox()).y;
      await toggle.scrollIntoViewIfNeeded();
      const initial = await top(current);
      const count = Number((await toggle.innerText()).split("·")[1]);
      assert.ok(count > 10);
      await toggle.click();
      assert.equal(await past.count(), 5);
      assert.ok(Math.abs((await top(current)) - initial) <= 1);
      for (let shown = 5; shown < count; shown += 5) {
        await payload.evaluate((el) => (el.scrollTop = 0));
        const older = page.locator("#older");
        await older.scrollIntoViewIfNeeded();
        const anchor = await past.first().elementHandle();
        const before = await top(anchor);
        await older.click();
        assert.equal(await past.count(), Math.min(shown + 5, count));
        assert.ok(Math.abs((await top(anchor)) - before) <= 1);
      }
      assert.equal(await page.locator("#older").isVisible(), false);
      await toggle.click();
      assert.equal(await past.count(), 0);
      assert.equal(await toggle.getAttribute("aria-expanded"), "false");
      await page.close();
    }
  } finally {
    await browser.close();
  }
}
check();
