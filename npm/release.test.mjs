import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import { publishMissing, releaseFiles } from "./release.mjs";

const binary = { name: "@altvoratech/argos-linux-x64", version: "1.0.0", integrity: "sha512-bin" };
const main = { name: "@altvoratech/argos", version: "1.0.0", integrity: "sha512-main" };
const status = (code) => new Response(null, { status: code });
const published = ({ name, version, integrity }) => Response.json({ name, version, dist: { integrity } });
const absentVersion = (pkg) => [status(404), Response.json({ name: pkg.name })];

test("the release takes four platform packages, each restricted to its own system", async (t) => {
  const root = mkdtempSync(join(tmpdir(), "argos-release-"));
  t.after(() => rmSync(root, { recursive: true, force: true }));
  const out = join(root, "out");
  const stage = join(root, "stage");
  mkdirSync(out);
  mkdirSync(join(stage, "package"), { recursive: true });
  const { version, repository, publishConfig } = JSON.parse(readFileSync(new URL("argos/package.json", import.meta.url)));
  const pack = (name, os, extra) => {
    writeFileSync(join(stage, "package/package.json"), JSON.stringify({ name, version, repository, publishConfig, os, ...extra }));
    execFileSync("tar", ["-czf", `../out/${name.slice(1).replace("/", "-")}-${version}.tgz`, "package"], { cwd: stage });
  };
  const names = ["linux-x64", "linux-arm64", "win32-x64", "win32-arm64"].map((target) => `@altvoratech/argos-${target}`);
  const optionalDependencies = Object.fromEntries(names.map((name) => [name, version]));
  pack(names[0], ["linux"]);
  pack(names[1], ["linux"]);
  pack(names[2], ["win32"]);
  pack(names[3], ["win32"]);
  pack("@altvoratech/argos", ["linux", "win32"], { optionalDependencies });
  assert.deepEqual((await releaseFiles(out)).map(({ name }) => name), [...names, "@altvoratech/argos"]);

  pack(names[2], ["linux"]);
  await assert.rejects(releaseFiles(out), /Expected os win32/);
});

test("resume skips only identical versions and checks the new upload", async () => {
  const responses = [published(binary), ...absentVersion(main), published(main)];
  const uploads = [];
  await publishMissing([binary, main], () => responses.shift(), (pkg) => uploads.push(pkg));
  assert.deepEqual(uploads, [main]);
  assert.equal(responses.length, 0);
});

test("registry failures and a late conflict stop the entire release before the first write", async () => {
  for (const [response, error] of [
    [status(403), /HTTP 403/],
    [status(503), /HTTP 503/],
    [published(binary), /mismatch/],
    [published({ ...main, version: "1.0.1" }), /mismatch/],
    [published({ ...main, integrity: "sha512-other" }), /mismatch/],
    [published({ ...main, integrity: undefined }), /mismatch/],
  ]) {
    const responses = [...absentVersion(binary), response];
    await assert.rejects(publishMissing([binary, main], () => responses.shift(), assert.fail), error);
  }
});

test("a missing package requires owner registration, not an automatic first publish", async () => {
  await assert.rejects(publishMissing([main], () => status(404), assert.fail), /owner must register/);
});

test("a slow binary delays the main package instead of failing the release", async () => {
  const pending = Array.from({ length: 20 }, () => status(404));
  const responses = [...absentVersion(binary), ...absentVersion(main), ...pending, published(binary), published(main)];
  const uploads = [];
  await publishMissing([binary, main], () => responses.shift(), (pkg) => uploads.push(pkg), async () => {});
  assert.deepEqual(uploads, [binary, main]);
  assert.equal(responses.length, 0);
});

test("a binary that never appears stops the release before the main package", async () => {
  const responses = [...absentVersion(binary), ...absentVersion(main)];
  const uploads = [];
  let waited = 0;
  await assert.rejects(publishMissing([binary, main], () => responses.shift() ?? status(404),
    (pkg) => uploads.push(pkg), async (ms) => { waited += ms; }), /not visible yet/);
  assert.deepEqual(uploads, [binary]);
  assert.ok(waited >= 600_000 && waited < 630_000);
});

test("a mismatched binary after upload blocks the main package", async () => {
  const responses = [...absentVersion(binary), ...absentVersion(main), published({ ...binary, integrity: "sha512-other" })];
  const uploads = [];
  await assert.rejects(publishMissing([binary, main], () => responses.shift(), (pkg) => uploads.push(pkg)), /mismatch/);
  assert.deepEqual(uploads, [binary]);
});
