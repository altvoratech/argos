// Run by smoke.mjs with the two installed extensions in a disposable checkout.
import assert from "node:assert/strict";
import { readFileSync, writeFileSync } from "node:fs";

const [, , agent, projectURL, globalURL] = process.argv;
async function load(url) {
  const { default: activate } = await import(url);
  const handlers = {};
  activate({ on: (name, fn) => { handlers[name] = fn; } });
  return handlers;
}
const project = await load(projectURL);
const global = await load(globalURL);
const prompts = [];
let allow = true;
const ctx = {
  cwd: process.cwd(), mode: "tui", hasUI: true, agent: { kind: "main", id: "Main" },
  sessionManager: { getSessionId: () => "scopes" },
  ui: { select: async (text, options) => {
    prompts.push(text);
    return options[allow ? 1 : 0];
  } },
};
writeFileSync("argos.toml", `version = 1
[guard.log]
enabled = true
[[guard.create]]
name = "review"
files = ["protected/**"]
`);
const event = { toolCallId: "one", toolName: "write", input: { path: "protected/file.ts" } };
assert.deepEqual(await Promise.all([global.tool_call(event, ctx), project.tool_call(event, ctx)]), [undefined, undefined]);
assert.equal(prompts.length, 1);
assert.match(prompts[0], /Argos \[global\] \(create\/review\)/);
if (agent === "omp") {
  const result = { ...event, isError: false };
  for (const hook of [global, project]) await hook.tool_result(result, ctx);
  const entries = readFileSync(".argos/logs/omp/scopes.jsonl", "utf8").trim().split("\n").map(line => JSON.parse(line));
  assert.deepEqual(entries.map(e => e.event), ["tool_call", "policy", "approval", "tool_result"]);
}

// Reused provider ID, even with the same object, is a new action after execution.
for (const hook of [project, global]) await hook.tool_execution_start(event, ctx);
allow = false;
const refusal = await project.tool_call(event, ctx);
assert.ok(refusal.block);
assert.match(refusal.reason, /^Argos \[project\] \(create\/review\)/);
assert.deepEqual(await global.tool_call(event, ctx), refusal);
assert.equal(prompts.length, 2);

// Never use the previous answer for changed input or another actor.
event.input.path = ".env";
const write = await global.tool_call(event, ctx);
assert.match(write.reason, /^Argos \[global\] \(protected\)/);
assert.deepEqual(await project.tool_call(event, ctx), write);
event.toolName = "read";
const secret = await project.tool_call(event, ctx);
assert.match(secret.reason, /^Argos \[project\] \(secret\)/);
assert.deepEqual(await global.tool_call(event, ctx), secret);
event.toolName = "write";
event.input.path = "protected/new.ts";
const other = { ...ctx, sessionManager: { getSessionId: () => "other-session" } };
allow = true;
assert.equal(await global.tool_call(event, ctx), undefined);
allow = false;
assert.ok((await project.tool_call(event, other)).block);
assert.equal(prompts.length, 4);
console.log(`${agent}: one gate across scopes, origin labels, changed input and session isolation passed`);
