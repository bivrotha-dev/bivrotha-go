#!/usr/bin/env node
// Link checks for Markdown.
//
//   node tools/check-links.mjs [dir]              relative links under dir (default docs) resolve to files
//   node tools/check-links.mjs --package <dir>    a published package (DX-16): in every Markdown file
//       that ships, relative links resolve inside the package and inside the published set
//       (package.json `files` plus README, LICENSE and package.json; everything when there is no
//       `files`), and README.md has no duplicate and no empty "## " section
//   --pre-mirror    with --package, in the monorepo: also accept the files tools/sdk-ci/overlay.py
//                   adds to a mirror (MIRROR_ADDS)
import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { dirname, join, relative, resolve, sep } from "node:path";
import { pathToFileURL } from "node:url";

const SKIP = new Set(["SPEC.html", "PLAN.md"]);

function walk(dir) {
  return readdirSync(dir).flatMap((n) => {
    const p = join(dir, n);
    // _parts, _changes and *.d hold pieces of a page; their links are relative to that page, and
    // the joined page is what gets checked (same rule as skipDir in the docs loader).
    // specs hold customers' own wording and designs, which quote links as they found them.
    if (statSync(p).isDirectory())
      return n.startsWith("_") || n.endsWith(".d") || n === "specs" ? [] : walk(p);
    return n.endsWith(".md") && !SKIP.has(n) ? [p] : [];
  });
}

/** Relative link targets of a Markdown text, outside fenced code and inline code spans. */
function relativeLinks(text) {
  const out = [];
  for (const m of text
    .replace(/```[\s\S]*?```/g, "")
    .replace(/`[^`\n]*`/g, "")
    .matchAll(/\]\(([^)\s]+)\)/g))
    if (!/^([a-z][a-z0-9+.-]*:|#|\/)/i.test(m[1])) out.push(m[1]);
  return out;
}

export function brokenLinks(root) {
  const bad = [];
  for (const file of walk(root))
    for (const href of relativeLinks(readFileSync(file, "utf8"))) {
      const target = resolve(dirname(file), href.split("#")[0]);
      if (!existsSync(target)) bad.push(`${file}: ${href}`);
    }
  return bad;
}

/** Files tools/sdk-ci/overlay.py adds to a mirror checkout; they are not in the monorepo folder. */
export const MIRROR_ADDS = ["SUPPORT-MATRIX.md", "STABILITY.md", ".github/workflows/ci.yml"];

/** Folders that never ship and are not ours to check. */
const NOT_OURS = new Set([
  "node_modules",
  ".git",
  "dist",
  "build",
  "target",
  "vendor",
  ".build",
  ".dart_tool",
  ".gradle",
  "bin",
  "obj",
]);
const ALWAYS = /^(package\.json|readme(\.[a-z]+)?|licen[sc]e(\.[a-z]+)?)$/i;

/** rel -> is it in the published set? No package.json or no `files` means everything ships. */
export function publishedTest(dir) {
  const pkg = join(dir, "package.json");
  const files = existsSync(pkg) ? JSON.parse(readFileSync(pkg, "utf8")).files : undefined;
  if (!Array.isArray(files)) return () => true;
  const tests = files.map((f) => {
    const e = f.replace(/^\.\//, "").replace(/\/+$/, "");
    // a folder or file name, or a glob: ** crosses folders, * stays inside one
    const body = e
      .replace(/[.+^${}()|[\]\\]/g, "\\$&")
      .replace(/\*\*\/?/g, "\u0000")
      .replace(/\*/g, "[^/]*")
      .replaceAll("\u0000", ".*");
    const re = new RegExp(`^${body}(/.*)?$`);
    return (rel) => re.test(rel);
  });
  return (rel) => ALWAYS.test(rel) || tests.some((t) => t(rel));
}

function packageMarkdown(dir, sub = "") {
  return readdirSync(join(dir, sub), { withFileTypes: true }).flatMap((e) => {
    const rel = sub ? `${sub}/${e.name}` : e.name;
    if (e.isDirectory()) return NOT_OURS.has(e.name) ? [] : packageMarkdown(dir, rel);
    return e.name.endsWith(".md") ? [rel] : [];
  });
}

/** Duplicate "## " headings, and "## " sections with nothing in them, of one Markdown text. */
export function headingProblems(text) {
  // a fenced block is content, and a "## " line inside one is not a heading
  const lines = text.replace(/```[\s\S]*?```/g, (b) => b.replace(/^.*$/gm, "code")).split("\n");
  const bad = [];
  const seen = new Set();
  for (const [i, line] of lines.entries()) {
    if (!line.startsWith("## ")) continue;
    const title = line.slice(3).trim();
    if (seen.has(title)) bad.push(`line ${i + 1}: duplicate heading "## ${title}"`);
    seen.add(title);
    const next = lines.slice(i + 1).find((l) => l.trim());
    if (next === undefined || /^##? /.test(next))
      bad.push(`line ${i + 1}: "## ${title}" has nothing under it`);
  }
  return bad;
}

/** Problems of a package folder as it will be published; [] when it is clean. */
export function packageProblems(dir, { preMirror = false } = {}) {
  const root = resolve(dir);
  const published = publishedTest(root);
  const bad = [];
  for (const rel of packageMarkdown(root)) {
    if (!published(rel)) continue;
    const text = readFileSync(join(root, rel), "utf8");
    for (const href of relativeLinks(text)) {
      const target = resolve(dirname(join(root, rel)), href.split(/[#?]/)[0]);
      const to = relative(root, target).split(sep).join("/");
      const where = `${rel}: ${href}`;
      if (to.startsWith("..")) bad.push(`${where} leaves the package`);
      else if (!existsSync(target) && !(preMirror && MIRROR_ADDS.includes(to)))
        bad.push(`${where} does not exist`);
      else if (to && !published(to))
        bad.push(`${where} is not published (add it to "files" in package.json, or link a URL)`);
    }
    if (rel.toLowerCase() === "readme.md")
      bad.push(...headingProblems(text).map((p) => `${rel} ${p}`));
  }
  return bad;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const args = process.argv.slice(2);
  const at = args.indexOf("--package");
  if (at >= 0 && !args[at + 1]) {
    console.error("--package needs a folder");
    process.exit(2);
  }
  const bad =
    at >= 0
      ? packageProblems(args[at + 1], { preMirror: args.includes("--pre-mirror") })
      : brokenLinks(args.find((a) => !a.startsWith("--")) ?? "docs");
  if (bad.length) {
    console.error(`${at >= 0 ? `${args[at + 1]}: ` : ""}broken links:\n${bad.join("\n")}`);
    process.exit(1);
  }
  console.log("links ok");
}
