// Usage: node npm/smoke.mjs <packages|--published> <target>
import assert from "node:assert/strict";
import { execFile, execFileSync, spawn, spawnSync } from "node:child_process";
import { once } from "node:events";
import { chmodSync, copyFileSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { promisify } from "node:util";
import { registry } from "./registry.mjs";

const [, , packages, target] = process.argv;
assert.equal(target, `${process.platform}-${process.arch}`);
const { name, version } = JSON.parse(readFileSync(new URL("argos/package.json", import.meta.url)));
const spec = `${name}@${version}`;
const expected = `argos ${version}`;
const local = packages === "--published" ? null : await registry(packages);
const tmp = mkdtempSync(join(tmpdir(), "argos-"));
const app = join(tmp, "app with spaces");
const deep = join(app, "src", "deep");
const state = join(tmp, "state");
const windows = process.platform === "win32";
const env = {
  // Windows cannot start programs from a bare environment; keep it and replace the homes.
  ...(windows ? { ...process.env, USERPROFILE: tmp, APPDATA: join(tmp, "appdata"), LOCALAPPDATA: join(tmp, "localappdata") }
    : { PATH: `${dirname(process.execPath)}:/usr/bin:/bin` }),
  ARGOS_LANG: "en", HOME: tmp, XDG_STATE_HOME: state, XDG_CONFIG_HOME: join(tmp, "config"),
  npm_config_registry: local?.url ?? "https://registry.npmjs.org/", npm_config_cache: join(tmp, "cache"),
  npm_config_audit: "false", npm_config_fund: "false", npm_config_ignore_scripts: "true",
};
// npm is a .cmd file on Windows, which needs a shell; run its script with Node instead.
const [npmFile, ...npmArgs] = windows
  ? [process.execPath, join(dirname(process.execPath), "node_modules/npm/bin/npm-cli.js")] : ["npm"];
const npm = async (cwd, ...args) => (await promisify(execFile)(npmFile, [...npmArgs, ...args], { cwd, env })).stdout.trim();
const command = join(app, "node_modules/.bin/argos");
const config = (text) => writeFileSync(join(app, "argos.toml"), `version = 1\n${text}\n`);
function run(status, ...args) {
  const r = spawnSync(command, args, { cwd: deep, env, encoding: "utf8" });
  assert.equal(r.status, status, `${args.join(" ")}: ${r.error ?? r.stderr}\n${r.stdout}`);
  return r;
}

try {
  await (windows ? smokeWindows() : smokeUnix());
} finally {
  local?.close();
  rmSync(tmp, { recursive: true, force: true, maxRetries: 5 });
}

async function smokeWindows() {
  mkdirSync(deep, { recursive: true });
  const manifest = join(app, "package.json");
  writeFileSync(manifest, JSON.stringify({ name: "app", private: true, scripts: { argos: "argos" } }));
  const git = (...args) => execFileSync("git", args, { cwd: app, env });
  git("init", "-q");
  await npm(app, "install", "--save-dev", "--save-exact", spec);
  assert.deepEqual(JSON.parse(readFileSync(manifest)).devDependencies, { [name]: version });
  assert.equal(await npm(app, "run", "--silent", "argos", "--", "--version"), expected);
  await npm(app, "ci");
  assert.ok(existsSync(join(app, "node_modules", `${name}-${target}`, "bin/argos.exe")));
  // Go through the .cmd shim npm creates, as a terminal would. Arguments are plain words.
  const shim = (file, args, input = "", cwd = deep) =>
    spawnSync([`"${file}"`, ...args].join(" "), { cwd, env, input, encoding: "utf8", shell: true });
  const run = (status, args, input) => {
    const r = shim(`${command}.cmd`, args, input);
    assert.equal(r.status, status, `${args.join(" ")}: ${r.error ?? r.stderr}\n${r.stdout}`);
    return r;
  };
  assert.equal(run(0, ["--version"]).stdout.trim(), expected);
  console.log("Local devDependency and clean install:", expected, target);

  config('[[http]]\nurl = "http://127.0.0.1:1/"\nattempts = 1');
  assert.match(run(2, ["check"]).stdout, /critical/);
  assert.match(run(3, ["nonexistent"]).stderr, /unknown command/);
  config("[verify]");
  writeFileSync(join(app, ".gitignore"), "node_modules\n");
  git("add", ".");
  assert.match(run(0, ["verify"]).stdout, /verified/);
  writeFileSync(join(app, ".env"), "KEY=1\n");
  git("add", ".");
  assert.match(run(2, ["verify"]).stdout, /secrets\/file-name/);
  console.log("Exit codes and staged secret passed");

  const read = (file) => run(0, ["guard", "--scope=project"], JSON.stringify({
    hook_event_name: "PreToolUse", session_id: "smoke", cwd: deep, tool_name: "Read", tool_input: { file_path: file },
  })).stdout;
  const answer = JSON.parse(read(join(app, ".env"))).hookSpecificOutput;
  assert.equal(answer.permissionDecision, "deny");
  assert.match(answer.permissionDecisionReason, /^Argos \[project\] \(secret\)/);
  assert.doesNotMatch(read(manifest), /"(deny|ask)"/);
  console.log("Guard refused a secret read");

  const prefix = join(tmp, "global prefix");
  await npm(tmp, "install", "--global", "--prefix", prefix, spec);
  const global = shim(join(prefix, "argos.cmd"), ["--version"], "", tmp);
  assert.equal(global.stdout.trim(), expected, global.stderr);
  console.log("Global installation passed");

  await npm(app, "ci", "--omit=optional");
  assert.match(run(3, ["check"]).stderr, /--omit=optional/);
  console.log("Missing optional binary passed");
}

async function smokeUnix() {
  mkdirSync(deep, { recursive: true });
  const manifest = join(app, "package.json");
  writeFileSync(manifest, JSON.stringify({ name: "app", private: true, type: "module", scripts: { argos: "argos" } }));
  const git = (...args) => execFileSync("git", args, { cwd: app, env });
  git("init", "-q");
  await npm(app, "install", "--save-dev", "--save-exact", spec);
  assert.deepEqual(JSON.parse(readFileSync(manifest)).devDependencies, { [name]: version });
  assert.equal(await npm(app, "run", "--silent", "argos", "--", "--version"), expected);
  await npm(app, "ci");
  assert.equal(run(0, "--version").stdout.trim(), expected);
  console.log("Local devDependency and clean install:", expected, target);

  execFileSync(command, ["init"], { cwd: app, env });
  assert.ok(existsSync(join(app, "argos.toml")));
  assert.match(run(0, "help", "skill", "update").stdout, /Usage: argos skill update/);
  const setup = spawnSync(command, ["setup", "skills"], { cwd: app, env, encoding: "utf8", input: "y\nask\nsource\ny\n" });
  assert.equal(setup.status, 0, setup.stderr);
  assert.match(setup.stdout, /Proposed changes/);
  assert.ok(run(0, "validate").stdout.includes("guard.skills/argos"));
  run(0, "skill", "check");
  for (const section of ["hooks", "ci"]) {
    const plan = (input) => execFileSync(command, ["setup", section], { cwd: deep, env, input, encoding: "utf8" });
    assert.match(plan("n\n"), /No changes made/);
    assert.match(plan("y\n"), /Saved project setup/);
    assert.match(plan(""), /No changes needed/);
  }
  const diagnostics = run(0, "doctor").stdout;
  assert.match(diagnostics, /commit-msg: installed/);
  assert.match(diagnostics, /pre-push: installed/);
  assert.match(diagnostics, /argos\.yml present/);
  config('[[disk]]\npath = "/"\nused_warn = 100\nused_crit = 100');
  run(1, "skill", "check");
  execFileSync(command, ["update"], { cwd: deep, env, input: "y\n" });
  run(0, "skill", "check");
  assert.ok(JSON.parse(run(0, "check", "--json").stdout).checks[0].metrics.available_bytes > 0);
  assert.ok(!existsSync(state), "doctor and check leave no state");
  config('[[disk]]\npath = "/"\nused_warn = 0.001\nused_crit = 100');
  assert.match(run(1, "check").stdout, /warning/);
  await stopWatcher("SIGTERM");
  await stopWatcher("SIGINT");
  config('[[http]]\nurl = "http://127.0.0.1:1/"\nattempts = 1');
  assert.match(run(2, "check").stdout, /critical/);
  assert.match(run(3, "nonexistent").stderr, /unknown command/);
  config("[verify]");
  writeFileSync(join(app, ".gitignore"), "node_modules\n");
  git("add", ".");
  assert.match(run(0, "verify").stdout, /verified/);
  const commit = () => spawnSync("git", ["-c", "user.name=Smoke", "-c", "user.email=test@example.invalid", "commit", "-qm", "example"], { cwd: app, env, encoding: "utf8" });
  const clean = commit();
  assert.equal(clean.status, 0, clean.stderr);
  const refused = spawnSync(command, ["verify", "--push"], { cwd: app, env, encoding: "utf8", input: "incomplete ref\n" });
  assert.equal(refused.status, 3);
  assert.match(refused.stderr, /pre-push/);
  writeFileSync(join(app, ".env"), "KEY=1\n");
  git("add", ".");
  assert.match(run(2, "verify").stdout, /secrets\/file-name/);
  const blocked = commit();
  assert.equal(blocked.status, 1, blocked.stderr);
  assert.match(blocked.stderr, /secrets\/file-name/);
  console.log("Confirmed local Git hooks and GitHub Actions setup passed");
  console.log("Checks, exit codes, watch signals and staged secret passed");

  run(3, "connect", "claude", "--user");
  run(0, "connect", "claude");
  run(0, "connect", "omp");
  run(0, "connect", "pi");
  for (const agent of ["antigravity", "opencode"]) {
    execFileSync(command, ["connect", agent], { cwd: app, env, input: "y\n" });
  }
  const agyCommand = (file) => JSON.parse(readFileSync(file)).argos.PreToolUse[0].hooks[0].command;
  const agy = (name, args) => JSON.parse(execFileSync("/bin/sh", ["-c", agyCommand(join(app, ".agents/hooks.json"))], {
    cwd: tmp, env, input: JSON.stringify({ hookEventName: "PreToolUse", cwd: app, conversationId: "worker",
      rootConversationId: "main", toolCall: { id: "call", name, args } }),
  }));
  assert.match(agy("read_file", { Path: ".env" }).reason, /^Argos \[project\] \(secret\)/);
  assert.equal(agy("read_file", { Path: "package.json" }).decision, "allow");
  assert.equal(agy("invoke_subagent", {}).decision, "force_ask");
  const pluginTest = `
    import assert from "node:assert/strict";
    const plugin = (await import(process.argv[1])).default;
    const hooks = {};
    const hook = (name, fn) => { hooks[name] = fn; };
    await plugin.setup({ location: { directory: process.cwd() }, tool: { hook }, session: { hook } });
    const before = hooks["execute.before"];
    const event = { agent: "build", sessionID: "child", messageID: "msg", id: "call", codemode: false };
    await before({ ...event, tool: "read", input: { path: "package.json" } });
    await assert.rejects(before({ ...event, tool: "read", input: { path: ".env" } }),
      error => error.message.startsWith("Argos [project] (secret)"));
    await assert.rejects(before({ ...event, tool: "custom", input: {} }), /No one-time human approval received/);`;
  execFileSync(process.execPath, ["--input-type=module", "-e", pluginTest, pathToFileURL(join(app, ".opencode/plugins/argos.js")).href],
    { cwd: app, env, stdio: "inherit" });
  console.log("Antigravity and OpenCode project gates enforced local decisions");
  const event = { hook_event_name: "PreToolUse", session_id: "smoke", cwd: deep, tool_name: "Read", tool_input: { file_path: ".env" } };
  const hook = JSON.parse(readFileSync(join(app, ".claude/settings.json"))).hooks.PreToolUse[0].hooks[0];
  // Claude runs no shell: Node starts the project's launcher on every system.
  assert.equal(hook.command, "node");
  const args = hook.args.map((arg) => arg.replace("${CLAUDE_PROJECT_DIR}", app));
  assert.ok(args[0].startsWith(join(app, "node_modules/")));
  const answer = execFileSync(hook.command, args, { cwd: deep, env, input: JSON.stringify(event) });
  assert.equal(JSON.parse(answer).hookSpecificOutput.permissionDecision, "deny");
  assert.match(JSON.parse(answer).hookSpecificOutput.permissionDecisionReason, /^Argos \[project\] \(secret\)/);
  // Node 24 can load the generated TypeScript extension directly.
  if (Number(process.versions.node.split(".")[0]) >= 24) {
    // The host loads the TS file. A native installation must not require
    // packages in the checkout, or a separate Node executable on PATH.
    const standalone = join(tmp, "Go project");
    const native = join(tmp, "argos");
    mkdirSync(standalone);
    copyFileSync(join(app, "node_modules", `${name}-${target}`, "bin/argos"), native);
    execFileSync("git", ["init", "-q"], { cwd: standalone, env });
    execFileSync(native, ["connect", "omp"], { cwd: standalone, env });
    const extension = (root) => pathToFileURL(join(root, ".omp/extensions/argos.ts")).href;
    const skill = join(app, ".agents/skills/review/SKILL.md");
    const markdown = "---\nname: review\ndescription: Review changes.\n---\nRead the diff.\n";
    mkdirSync(dirname(skill), { recursive: true });
    writeFileSync(skill, markdown);
    config('[guard.skills]\nenabled = true\n[[guard.skills.require]]\nname = "review"\nfiles = ["src/deep/guarded.ts"]\nskills = ["review"]');
    const checkSecret = `import assert from "node:assert/strict";
      const {default: activate} = await import(process.argv[1]);
      const handlers = new Map();
      activate({on: (name, fn) => handlers.set(name, fn)});
      const ctx = {cwd:process.cwd(), sessionManager:{getSessionId:()=> 'smoke'}, agent:{kind:'main', id:'Main'}};
      const result = await handlers.get('tool_call')({toolName:'read', input:{path:'.env'}}, ctx);
      assert.ok(result?.block && result.reason.includes('Argos [project] (secret)'), result?.reason);`;
    execFileSync(process.execPath, ["--input-type=module", "-e", checkSecret, extension(standalone)], {
      cwd: standalone, env: { ...env, PATH: "" },
    });
    assert.ok(!existsSync(join(standalone, "node_modules")) && !existsSync(join(standalone, "package.json")));
    console.log("Standalone OMP hook refused a secret read without project dependencies");
    const test = `${checkSecret}
      const write = (actor) => handlers.get('tool_call')({toolName:'write', input:{path:'guarded.ts'}}, actor);
      const path = ${JSON.stringify(skill)};
      const text = ${JSON.stringify(markdown.trimEnd())};
      const read = {toolName:'read', input:{path:'skill://review'}, isError:false,
        content:[{type:'text', text:'[Skill file: ' + path + ']\\n' + text}],
        details:{resolvedPath:path, displayContent:{text, startLine:1}}};
      const post = handlers.get('tool_result');
      await post({...read, isError:true}, ctx);
      await post({...read, details:{...read.details, truncation:{truncated:true}}}, ctx);
      assert.ok((await write(ctx))?.block, 'a failed or truncated read must not count');
      const person = {...ctx, hasUI:true, ui:{select:async (_message, options) => options[1]}};
      assert.equal(await write(person), undefined, 'the user may approve this action');
      assert.ok((await write(ctx))?.block, 'one approval must not count as a read');
      await post(read, ctx);
      assert.equal(await write(ctx), undefined);
      const sub = {...ctx, agent:{kind:'sub', id:'Reviewer'}};
      assert.ok((await write(sub))?.block, 'a subagent must read for itself');
      await handlers.get('session_compact')({}, ctx);
      assert.ok((await write(ctx))?.block, 'compaction must expire the read');
      await post({...read, input:{path}, content:[{type:'text', text}], details:{}}, ctx);
      assert.equal(await write(ctx), undefined);
      await handlers.get('session_shutdown')({}, sub);
      assert.equal(await write(ctx), undefined);
      await handlers.get('session_shutdown')({}, ctx);
      assert.ok((await write(ctx))?.block, 'a resumed session must read again');`;
    execFileSync(process.execPath, ["--input-type=module", "-e", test, extension(app)], { cwd: deep, env });
    execFileSync(process.execPath, [fileURLToPath(new URL("./approvals.mjs", import.meta.url)), extension(app)],
      { cwd: app, env, stdio: "inherit" });
  }
  console.log("Project agent hooks refused a secret read");

  const prefix = join(tmp, "global");
  await npm(tmp, "install", "--global", "--prefix", prefix, spec);
  const global = join(prefix, "bin/argos");
  assert.equal(execFileSync(global, ["--version"], { cwd: tmp, env }).toString().trim(), expected);
  const inHome = (args, input = "") => execFileSync(global, args, { cwd: tmp, env, input, encoding: "utf8" });
  const userFiles = [".claude/settings.json", ".omp/agent/extensions/argos.ts", ".pi/agent/extensions/argos.ts",
    "config/opencode/plugins/argos.js", ".gemini/config/hooks.json"];
  const selectAll = "y\n".repeat(userFiles.length);
  const noneInstalled = () => {
    for (const file of userFiles) assert.ok(!existsSync(join(tmp, file)), `unexpected user integration: ${file}`);
  };
  noneInstalled();
  assert.match(inHome(["setup", "--user"], selectAll + "\n"), /No changes made/);
  noneInstalled();
  assert.match(inHome(["setup", "--user"], selectAll + "y\n"), /Saved agent settings/);
  for (const agent of ["claude", "antigravity", "opencode"]) {
    assert.match(inHome(["connect", agent, "--user"]), /No changes (?:needed|made)/);
  }
  const userReport = inHome(["doctor", "--user"]);
  for (const agent of ["claude", "omp", "pi", "antigravity", "opencode"]) assert.match(userReport, new RegExp(`${agent}: .*Argos hook: user`));
  const user = JSON.parse(readFileSync(join(tmp, ".claude/settings.json"))).hooks.PreToolUse[0].hooks[0];
  const globalDecision = (payload) => JSON.parse(execFileSync(user.command, user.args, {
    cwd: deep, env, input: JSON.stringify(payload),
  })).hookSpecificOutput;
  assert.equal(globalDecision(event).permissionDecision, "deny");
  if (Number(process.versions.node.split(".")[0]) >= 24) {
    for (const agent of ["omp", "pi"]) {
      const local = join(app, `.${agent}/extensions/argos.ts`);
      const personal = join(tmp, `.${agent}/agent/extensions/argos.ts`);
      execFileSync(process.execPath, [fileURLToPath(new URL("./scopes.mjs", import.meta.url)), agent,
        pathToFileURL(local).href, pathToFileURL(personal).href], { cwd: app, env, stdio: "inherit" });
    }
  }
  const unconfigured = join(tmp, "without-config");
  mkdirSync(unconfigured);
  execFileSync("git", ["init", "-q"], { cwd: unconfigured, env });
  const readSecret = { hook_event_name: "PreToolUse", session_id: "without-config", cwd: unconfigured,
    tool_name: "Read", tool_input: { file_path: join(unconfigured, ".env") } };
  const decision = JSON.parse(execFileSync(user.command, user.args, { cwd: unconfigured, env, input: JSON.stringify(readSecret) }));
  assert.equal(decision.hookSpecificOutput.permissionDecision, "deny");
  assert.match(decision.hookSpecificOutput.permissionDecisionReason, /^Argos \[global\] \(secret\)/);
  assert.ok(!existsSync(join(unconfigured, "argos.toml")));
  console.log("User hook refused a secret read without a project configuration");
  // A native-to-npm switch must update only unchanged user integrations.
  const relocated = join(tmp, "new argos");
  copyFileSync(user.command, relocated);
  const movedReport = execFileSync(relocated, ["doctor", "--user"], { cwd: tmp, env, encoding: "utf8" });
  assert.equal(movedReport.match(/Update available/g)?.length, userFiles.length);
  execFileSync(relocated, ["update", "--user", "--backup"], { cwd: tmp, env, input: "y\n" });
  const relocatedPath = JSON.parse(readFileSync(join(tmp, userFiles[0]))).hooks.PreToolUse[0].hooks[0].command;
  for (const file of userFiles.slice(1, -1)) assert.ok(readFileSync(join(tmp, file), "utf8").includes(pathToFileURL(relocatedPath).href));
  assert.ok(agyCommand(join(tmp, userFiles.at(-1))).includes(relocatedPath));
  assert.notEqual(relocatedPath, user.command);
  assert.match(run(3, "update", "--user", "--rollback").stderr, /project dependency/);
  assert.match(inHome(["update", "--user", "--rollback"], "y\n"), /Restored the previous version/);
  assert.equal(JSON.parse(readFileSync(join(tmp, userFiles[0]))).hooks.PreToolUse[0].hooks[0].command, user.command);
  execFileSync(relocated, ["update", "--user"], { cwd: tmp, env, input: "y\n" });
  assert.match(inHome(["update", "--user"], "y\n"), /Updated agent settings/);
  assert.match(inHome(["update", "--user"]), /No changes needed/);
  assert.equal(JSON.parse(readFileSync(join(tmp, userFiles[0]))).hooks.PreToolUse[0].hooks[0].command, user.command);
  assert.match(inHome(["uninstall", "--user"], selectAll + "y\n"), /Saved agent settings/);
  noneInstalled();
  assert.ok(existsSync(join(app, ".omp/extensions/argos.ts")), "user cleanup removed a project extension");
  inHome(["connect", "claude", "--user"], "y\n");
  const rulesBefore = readFileSync(join(app, "argos.toml"));
  execFileSync(command, ["setup", "agents"], { cwd: app, env, input: "y\ny\n" });
  assert.equal(JSON.parse(readFileSync(join(app, ".claude/settings.json"))).hooks.PreToolUse, undefined);
  assert.deepEqual(readFileSync(join(app, "argos.toml")), rulesBefore);
  config('[[guard.create]]\nname = "review"\nfiles = ["protected/**"]');
  const create = globalDecision({ ...event, tool_name: "Write", tool_input: { file_path: join(app, "protected/new.ts") } });
  assert.equal(create.permissionDecision, "ask");
  assert.match(create.permissionDecisionReason, /^Argos \[global\] \(create\/review\)/);
  inHome(["uninstall", "--user", "claude"], "y\n");
  console.log("Global Claude hook enforced project rules after removing the duplicate project hook");
  const npx = await promisify(execFile)("npx", ["--yes", spec, "--version"], { cwd: tmp, env });
  assert.equal(npx.stdout.trim(), expected);
  console.log("Global installation, user hook and scoped npx passed");

  chmodSync(join(app, "node_modules", `${name}-${target}`, "bin/argos"), 0o644);
  assert.match(run(3, "check").stderr, /EACCES/);
  await npm(app, "ci", "--omit=optional");
  assert.match(run(3, "check").stderr, /--omit=optional/);
  await npm(app, "ci", "--omit=dev");
  assert.ok(!existsSync(command), "production install must omit Argos");
  console.log("Unavailable binary and production install passed");
}

async function stopWatcher(signal) {
  const watcher = spawn(command, ["watch"], { cwd: deep, env, stdio: ["ignore", "pipe", "inherit"] });
  const timeout = setTimeout(() => watcher.kill("SIGKILL"), 10000);
  try {
    watcher.stdout.once("data", () => watcher.kill(signal));
    assert.deepEqual(await once(watcher, "exit"), [0, null], `watch did not stop cleanly on ${signal}`);
  } finally {
    clearTimeout(timeout);
  }
}
