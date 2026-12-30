// Has an installed app update itself to the release that was just packaged.
//
// Builds the app once more as version 0.0.1, with a key and an address of its
// own, installs it, presses its buttons and looks at what is installed then.
// A session runs meanwhile, and the app is on another drive than the temporary
// files if there is one, which is where its workyd is hardest to move aside.
// Needs what `pnpm package:windows` leaves behind. It replaces the Worky of the
// computer, so it only runs in CI.
import { execFileSync, spawn } from "node:child_process";
import { once } from "node:events";
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { createServer } from "node:https";
import { tmpdir } from "node:os";
import { basename, join, parse } from "node:path";
import { setTimeout as sleep } from "node:timers/promises";
import { fileURLToPath } from "node:url";

if (!process.env.CI) throw Error("this replaces the Worky that is installed here");

const desktop = fileURLToPath(new URL("..", import.meta.url));
const { version } = JSON.parse(readFileSync(join(desktop, "package.json"), "utf8"));
const work = mkdtempSync(join(tmpdir(), "worky-update-"));
const site = join(work, "site"), certificate = join(work, "site.pfx"), key = join(work, "test.key"), config = join(work, "old.json");
const address = "https://localhost:17500";
const node = (...args) => execFileSync(process.execPath, args, { cwd: desktop, stdio: "inherit" });
const tauri = (...args) => node(join(desktop, "node_modules/@tauri-apps/cli/tauri.js"), ...args);
// PowerShell 7, which starts this in CI, would have the older one look for its
// modules in the wrong place.
const { PSModulePath: _, ...env } = process.env;
const shell = (command) => execFileSync("powershell.exe", ["-NoProfile", "-NonInteractive", "-Command", command], { encoding: "utf8", env }).trim();

async function until(what, seconds, check) {
  for (const end = Date.now() + seconds * 1000; Date.now() < end; await sleep(500)) {
    const got = await check();
    if (got) return got;
  }
  throw Error(`${what}: not within ${seconds} seconds`);
}

// The release, signed by a key that only the app built here knows.
tauri("signer", "generate", "--ci", "-p", "", "-w", key);
const { app: { windows } } = JSON.parse(readFileSync(join(desktop, "src-tauri/tauri.conf.json"), "utf8"));
writeFileSync(config, JSON.stringify({
  version: "0.0.1",
  // An elevated app, as they are in CI, takes no arguments for its browser from
  // the environment. The first one is what the app has without this.
  app: { windows: windows.map((w) => ({ ...w, additionalBrowserArgs: "--disable-features=msWebOOUI,msPdfOOUI,msSmartScreenProtection --remote-debugging-port=9333 --remote-allow-origins=*" })) },
  plugins: { updater: { pubkey: readFileSync(key + ".pub", "utf8").trim(), endpoints: [address + "/latest.json"], dangerousAcceptInvalidCerts: true } },
}));
const setup = `Worky-${version}-x64-setup.exe`;
mkdirSync(site);
copyFileSync(join(desktop, "../../output/desktop", setup), join(site, setup));
tauri("signer", "sign", "-f", key, "-p", "", "--app-version", version, join(site, setup));
node("latest.mjs", version, site, config, address);

tauri("build", "--bundles", "nsis", "--features", "bundled-daemon", "--config", "src-tauri/tauri.workyd.json", "--config", config);
const other = process.env.RUNNER_TEMP ?? "";
const folder = parse(other).root && parse(other).root !== parse(work).root ? join(other, "worky-app") : join(process.env.LOCALAPPDATA, "Worky");
execFileSync(join(desktop, "src-tauri/target/release/bundle/nsis/Worky_0.0.1_x64-setup.exe"), ["/P", "/D=" + folder]);
console.log("installed in", folder);
const exe = join(folder, "worky.exe");
const status = () => execFileSync(join(folder, "workyd.exe"), ["status"], { encoding: "utf8" });
const installed = () => shell(`(Get-Item -LiteralPath '${exe}').VersionInfo.ProductVersion`);
if (!installed().startsWith("0.0.1")) throw Error("the old version is not installed: " + installed());

// Made without the certificate store of the computer.
shell(`$rsa = [Security.Cryptography.RSA]::Create(2048)
$request = New-Object Security.Cryptography.X509Certificates.CertificateRequest 'CN=localhost', $rsa, ([Security.Cryptography.HashAlgorithmName]::SHA256), ([Security.Cryptography.RSASignaturePadding]::Pkcs1)
$made = $request.CreateSelfSigned([DateTimeOffset]::Now.AddDays(-1), [DateTimeOffset]::Now.AddDays(2))
[IO.File]::WriteAllBytes('${certificate}', $made.Export('Pfx', 'worky'))`);
const server = createServer({ pfx: readFileSync(certificate), passphrase: "worky" }, (request, response) => {
  console.log("asked for", request.url);
  try { response.end(readFileSync(join(site, basename(request.url)))); }
  catch { response.writeHead(404).end(); }
}).listen(17500, "localhost");
await once(server, "listening");

try {
  const app = spawn(exe, { stdio: "ignore" });
  const ended = once(app, "exit");
  const page = await until("the window", 60, async () => {
    const pages = await fetch("http://127.0.0.1:9333/json").then((r) => r.json(), () => []);
    return pages.find((p) => p.type === "page")?.webSocketDebuggerUrl;
  });
  const socket = new WebSocket(page);
  await once(socket, "open");
  const answers = new Map();
  socket.addEventListener("message", ({ data }) => { const { id, result } = JSON.parse(data); answers.get(id)?.(result?.result?.value); });
  // Nothing answers any more once the app has ended.
  socket.addEventListener("close", () => { for (const answer of answers.values()) answer(); });
  let last = 0;
  const evaluate = (expression) => new Promise((resolve) => {
    if (socket.readyState !== WebSocket.OPEN) return resolve();
    answers.set(++last, resolve);
    socket.send(JSON.stringify({ id: last, method: "Runtime.evaluate", params: { expression, awaitPromise: true, returnByValue: true } }));
  });
  const press = async (label) => {
    let shown;
    await until(`a button "${label}"`, 60, async () => {
      shown = await evaluate(`(() => { const b = document.querySelector(".fresh button"); if (b?.textContent === "${label}" && !b.disabled) { b.click(); return true; } return document.body.innerText; })()`);
      return shown === true || socket.readyState !== WebSocket.OPEN;
    }).catch((error) => { console.log(shown); throw error; });
    console.log("pressed", label);
  };
  const session = await evaluate(`(async () => {
    const [url, token] = await __TAURI_INTERNALS__.invoke("local_connection");
    const ws = new WebSocket(url);
    await new Promise((resolve, reject) => { ws.onopen = resolve; ws.onerror = reject; });
    const call = (id, method, params) => new Promise((resolve, reject) => {
      ws.addEventListener("message", ({ data }) => { const m = typeof data === "string" ? JSON.parse(data) : {}; if (m.id === id) m.error ? reject(Error(m.error.message)) : resolve(m.result); });
      ws.send(JSON.stringify({ id, method, params }));
    });
    await call(1, "hello", { protocol: { min: 1, max: 1 }, token, client: { name: "test", version: "0" } });
    await call(2, "session.create", { cwd: ${JSON.stringify(work)}, cols: 80, rows: 24, command: ["powershell.exe", "-NoProfile", "-Command", "Start-Sleep 1800"] });
    ws.close();
    return "started";
  })().catch((error) => String(error))`);
  if (session !== "started" || !status().includes("1 running")) throw Error(`no session: ${session}\n${status()}`);
  await press("Update");
  await press("Restart");
  await Promise.race([ended, sleep(30_000, undefined, { ref: false }).then(() => { throw Error("the app did not end"); })]);
  await until("the new version", 120, () => installed().startsWith(version));
  await until("the app is open again", 60, () => shell("(Get-Process worky -ErrorAction SilentlyContinue | Where-Object MainWindowHandle -ne 0).Path") === exe);
  if (!status().includes("1 running")) throw Error("the session ended:\n" + status());
  console.log(`updated from 0.0.1 to ${installed()}`);
} catch (error) {
  console.log(shell("Get-Process | Where-Object MainWindowTitle | Format-Table Id, ProcessName, MainWindowTitle | Out-String"));
  throw error;
}
process.exit(0);
