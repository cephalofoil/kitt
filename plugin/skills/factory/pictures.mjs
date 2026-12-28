// Puts pictures where a pull request can show them, also in a private repo:
//
//   node pictures.mjs <ticket> <file.png>...      (in the repo)
//
// GitHub's API takes no uploads, so they are pushed to a branch that holds nothing
// else, kitt-pictures, and linked by commit. Prints a Markdown line for each. The
// checkout, its index and its branch stay as they are.
import { execFileSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { basename, join } from "node:path";

const BRANCH = "kitt-pictures";
const [ticket, ...files] = process.argv.slice(2);
const stop = (why) => {
  throw new Error(why);
};
process.on("uncaughtException", (e) => {
  console.error(`pictures: ${e.message}`);
  process.exitCode = 1;
});
if (!/^[A-Za-z][A-Za-z0-9]*-\d+$/.test(ticket ?? "") || files.length === 0) stop("usage: pictures.mjs <ticket> <file.png>...");
if (files.length > 3) stop(`${files.length} pictures, at most 3: keep those that show the change`);
const names = files.map((f) => basename(f));
if (new Set(names).size !== names.length) stop("two pictures have the same name");
for (const [i, file] of files.entries()) {
  if (!/^[\w.-]+\.png$/.test(names[i])) stop(`${names[i]}: letters, digits, . _ - and the ending .png only`);
  if (readFileSync(file).subarray(0, 8).toString("hex") !== "89504e470d0a1a0a") stop(`${file} is no PNG`);
}

const scratch = mkdtempSync(join(tmpdir(), "kitt-pictures-"));
const env = { ...process.env, GIT_INDEX_FILE: join(scratch, "index") };
const git = (...args) => execFileSync("git", args, { env, encoding: "utf8", stdio: ["ignore", "pipe", "pipe"] }).trim();

try {
  const origin = git("remote", "get-url", "origin");
  // A cloud session's origin can be a proxy's address: owner and repo are its last two parts.
  const repo = /([\w.-]+)\/([\w.-]+?)(?:\.git)?\/?$/.exec(origin.replaceAll("\\", "/").replace(":", "/"));
  if (!repo) stop(`cannot read owner and repo from ${origin}`);

  const blobs = files.map((f) => git("hash-object", "-w", "--no-filters", f));
  const folder = `${ticket.toLowerCase()}/${git("rev-parse", "--short", "HEAD")}`;
  let commit;
  for (let attempt = 1; ; attempt++) {
    const there = git("ls-remote", "origin", `refs/heads/${BRANCH}`).split("\t")[0];
    if (there) {
      git("fetch", "--quiet", "origin", there);
      git("read-tree", there);
    } else {
      git("read-tree", "--empty");
    }
    names.forEach((name, i) => git("update-index", "--add", "--cacheinfo", `100644,${blobs[i]},${folder}/${name}`));
    commit = git("commit-tree", git("write-tree"), ...(there ? ["-p", there] : []), "-m", `${ticket.toUpperCase()}: pictures [skip ci]`);
    try {
      git("push", "--quiet", "origin", `${commit}:refs/heads/${BRANCH}`);
      break;
    } catch (e) {
      // Another run pushed in between: once more, on top of it.
      if (attempt === 3) stop(`the push to ${BRANCH} failed: ${e.stderr}`);
    }
  }
  for (const name of names) {
    console.log(`![${name.slice(0, -4)}](https://github.com/${repo[1]}/${repo[2]}/blob/${commit}/${folder}/${name}?raw=true)`);
  }
} finally {
  rmSync(scratch, { recursive: true, force: true });
}
