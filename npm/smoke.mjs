// Installs the packed npm packages in a new project and uses them from a subfolder.
// Usage: node npm/smoke.mjs <packages> <target>
import { execFileSync, spawnSync } from "node:child_process";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

const [packages, target] = [resolve(process.argv[2]), process.argv[3]];
const { version } = JSON.parse(readFileSync(new URL("argos/package.json", import.meta.url), "utf8"));
const app = mkdtempSync(join(tmpdir(), "argos-"));
const deep = join(app, "src", "deep");
mkdirSync(deep, { recursive: true });
writeFileSync(join(app, "package.json"), '{"name":"app","private":true}');
execFileSync("git", ["init", "-q"], { cwd: app });

const file = (name) => join(packages, `altvoratech-${name}-${version}.tgz`);
execFileSync("npm", ["install", "--save-dev", "--no-audit", "--no-fund", file(`argos-${target}`), file("argos")], { cwd: app, stdio: "inherit" });

const command = join(app, "node_modules", ".bin", "argos");
const env = { ...process.env, XDG_STATE_HOME: join(app, "state"), XDG_CONFIG_HOME: join(app, "config") };
const argos = (cwd, ...args) => spawnSync(command, args, { cwd, env, encoding: "utf8" });
const check = (ok, what, r) => {
  if (ok) return console.log("✓", what);
  console.error("✗", what, "\n", r?.stdout, r?.stderr, r?.error ?? "");
  process.exit(1);
};
let r = argos(app, "--version");
check(r.stdout.trim() === `argos ${version}`, "version", r);
r = argos(app, "init");
check(r.status === 0 && existsSync(join(app, "argos.toml")), "init", r);
writeFileSync(join(app, "argos.toml"), 'version = 1\n[[disk]]\npath = "/"\nused_warn = 100\nused_crit = 100\n');
r = argos(deep, "check", "--json");
check(r.status === 0 && JSON.parse(r.stdout).checks[0].metrics.available_bytes > 0, "check from a subfolder", r);
check(!existsSync(join(app, "state")), "check leaves no trace");
writeFileSync(join(app, "argos.toml"), 'version = 1\n[[http]]\nurl = "http://127.0.0.1:1/"\nattempts = 1\n');
r = argos(deep, "check");
check(r.status === 2 && r.stdout.includes("critical"), "exit code of a problem passed on", r);
writeFileSync(join(app, "argos.toml"), "version = 1\n[verify]\n");
writeFileSync(join(app, ".gitignore"), "node_modules\n");
execFileSync("git", ["add", "."], { cwd: app });
r = argos(deep, "verify");
check(r.status === 0, "verify", r);
writeFileSync(join(app, ".env"), "KEY=1\n");
execFileSync("git", ["add", "."], { cwd: app });
r = argos(deep, "verify");
check(r.status === 2 && r.stdout.includes("secrets/file-name"), "a secret blocks the commit", r);
r = argos(deep, "nonexistent");
check(r.status === 3 && r.stderr.includes("unknown command"), "exit code of a misuse passed on", r);
