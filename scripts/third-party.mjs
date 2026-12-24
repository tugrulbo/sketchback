// Writes THIRD_PARTY.md: the licenses of the modules built into the two programs and of the two libraries that were ported.
// Run it after changing go.mod: node scripts/third-party.mjs
import { spawnSync } from "node:child_process";
import { readdirSync, readFileSync, writeFileSync } from "node:fs";
import { join, delimiter } from "node:path";

const root = join(import.meta.dirname, "..");
const env = { ...process.env };
if (process.platform === "win32") env.PATH = `C:\\Program Files\\Go\\bin${delimiter}${env.PATH || env.Path || ""}`;
const go = (...args) => {
  const r = spawnSync("go", args, { cwd: root, env, encoding: "utf8", maxBuffer: 64 << 20 });
  if (r.status !== 0) throw new Error(r.stderr || String(r.error));
  return r.stdout.trim();
};
const clean = (text) => text.replaceAll("\r\n", "\n").split("\n").map((l) => l.trimEnd()).join("\n").trim();

const mit = (owner) => clean(readFileSync(join(root, "LICENSE"), "utf8")).replace(/^Copyright .*$/m, owner);
const parts = new Map(); // license text → names
const add = (name, text) => parts.set(text, [...(parts.get(text) || []), name]);

add("rough.js (native/rough.go is a port of parts of it)", mit("Copyright (c) 2019 Preet Shihn"));
add("perfect-freehand (native/freehand.go is a port of it)", mit("Copyright (c) 2021 Stephen Ruiz Ltd"));
add("Go standard library", clean(readFileSync(join(go("env", "GOROOT"), "LICENSE"), "utf8")));

const format = "{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}{{end}}";
const modules = new Set(["", "native"].flatMap((d) => go("list", "-C", join(root, d), "-deps", "-f", format, ".").split("\n")).filter(Boolean));
for (const line of [...modules].sort()) {
  const [path, version, dir] = line.split("\t");
  const files = readdirSync(dir).filter((f) => /^(licen[cs]e|copying|notice)([.-].*)?$/i.test(f) && !f.endsWith(".go"));
  if (!files.length) throw new Error(`${path} has no license file`);
  add(`${path} ${version}`, files.map((f) => clean(readFileSync(join(dir, f), "utf8"))).join("\n\n"));
}

const out = ["# Third-party software", "", "Sketchback contains the software below, each under its own license.", ""];
for (const [text, names] of parts) out.push(...names.map((n) => `- ${n}`), "", "```", text, "```", "");
writeFileSync(join(root, "THIRD_PARTY.md"), out.join("\n"));
console.log(`THIRD_PARTY.md: ${modules.size} modules, ${parts.size} license texts`);
