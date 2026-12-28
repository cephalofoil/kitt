// One picture of a web page, taken in the session's own Chrome:
//
//   node shoot.mjs <url> <out.png> [--steps steps.mjs] [--size 1280x800] [--clip "<selector>"]
//                 [--browser-arg="--switch"]... [--response-header "Name: value"]...
//
// --browser-arg starts Chrome with that switch. --response-header adds a header to
// the pages and scripts the url's own server answers with, for an app that needs one its dev
// server does not send (Cross-Origin-Opener-Policy). Both can be given more than once.
//
// steps.mjs: export default async (page) => { ... } brings the page into the state to
// show. Exits 1, without a picture, when the page or a step fails.
import { createRequire } from "node:module";
import { resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { parseArgs } from "node:util";

const { positionals, values } = parseArgs({
  allowPositionals: true,
  options: { steps: { type: "string" }, size: { type: "string", default: "1280x800" }, clip: { type: "string" },
    "browser-arg": { type: "string", multiple: true, default: [] }, "response-header": { type: "string", multiple: true, default: [] } },
});
const [url, out] = positionals;
const size = /^(\d+)x(\d+)$/.exec(values.size);
const headers = values["response-header"].map((h) => /^([\w-]+):\s*(.+)$/.exec(h));
if (positionals.length !== 2 || !size || headers.includes(null)) {
  console.error('usage: shoot.mjs <url> <out.png> [--steps steps.mjs] [--size 1280x800] [--clip "<selector>"] [--browser-arg="--switch"]... [--response-header "Name: value"]...');
  process.exit(2);
}
const executablePath = process.env.CHROME_PATH;
if (!executablePath) {
  console.error("CHROME_PATH is not set: this session has no Chrome to use");
  process.exit(1);
}

const folder = process.env.KITT_BROWSER ?? "/tmp/kitt-browser";
const { chromium } = createRequire(resolve(folder, "package.json"))("playwright-core");
const browser = await chromium.launch({ executablePath, args: values["browser-arg"] });
try {
  const page = await browser.newPage({ viewport: { width: +size[1], height: +size[2] }, deviceScaleFactor: 2 });
  page.on("pageerror", (e) => console.log(`page error: ${e.message}`));
  page.on("console", (m) => m.type() === "error" && console.log(`console error: ${m.text()}`));
  if (headers.length > 0) {
    // In Chrome itself and not with page.route, which does not see what follows a redirect.
    const added = headers.map(([, name, value]) => ({ name, value }));
    const names = added.map((h) => h.name.toLowerCase());
    const cdp = await page.context().newCDPSession(page);
    // The packed body is unpacked here, so what described it goes with it.
    names.push("content-encoding", "content-length", "transfer-encoding");
    cdp.on("Fetch.requestPaused", async ({ requestId, resourceType, responseStatusCode: code, responseHeaders = [] }) => {
      try {
        // A redirect goes on as it is: Chrome's next request comes through here again. The rest of
        // the types need no header, and a stream among them never ends.
        const wanted = ["Document", "Script", "Other"].includes(resourceType) && code >= 200 && code !== 204 && !(code >= 300 && code < 400);
        if (!wanted) return await cdp.send("Fetch.continueResponse", { requestId });
        const { body, base64Encoded } = await cdp.send("Fetch.getResponseBody", { requestId });
        // New headers count for the page's isolation only in an answer given here, not in one let through.
        await cdp.send("Fetch.fulfillRequest", {
          requestId,
          responseCode: code,
          responseHeaders: [...responseHeaders.filter((h) => !names.includes(h.name.toLowerCase())), ...added],
          body: base64Encoded ? body : Buffer.from(body).toString("base64"),
        });
      } catch {
        // The request is gone or the browser closes; one that is still there must not hang.
        cdp.send("Fetch.continueResponse", { requestId }).catch(() => {});
      }
    });
    await cdp.send("Fetch.enable", { patterns: [{ urlPattern: `${new URL(url).origin}/*`, requestStage: "Response" }] });
  }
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
