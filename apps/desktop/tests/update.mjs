// Has an installed app update itself to the release that was just packaged.
//
// Builds the app once more as version 0.0.1, with a key and an address of its
// own, installs it, presses its buttons and looks at what is installed then.
// Needs what `pnpm package:windows` leaves behind. It replaces the Worky of the
// computer, so it only runs in CI.
import { execFileSync, spawn } from "node:child_process";
import { once } from "node:events";
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { basename, join } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { fileURLToPath } from "node:url";

if (!process.env.CI) throw Error("this replaces the Worky that is installed here");

const desktop = fileURLToPath(new URL("..", import.meta.url));
const { version } = JSON.parse(readFileSync(join(desktop, "package.json"), "utf8"));
const work = mkdtempSync(join(tmpdir(), "worky-update-"));
const site = join(work, "site"), key = join(work, "test.key"), config = join(work, "old.json");
const address = "http://127.0.0.1:17500";
const node = (...args) => execFileSync(process.execPath, args, { cwd: desktop, stdio: "inherit" });
const tauri = (...args) => node(join(desktop, "node_modules/@tauri-apps/cli/tauri.js"), ...args);
const shell = (command) => execFileSync("powershell.exe", ["-NoProfile", "-NonInteractive", "-Command", command], { encoding: "utf8" }).trim();

async function until(what, seconds, check) {
  for (const end = Date.now() + seconds * 1000; Date.now() < end; await sleep(500)) {
    const got = await check();
    if (got) return got;
  }
  throw Error(`${what}: not within ${seconds} seconds`);
}

// The release, signed by a key that only the app built here knows.
tauri("signer", "generate", "--ci", "-p", "", "-w", key);
writeFileSync(config, JSON.stringify({
  version: "0.0.1",
  plugins: { updater: { pubkey: readFileSync(key + ".pub", "utf8").trim(), endpoints: [address + "/latest.json"], dangerousInsecureTransportProtocol: true } },
}));
const setup = `Worky-${version}-x64-setup.exe`;
mkdirSync(site);
copyFileSync(join(desktop, "../../output/desktop", setup), join(site, setup));
tauri("signer", "sign", "-f", key, "-p", "", "--app-version", version, join(site, setup));
node("latest.mjs", version, site, config, address);

tauri("build", "--bundles", "nsis", "--features", "bundled-daemon", "--config", "src-tauri/tauri.workyd.json", "--config", config);
execFileSync(join(desktop, "src-tauri/target/release/bundle/nsis/Worky_0.0.1_x64-setup.exe"), ["/P"]);
const exe = join(process.env.LOCALAPPDATA, "Worky", "worky.exe");
const installed = () => shell(`(Get-Item -LiteralPath '${exe}').VersionInfo.ProductVersion`);
if (!installed().startsWith("0.0.1")) throw Error("the old version is not installed: " + installed());

const server = createServer((request, response) => {
  console.log("asked for", request.url);
  try { response.end(readFileSync(join(site, basename(request.url)))); }
  catch { response.writeHead(404).end(); }
}).listen(17500, "127.0.0.1");
await once(server, "listening");

try {
  const app = spawn(exe, { stdio: "ignore", env: { ...process.env, WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS: "--remote-debugging-port=9333 --remote-allow-origins=*" } });
  const ended = once(app, "exit");
  const page = await until("the window", 60, async () => {
    const pages = await fetch("http://127.0.0.1:9333/json").then((r) => r.json(), () => []);
    return pages.find((p) => p.type === "page")?.webSocketDebuggerUrl;
  });
  const socket = new WebSocket(page);
  await once(socket, "open");
  const answers = new Map();
  socket.addEventListener("message", ({ data }) => { const { id, result } = JSON.parse(data); answers.get(id)?.(result?.result?.value); });
  let last = 0;
  const evaluate = (expression) => new Promise((resolve) => {
    answers.set(++last, resolve);
    socket.send(JSON.stringify({ id: last, method: "Runtime.evaluate", params: { expression } }));
  });
  const press = async (label) => {
    let shown;
    await until(`a button "${label}"`, 60, async () => {
      shown = await evaluate(`(() => { const b = document.querySelector(".fresh button"); if (b?.textContent === "${label}" && !b.disabled) { b.click(); return true; } return document.body.innerText; })()`);
      return shown === true;
    }).catch((error) => { console.log(shown); throw error; });
    console.log("pressed", label);
  };
  await press("Update");
  await press("Restart");
  await Promise.race([ended, sleep(30_000, undefined, { ref: false }).then(() => { throw Error("the app did not end"); })]);
  await until("the new version", 120, () => installed().startsWith(version));
  await until("the app is open again", 60, () => shell("(Get-Process worky -ErrorAction SilentlyContinue | Where-Object MainWindowHandle -ne 0).Path") === exe);
  console.log(`updated from 0.0.1 to ${installed()}`);
} catch (error) {
  console.log(shell("Get-Process | Where-Object MainWindowTitle | Format-Table Id, ProcessName, MainWindowTitle | Out-String"));
  throw error;
}
process.exit(0);
