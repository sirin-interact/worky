// Writes latest.json, which tells an installed app about a new release and is
// where it looks for one. A signature that the app would not take is found
// here, and not by everybody who has it.
//
//   node latest.mjs VERSION DIRECTORY [CONFIG] [ADDRESS]
//
// The directory has the installer and, from `tauri signer sign`, its signature.
import { createHash, createPublicKey, verify } from "node:crypto";
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const [version, dir, config = fileURLToPath(new URL("src-tauri/tauri.conf.json", import.meta.url)),
  address = `https://github.com/sirin-interact/worky/releases/download/v${version}`] = process.argv.slice(2);
const name = `Worky-${version}-x64-setup.exe`;
const installer = readFileSync(join(dir, name));
const signature = readFileSync(join(dir, name + ".sig"), "utf8").trim();
const { pubkey } = JSON.parse(readFileSync(config, "utf8")).plugins.updater;

// Both are files of minisign, https://jedisct1.github.io/minisign, in base64.
const lines = (text) => Buffer.from(text, "base64").toString().split("\n");
const key = Buffer.from(lines(pubkey)[1], "base64");
const [, signed, comment, sealed] = lines(signature);
const mine = Buffer.from(signed, "base64");
const trusted = comment.replace(/^trusted comment: /, "");
const publicKey = createPublicKey({ format: "jwk", key: { kty: "OKP", crv: "Ed25519", x: key.subarray(10).toString("base64url") } });
const digest = createHash("blake2b512").update(installer).digest();
if (mine.toString("latin1", 0, 2) !== "ED" || !mine.subarray(2, 10).equals(key.subarray(2, 10))) throw Error("the installer is signed with another key than the app knows");
if (!verify(null, digest, publicKey, mine.subarray(10))) throw Error("the signature is not of this installer");
if (!verify(null, Buffer.concat([mine.subarray(10), Buffer.from(trusted)]), publicKey, Buffer.from(sealed, "base64"))) throw Error("the comment of the signature was changed");
if (!trusted.split("\t").includes("version:" + version)) throw Error(`the signature is not for ${version}: ${trusted}`);

writeFileSync(join(dir, "latest.json"), JSON.stringify({ version, platforms: { "windows-x86_64": { url: `${address}/${name}`, signature } } }, null, 2) + "\n");
console.log(`latest.json for ${version}`);
