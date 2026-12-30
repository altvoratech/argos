// node npm/release.mjs <directory> validates the release offline. Only the approved
// GitHub Actions job passes --publish, using npm trusted publishing.
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { createReadStream, readdirSync, readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import { isDeepStrictEqual } from "node:util";

const registry = "https://registry.npmjs.org";
const main = "@altvoratech/argos";
const { version } = JSON.parse(readFileSync(new URL("argos/package.json", import.meta.url), "utf8"));

export async function releaseFiles(directory) {
  const targets = JSON.parse(readFileSync(new URL("targets.json", import.meta.url), "utf8"));
  if (!isDeepStrictEqual(targets, ["linux-x64", "linux-arm64", "win32-x64", "win32-arm64"])) {
    throw new Error("Expected Linux and Windows release targets, each for x64 and arm64");
  }
  const binaries = targets.map((target) => `${main}-${target}`);
  const dependencies = Object.fromEntries(binaries.map((name) => [name, version]));
  const files = readdirSync(directory, { withFileTypes: true });
  if (files.length !== binaries.length + 1) throw new Error("Expected only the launcher and its binary tarballs");

  const packages = [];
  for (const name of [...binaries, main]) {
    const filename = `${name.slice(1).replace("/", "-")}-${version}.tgz`;
    if (!files.some((f) => f.isFile() && f.name === filename)) throw new Error(`Missing release file: ${filename}`);
    const file = resolve(directory, filename);
    // A relative name: GNU tar reads the colon of a Windows drive as a remote host.
    const manifest = JSON.parse(execFileSync("tar", ["-xzOf", filename, "package/package.json"], { cwd: dirname(file), encoding: "utf8" }));
    if (manifest.name !== name || manifest.version !== version) throw new Error(`Wrong name or version in ${filename}`);
    if (manifest.repository?.url !== "git+https://github.com/altvoratech/argos.git" ||
        !isDeepStrictEqual(manifest.publishConfig, { access: "public" })) {
      throw new Error(`Unexpected repository or publishing settings in ${filename}`);
    }
    const systems = name === main ? ["linux", "win32"] : [name.slice(main.length + 1).split("-")[0]];
    if (!isDeepStrictEqual(manifest.os, systems)) throw new Error(`Expected os ${systems.join(", ")} in ${filename}`);
    if (name === main && !isDeepStrictEqual(manifest.optionalDependencies, dependencies)) {
      throw new Error(`${filename} must depend on the matching binaries`);
    }
    const hash = createHash("sha512");
    for await (const chunk of createReadStream(file)) hash.update(chunk);
    const integrity = `sha512-${hash.digest("base64")}`;
    console.log(filename, integrity);
    packages.push({ name, version, file, integrity });
  }
  return packages;
}

async function metadata(url, request) {
  const response = await request(url, { redirect: "error", cache: "no-store", signal: AbortSignal.timeout(15000) });
  if (response.status === 404) return null;
  if (response.status !== 200) throw new Error(`${url}: registry returned HTTP ${response.status}`);
  const manifest = await response.json();
  if (!manifest?.name) throw new Error(`${url}: invalid registry response`);
  return manifest;
}

function verify(pkg, manifest) {
  if (manifest.name !== pkg.name || manifest.version !== pkg.version || manifest.dist?.integrity !== pkg.integrity) {
    throw new Error(`${pkg.name}@${pkg.version}: registry name, version or SHA-512 integrity mismatch`);
  }
}

export async function publishMissing(packages, request, publish, sleep = delay) {
  // Check the entire set before writing anything, even if only the last file conflicts.
  const missing = [];
  for (const pkg of packages) {
    const base = `${registry}/${pkg.name.replace("/", "%2f")}`;
    const url = `${base}/${pkg.version}`;
    const existing = await metadata(url, request);
    if (existing) {
      verify(pkg, existing);
      console.log(`${pkg.name}@${pkg.version} already published with matching integrity`);
    } else {
      // A new version is fine. A new package needs owner bootstrap before OIDC can work.
      if ((await metadata(base, request))?.name !== pkg.name) {
        throw new Error(`${pkg.name}: owner must register this public package and configure trusted publishing first`);
      }
      missing.push({ pkg, url });
    }
  }
  // Preserve releaseFiles order. Do not expose the main package until every binary is visible.
  for (const { pkg, url } of missing) {
    await publish(pkg);
    let manifest = await metadata(url, request);
    // npm can process an accepted upload for minutes. Wait up to 10 per package. Never retry a failed write.
    for (let waited = 0, wait = 1000; !manifest && waited < 600_000; waited += wait, wait = Math.min(wait * 2, 15_000)) {
      await sleep(wait);
      manifest = await metadata(url, request);
    }
    if (!manifest) {
      throw new Error(`${pkg.name}@${pkg.version} was accepted but is not visible yet. Once it is, re-run the failed jobs`);
    }
    verify(pkg, manifest);
  }
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const [directory, flag] = process.argv.slice(2);
  if (!directory || (flag !== undefined && flag !== "--publish") || process.argv.length > 4) {
    console.error("usage: node npm/release.mjs <directory> [--publish]");
    process.exit(2);
  }
  const packages = await releaseFiles(directory);
  if (flag === "--publish") {
    const env = process.env;
    if (env.GITHUB_REPOSITORY !== "altvoratech/argos" || env.GITHUB_REF !== `refs/tags/v${version}` ||
        !env.ACTIONS_ID_TOKEN_REQUEST_URL || !env.ACTIONS_ID_TOKEN_REQUEST_TOKEN) {
      throw new Error(`Publishing requires GitHub Actions OIDC on altvoratech/argos tag v${version}`);
    }
    await publishMissing(packages, fetch, ({ file }) => {
      execFileSync("npm", ["publish", file, "--ignore-scripts", "--provenance", "--access", "public", "--registry", registry], { stdio: "inherit" });
    });
  }
}
