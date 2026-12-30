// Optional, host-side bridge for the usage bar. Never persist the whole
// status-line payload: it may contain private paths and session metadata.
import { spawn } from "node:child_process";
import { mkdir, rename, writeFile } from "node:fs/promises";
import { homedir } from "node:os";
import { join } from "node:path";
import { createInterface } from "node:readline";
import { readLimits } from "./src/lib/usage.ts";

const [provider, source] = process.argv.slice(2);

async function stdin() {
  let input = "";
  process.stdin.setEncoding("utf8");
  for await (const part of process.stdin) {
    input += part;
    if (input.length > 1024 * 1024) throw Error("Input larger than 1 MiB");
  }
  try {
    return JSON.parse(input);
  } catch {
    throw Error("Expected a JSON status-line payload or an object containing windows");
  }
}

async function codex() {
  // Windows npm installs often use a codex.cmd shim. The shell command is a
  // constant. RPC messages are sent only over stdin.
  const proc = process.platform === "win32"
    ? spawn("cmd.exe", ["/d", "/s", "/c", "codex app-server"], { windowsHide: true })
    : spawn("codex", ["app-server"]);
  const lines = createInterface({ input: proc.stdout });
  const timeout = setTimeout(() => { proc.stdin.end(); lines.close(); }, 30000);
  proc.stderr.resume();
  proc.on("error", () => lines.close());
  proc.stdin.on("error", () => lines.close());
  const send = (request) => proc.stdin.write(JSON.stringify(request) + "\n");
  try {
    send({ id: 1, method: "initialize", params: { clientInfo: { name: "worky", version: "0.2.3" } } });
    for await (const line of lines) {
      const response = JSON.parse(line);
      if (response.error) throw Error("Codex could not report rate limits. Check the CLI login.");
      if (response.id === 1) {
        send({ method: "initialized", params: {} });
        send({ id: 2, method: "account/rateLimits/read" });
      } else if (response.id === 2) return response.result;
    }
    throw Error("No response from codex app-server");
  } finally {
    clearTimeout(timeout);
    lines.close();
    proc.stdin.end();
  }
}

async function main() {
  if (!["claude", "codex", "gemini"].includes(provider)) {
    throw Error("Run node apps/desktop/usage.mjs <claude|codex|gemini> [--stdin]");
  }
  const raw = provider === "codex" && source !== "--stdin" ? await codex() : await stdin();
  const readings = readLimits(raw);
  const windows = readings.map(({ percent, label, resetsAt }) => ({ usedPercent: percent, label, resetsAt }));
  const base = join(homedir(), ".worky", "usage");
  await mkdir(base, { recursive: true, mode: 0o700 });
  const dest = join(base, provider + ".json");
  const temp = dest + "." + process.pid + ".tmp";
  await writeFile(temp, JSON.stringify({ windows, updatedAt: Date.now() }), { mode: 0o600, flag: "wx" });
  await rename(temp, dest);
  console.log(readings.map((item) => item.label + " " + item.percent + "%").join(" · ") || "—");
}

main().catch((error) => {
  console.error(error.message);
  process.exitCode = 1;
});
