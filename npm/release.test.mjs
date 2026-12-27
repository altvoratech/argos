import assert from "node:assert/strict";
import test from "node:test";
import { publishMissing } from "./release.mjs";

const binary = { name: "@altvoratech/argos-linux-x64", version: "1.0.0", integrity: "sha512-bin" };
const main = { name: "@altvoratech/argos", version: "1.0.0", integrity: "sha512-main" };
const status = (code) => new Response(null, { status: code });
const published = ({ name, version, integrity }) => Response.json({ name, version, dist: { integrity } });
const absentVersion = (pkg) => [status(404), Response.json({ name: pkg.name })];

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
