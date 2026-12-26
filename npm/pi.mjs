// node npm/pi.mjs /path/to/argos [--tui] — uses the real Pi CLI and no model account.
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { once } from "node:events";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";

const binary = resolve(process.argv[2]);
const tui = process.argv.includes("--tui");
const both = process.argv.includes("--both");
const skill = ".agents/skills/review/SKILL.md";
const actions = [
  ["read", { path: skill, limit: 1 }],
  ["write", { path: "@src/partial.ts", content: "blocked" }],
  ["read", { path: skill }],
  ["write", { path: "src/full.ts", content: "checked" }],
  ["write", { path: "services/first.ts", content: "once" }],
  ["write", { path: "services/second.ts", content: "blocked" }],
];

// Issue one tool call per assistant turn. Pi itself loads the extension,
// validates and executes the tools, and handles the terminal dialogs.
let step = 0;
const server = createServer((request, response) => {
  request.resume();
  if (request.url !== "/v1/chat/completions") return response.writeHead(404).end();
  const action = actions[step++];
  response.writeHead(200, { "Content-Type": "text/event-stream" });
  const delta = action ? {
    tool_calls: [{ index: 0, id: `call_${step}`, type: "function",
      function: { name: action[0], arguments: JSON.stringify(action[1]) } }],
  } : { content: "Pi exercise complete. Exit with Ctrl+D." };
  for (const choice of [{ delta: { role: "assistant", ...delta }, finish_reason: null },
    { delta: {}, finish_reason: action ? "tool_calls" : "stop" }]) {
    const chunk = { id: `turn_${step}`, object: "chat.completion.chunk", model: "exercise", choices: [{ index: 0, ...choice }] };
    response.write(`data: ${JSON.stringify(chunk)}\n\n`);
  }
  response.end("data: [DONE]\n\n");
});

const home = mkdtempSync(join(tmpdir(), "argos-pi-"));
const cwd = join(home, "project");
const agent = join(home, ".pi/agent");
const env = {
  HOME: home, PATH: process.env.PATH, TERM: process.env.TERM, LANG: process.env.LANG,
  XDG_STATE_HOME: join(home, "state"), XDG_CONFIG_HOME: join(home, "config"),
  PI_CODING_AGENT_DIR: agent, PI_OFFLINE: "1",
};
try {
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  mkdirSync(join(cwd, ".agents/skills/review"), { recursive: true });
  execFileSync("git", ["init", "-q"], { cwd, env });
  if (both) execFileSync(binary, ["connect", "pi"], { cwd, env });
  execFileSync(binary, ["connect", "pi", "--user"], { cwd: home, env, input: "y\n" });
  writeFileSync(join(agent, "models.json"), JSON.stringify({ providers: { local: {
    baseUrl: `http://127.0.0.1:${server.address().port}/v1`, api: "openai-completions",
    apiKey: "local", models: [{ id: "exercise" }],
  } } }));
  writeFileSync(join(cwd, skill), "---\nname: review\ndescription: Review changes.\n---\nRead the diff.\n");
  writeFileSync(join(cwd, "argos.toml"), `version = 1
[guard.skills]
enabled = true
on_missing = "deny"
max_uses = 1
[[guard.skills.require]]
name = "review"
files = ["src/**"]
skills = ["review"]
[[guard.create]]
name = "services"
files = ["services/**"]
`);
  if (tui) console.log("Choose Yes, only this time for first.ts, then No for second.ts. Exit with Ctrl+D.");
  const pi = spawn("pi", ["--no-session", "--no-approve", "--no-skills", "--no-context-files", "--no-mcp",
    "--tools", "read,write", "--model", "local/exercise", ...(tui ? [] : ["--print"]),
    ...(both ? ["--extension", join(cwd, ".pi/extensions/argos.ts")] : []),
    "Exercise the local Argos extension."], { cwd, env, stdio: tui ? "inherit" : ["ignore", "inherit", "inherit"],
    timeout: tui ? 0 : 30_000 });
  const [status] = await once(pi, "close");
  assert.equal(status, 0);
  assert.equal(step, actions.length + 1);
  assert.ok(!existsSync(join(cwd, "src/partial.ts")), "a partial read authorized a write");
  assert.equal(readFileSync(join(cwd, "src/full.ts"), "utf8"), "checked");
  assert.equal(existsSync(join(cwd, "services/first.ts")), tui);
  assert.ok(!existsSync(join(cwd, "services/second.ts")), "a second creation escaped review");
  console.log(`Pi ${tui ? "TUI" : "print"}: skill reads and one-time decisions passed`);
} finally {
  server.close();
  rmSync(home, { recursive: true, force: true });
}
