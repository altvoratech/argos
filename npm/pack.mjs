// npm/build.sh <destination> or node npm/pack.mjs <binaries> <destination> [--all]
import assert from "node:assert/strict";
import { execFileSync, execSync } from "node:child_process";
import {
  chmodSync, copyFileSync, existsSync, lstatSync, mkdirSync, mkdtempSync, readdirSync,
  readFileSync, realpathSync, renameSync, rmSync, unlinkSync, writeFileSync,
} from "node:fs";
import { basename, dirname, join, resolve, sep } from "node:path";
import { fileURLToPath } from "node:url";
import { isDeepStrictEqual } from "node:util";
import { gunzipSync, gzipSync } from "node:zlib";

const [source, output, option] = process.argv.slice(2);
const build = source === "--build";
const complete = !build && option === "--all";
if (!source || !output || process.argv.length !== (complete ? 5 : 4)) {
  console.error("usage: npm/build.sh <destination> or node npm/pack.mjs <binaries> <destination> [--all]");
  process.exit(2);
}
const root = dirname(dirname(fileURLToPath(import.meta.url)));
const main = JSON.parse(readFileSync(join(root, "npm/argos/package.json"), "utf8"));
const targets = JSON.parse(readFileSync(join(root, "npm/targets.json"), "utf8"));
const { version, author, license, homepage, bugs, repository, publishConfig } = main;
const release = /^\d+\.\d+\.\d+(?:-[a-zA-Z0-9-]+(?:\.[a-zA-Z0-9-]+)*)?$/;
assert.match(version, release, "invalid npm version");
// Windows ships for x64 only; every other listed system ships for every listed CPU.
const matrix = main.os.flatMap((os) => main.cpu.map((cpu) => `${os}-${cpu}`)).filter((t) => t !== "win32-arm64");
assert.deepEqual(targets, matrix, "npm targets and manifest disagree");
const modulePath = "github.com/altvoratech/argos";
const binaries = build ? null : realpathSync(source);
const found = build ? targets : targets.filter((t) => existsSync(join(binaries, t)));
if (complete && found.length !== targets.length) {
  throw new Error(`missing binaries: ${targets.filter((t) => !found.includes(t)).join(", ")}`);
}
if (!found.length) throw new Error(`no binaries in ${binaries}`);

// Only replace our own files, and only after every artifact has passed validation.
const base = main.name.slice(1).replace("/", "-");
const prefixes = [base, ...targets.map((t) => `${base}-${t}`)].map((name) => `${name}-`);
const destination = resolve(output);
const actual = outputPath(destination);
if (dirname(actual) === actual || actual === root || actual === process.cwd() ||
    (binaries && (actual === binaries || actual.startsWith(binaries + sep) || binaries.startsWith(actual + sep)))) {
  throw new Error(`unsafe destination: ${destination}`);
}
mkdirSync(destination, { recursive: true });
assert(lstatSync(destination).isDirectory(), `expected a directory, not a symlink: ${destination}`);
const previous = readdirSync(destination, { withFileTypes: true });
for (const entry of previous) {
  if (build && entry.isDirectory() && targets.includes(entry.name)) {
    const contents = readdirSync(join(destination, entry.name), { withFileTypes: true });
    if (contents.every((f) => f.isFile() && f.name === binaryName(entry.name))) continue;
  } else if (!build && entry.isFile() && isArchive(entry.name)) continue;
  throw new Error(`unexpected entry in destination: ${entry.name}`);
}
const work = mkdtempSync(join(destination, ".argos-"));
try {
  const artifacts = build ? targets.map(compile) : pack();
  for (const file of artifacts) {
    const path = join(destination, file);
    if (build) mkdirSync(dirname(path), { recursive: true });
    renameSync(join(work, file), path);
  }
  if (!build) {
    for (const { name } of previous) if (!artifacts.includes(name)) unlinkSync(join(destination, name));
    for (const file of artifacts) console.log(join(destination, file));
  }
} finally {
  rmSync(work, { recursive: true, force: true });
}

// Resolve even a new destination through its nearest existing parent before writing.
function outputPath(path) {
  if (existsSync(path)) return realpathSync(path);
  return join(outputPath(dirname(path)), basename(path));
}

function isArchive(file) {
  return file.endsWith(".tgz") && prefixes.some((prefix) =>
    file.startsWith(prefix) && release.test(file.slice(prefix.length, -4)));
}

function binaryName(target) {
  return target.startsWith("win32-") ? "argos.exe" : "argos";
}

function go(target, ...args) {
  const [os, cpu] = target.split("-");
  const env = { ...process.env, CGO_ENABLED: "0", GOOS: os === "win32" ? "windows" : os, GOARCH: cpu === "x64" ? "amd64" : cpu };
  return execFileSync("go", args, { cwd: root, env, encoding: "utf8" }).trim();
}

function compile(target) {
  const file = join(target, binaryName(target));
  go(target, "build", "-trimpath", "-ldflags", `-s -w -X ${modulePath}/internal/cli.Version=${version}`,
    "-o", join(work, file), "./cmd/argos");
  return file;
}

function pack() {
  const toolchain = JSON.parse(go(found[0], "env", "-json", "GOROOT", "GOVERSION"));
  const licenses = new Map();
  const artifacts = [];
  const optionalDependencies = {};
  for (const target of found) {
    const [os, cpu] = target.split("-");
    const name = `${main.name}-${target}`;
    const binary = join(binaries, target, binaryName(target));
    assert(lstatSync(binary).isFile(), `expected a regular file: ${binary}`);
    const notices = thirdParty(target, binary, toolchain, licenses);
    artifacts.push(archive({
      name, version, description: `Argos binary for ${target}.`, author, license, homepage, bugs, repository,
      os: [os], cpu: [cpu], files: ["bin", "THIRD_PARTY_NOTICES"], publishConfig,
      // Yarn PnP runs packages from archives, where a binary cannot execute.
      preferUnplugged: true,
    }, binary, `# ${name}\n\n[Argos](${homepage}) binary for ${target}. Install \`${main.name}\` instead.\n`, notices));
    optionalDependencies[name] = version;
  }
  artifacts.push(archive({ ...main, optionalDependencies }, join(root, "npm/argos/bin/argos.js"), readme()));
  return artifacts;
}

function readme() {
  const repo = homepage.split("#")[0];
  const raw = repo.replace("https://github.com/", "https://raw.githubusercontent.com/");
  // Relative links (including TESTING.md) only work inside the repository.
  return readFileSync(join(root, "README.md"), "utf8").replace(/(src(?:set)?="|href="|!\[[^\]\n]*\]\(|\]\()([^"\s)]+)/g,
    (match, prefix, link) => {
      if (/^(?:https?:|mailto:|#)/.test(link)) return match;
      const path = link.split(/[?#]/)[0];
      assert(existsSync(join(root, path)), `missing README link: ${link}`);
      const image = prefix.startsWith("src") || prefix.startsWith("!");
      return `${prefix}${image ? raw : `${repo}/blob`}/main/${link}`;
    });
}

function archive(manifest, binary, description, notices) {
  const filename = `${manifest.name.slice(1).replace("/", "-")}-${version}.tgz`;
  const stage = join(work, "stage");
  const dir = join(stage, "source");
  const executable = join("bin", basename(binary));
  mkdirSync(join(dir, "bin"), { recursive: true });
  copyFileSync(binary, join(dir, executable));
  chmodSync(join(dir, executable), 0o755); // Artifact downloads drop the executable bit.
  if (notices) writeFileSync(join(dir, "THIRD_PARTY_NOTICES"), notices);
  copyFileSync(join(root, "LICENSE"), join(dir, "LICENSE"));
  writeFileSync(join(dir, "README.md"), description);
  writeFileSync(join(dir, "package.json"), JSON.stringify(manifest, null, 2) + "\n");
  // A shell finds npm.cmd on Windows. Relative paths need no quoting, and tar
  // would read the colon of a Windows drive as a remote host.
  execSync("npm pack --ignore-scripts --silent --pack-destination ../..", { cwd: dir });
  checkMode(join(work, filename), `package/bin/${basename(binary)}`);

  // Compare the actual archive with the complete allowlist above, including file contents.
  execFileSync("tar", ["-xzf", `../${filename}`], { cwd: stage });
  assert(isDeepStrictEqual(contents(join(stage, "package")), contents(dir)), `unexpected contents in ${filename}`);
  const packed = lstatSync(join(stage, "package", executable));
  assert(packed.isFile() && packed.size > 0, `invalid executable in ${filename}`);
  rmSync(stage, { recursive: true });
  return filename;
}

function contents(dir) {
  return readdirSync(dir, { recursive: true }).sort().map((file) => {
    const path = join(dir, file);
    return [file, lstatSync(path).isDirectory() ? null : readFileSync(path)];
  });
}

// The mode recorded in the archive is what Linux installs. Windows has no
// executable bit for npm to record, so set it in the tar header there.
function checkMode(file, entry) {
  const tar = gunzipSync(readFileSync(file));
  const field = (start, length) => tar.toString("latin1", start, start + length).split("\0")[0];
  let header = 0;
  while (header < tar.length && field(header, 100) !== entry) {
    header += 512 + Math.ceil(parseInt(field(header + 124, 12), 8) / 512) * 512;
  }
  assert(header < tar.length, `missing ${entry} in ${file}`);
  if (process.platform === "win32") {
    tar.write("000755 \0", header + 100, "latin1");
    tar.fill(" ", header + 148, header + 156); // The checksum counts itself as spaces.
    const sum = tar.subarray(header, header + 512).reduce((total, byte) => total + byte, 0);
    tar.write(`${sum.toString(8).padStart(6, "0")}\0`, header + 148, "latin1");
    writeFileSync(file, gzipSync(tar, { level: 9 }));
  }
  assert.equal(parseInt(field(header + 100, 8), 8) & 0o7777, 0o755, `invalid executable mode in ${file}`);
}

// The binary tells us exactly which modules to credit. Resolve their license files
// with the same build constraints, never those of the machine doing the packing.
function thirdParty(target, binary, { GOROOT, GOVERSION }, licenses) {
  const info = JSON.parse(go(target, "version", "-m", "-json", binary));
  const settings = Object.fromEntries(info.Settings.map(({ Key, Value }) => [Key, Value]));
  const arch = settings.GOARCH === "amd64" ? "x64" : settings.GOARCH;
  assert.equal(info.Path, `${modulePath}/cmd/argos`, `not an Argos binary: ${binary}`);
  const os = settings.GOOS === "windows" ? "win32" : settings.GOOS;
  assert.equal(`${os}-${arch}`, target, `wrong platform: ${binary}`);
  assert.equal(settings.CGO_ENABLED, "0", `expected CGO_ENABLED=0: ${binary}`);
  assert.equal(info.GoVersion, GOVERSION, `use the toolchain that built ${binary}`);
  const format = "{{with .Module}}{{if not .Main}}{{.Path}}@{{.Version}}\t{{.Dir}}{{end}}{{end}}";
  const dirs = new Map(go(target, "list", "-deps", "-f", format, "./cmd/argos").split("\n").map((line) => line.split("\t")));
  const parts = [`Go ${GOVERSION}\n\n${licenseText(GOROOT, licenses)}`];
  for (const { Path, Version, Replace } of info.Deps) {
    const dir = dirs.get(`${Path}@${Version}`);
    assert(dir && !Replace, `cannot match license for ${Path} ${Version} in ${binary}`);
    parts.push(`${Path} ${Version}\n\n${licenseText(dir, licenses)}`);
  }
  return parts.join(`\n\n${"-".repeat(72)}\n\n`) + "\n";
}

function licenseText(dir, licenses) {
  if (!licenses.has(dir)) {
    const files = readdirSync(dir, { withFileTypes: true }).filter((f) => f.isFile() && /^(licen[sc]e|copying|notice)(?:[._-]|$)/i.test(f.name));
    assert(files.some((f) => !/^notice/i.test(f.name)), `license not found in ${dir}`);
    const texts = files.map(({ name }) => {
      const path = join(dir, name);
      const text = readFileSync(path, "utf8").trim();
      assert(text, `empty notice: ${path}`);
      return text;
    });
    licenses.set(dir, texts.join("\n\n"));
  }
  return licenses.get(dir);
}
