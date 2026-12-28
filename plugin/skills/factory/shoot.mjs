// One picture of a web page, taken in the session's own Chrome:
//
//   node shoot.mjs <url> <out.png> [--steps steps.mjs] [--size 1280x800] [--clip "<selector>"]
//
// steps.mjs: export default async (page) => { ... } brings the page into the state to
// show. Exits 1, without a picture, when the page or a step fails.
import { createRequire } from "node:module";
import { resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { parseArgs } from "node:util";

const { positionals, values } = parseArgs({
  allowPositionals: true,
  options: { steps: { type: "string" }, size: { type: "string", default: "1280x800" }, clip: { type: "string" } },
});
const [url, out] = positionals;
const size = /^(\d+)x(\d+)$/.exec(values.size);
if (positionals.length !== 2 || !size) {
  console.error('usage: shoot.mjs <url> <out.png> [--steps steps.mjs] [--size 1280x800] [--clip "<selector>"]');
  process.exit(2);
}
const executablePath = process.env.CHROME_PATH;
if (!executablePath) {
  console.error("CHROME_PATH is not set: this session has no Chrome to use");
  process.exit(1);
}

const folder = process.env.KITT_BROWSER ?? "/tmp/kitt-browser";
const { chromium } = createRequire(resolve(folder, "package.json"))("playwright-core");
const browser = await chromium.launch({ executablePath });
try {
  const page = await browser.newPage({ viewport: { width: +size[1], height: +size[2] }, deviceScaleFactor: 2 });
  page.on("pageerror", (e) => console.log(`page error: ${e.message}`));
  page.on("console", (m) => m.type() === "error" && console.log(`console error: ${m.text()}`));
  const answer = await page.goto(url, { waitUntil: "load", timeout: 60_000 });
  if (answer && !answer.ok()) throw new Error(`${url} answered ${answer.status()}`);
  if (values.steps) await (await import(pathToFileURL(resolve(values.steps)).href)).default(page);
  await page.evaluate(() => document.fonts.ready);
  await (values.clip ? page.locator(values.clip) : page).screenshot({ path: out, animations: "disabled" });
  console.log(out);
} catch (e) {
  console.error(`no picture: ${e.message}`);
  process.exitCode = 1;
} finally {
  await browser.close();
}
