// Build a native host sidecar only for packages that ship the local daemon.
// Plain cargo check, the browser UI, and remote-only builds need no Go binary.
import { execFileSync } from "node:child_process";
import { mkdirSync } from "node:fs";
import { fileURLToPath } from "node:url";

const target = /^host: (.+)$/m.exec(execFileSync("rustc", ["-vV"], { encoding: "utf8" }))?.[1].trim();
if (!target) throw Error("rustc did not report its host target");
const out = new URL("./src-tauri/binaries/", import.meta.url);
mkdirSync(out, { recursive: true });
const name = "workyd-" + target + (process.platform === "win32" ? ".exe" : "");
const binary = fileURLToPath(new URL(name, out));
execFileSync("go", ["build", "-trimpath", "-ldflags", "-s -w -X main.version=0.2.0", "-o", binary, "./cmd/workyd"], {
  cwd: new URL("../../daemon/", import.meta.url), stdio: "inherit",
});
