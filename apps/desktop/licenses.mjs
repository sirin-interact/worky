// Collects the notices of everything that is linked into the packaged app and
// its daemon. Their licenses ask to be passed on with the programs.
import { execFileSync, execSync } from "node:child_process";
import { mkdirSync, readdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const run = (command, args, cwd) => execFileSync(command, args, { cwd, encoding: "utf8", maxBuffer: 256 << 20, stdio: ["ignore", "pipe", "inherit"] });

/** One entry for each notice, with everything it covers. */
const notices = new Map();
function add(kind, name, version, dir, license, authors, source) {
  const files = readdirSync(dir).filter((file) => /^(licen[cs]e|copying|notice|unlicense|copyright)/i.test(file) && statSync(join(dir, file)).isFile());
  const texts = files.map((file) => readFileSync(join(dir, file), "utf8").replace(/\r\n/g, "\n").trim()).filter(Boolean);
  if (!texts.length && !license) throw Error(`no license in ${name} ${version}`);
  if (!texts.length) texts.push([`License: ${license}`, authors && `Authors: ${authors}`, source && `Source: ${source}`].filter(Boolean).join("\n"));
  for (const text of texts) notices.set(text, [...(notices.get(text) ?? []), `${name} ${version} (${kind})`]);
}

// The interface.
// On Windows pnpm is a script, which only a shell can run.
const packages = JSON.parse(execSync("pnpm licenses list --prod --json", { cwd: here, encoding: "utf8", maxBuffer: 64 << 20, stdio: ["ignore", "pipe", "inherit"] }));
for (const item of Object.values(packages).flat()) {
  item.paths.forEach((path, i) => add("npm", item.name, item.versions[i] ?? item.versions[0], path, item.license, item.author));
}

// The shell around it. What only runs while it is built is not part of it.
const target = /^host: (.+)$/m.exec(run("rustc", ["-vV"]))[1].trim();
const { packages: crates, resolve } = JSON.parse(run("cargo", ["metadata", "--format-version", "1", "--locked", "--filter-platform", target], join(here, "src-tauri")));
const byId = new Map(crates.map((crate) => [crate.id, crate]));
const nodes = new Map(resolve.nodes.map((node) => [node.id, node]));
const seen = new Set();
const visit = (id) => {
  const crate = byId.get(id);
  if (seen.has(id) || crate.targets.some((t) => t.kind.includes("proc-macro"))) return;
  seen.add(id);
  if (id !== resolve.root) add("crate", crate.name, crate.version, dirname(crate.manifest_path), crate.license, crate.authors.join(", "), crate.repository);
  for (const dep of nodes.get(id).deps) if (dep.dep_kinds.some((k) => k.kind === null)) visit(dep.pkg);
};
visit(resolve.root);

// The daemon beside it.
const daemon = join(here, "../../daemon");
add("Go", "standard library", run("go", ["env", "GOVERSION"]).trim(), run("go", ["env", "GOROOT"]).trim());
const modules = run("go", ["list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}{{end}}", "./cmd/workyd"], daemon);
for (const line of new Set(modules.split("\n").filter(Boolean))) add("Go", ...line.split("\t"));

const count = new Set([...notices.values()].flat()).size;
if (count < 100) throw Error(`only ${count} parts were found`);
const rule = "-".repeat(72);
const parts = [...notices].map(([text, names]) => [names.sort().join("\n"), text]).sort(([a], [b]) => a.localeCompare(b, "en"));
const out = join(here, "src-tauri/binaries/THIRD_PARTY_LICENSES.txt");
mkdirSync(dirname(out), { recursive: true });
writeFileSync(out, ["Worky and workyd contain the following software.", ...parts.map(([names, text]) => `${rule}\n${names}\n${rule}\n\n${text}`),
  `${rule}\n\n${readFileSync(join(here, "src/fonts/LICENSES.md"), "utf8").trim()}`].join("\n\n") + "\n");
console.log(`${count} parts, ${notices.size} notices`);
