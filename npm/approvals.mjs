// Invoked by smoke.mjs in a disposable checkout with the installed OMP hook.
import assert from "node:assert/strict";
import { writeFileSync } from "node:fs";

const { default: activate } = await import(process.argv[2]);
const handlers = new Map();
activate({ on: (name, fn) => handlers.set(name, fn) });
const call = handlers.get("tool_call");
const prompts = [];
let reply;
const ctx = {
  cwd: process.cwd(), hasUI: true, agent: { kind: "main", id: "Main" },
  sessionManager: { getSessionId: () => "approvals" },
  ui: { select: async (text, options) => {
    prompts.push({ text, options });
    return options[reply];
  } },
};
const policy = `version = 1
[[guard.create]]
name = "services"
files = ["services/**"]
`;
writeFileSync("argos.toml", policy);
const create = { toolName: "write", toolCallId: "a", input: { path: "services/a.ts", content: "private body" } };
const next = { ...create, toolCallId: "b", input: { path: "services/b.ts" } };
const script = { toolName: "eval", toolCallId: "py1", input: { language: "py", code: "shutil.copy2(src, dst); msg.write_text('private body')" } };

// Overlapping and repeated pre-execution notifications share one decision.
reply = 1;
assert.deepEqual(await Promise.all([call(script, ctx), call(structuredClone(script), ctx)]), [undefined, undefined]);
assert.equal(await call(script, ctx), undefined);
assert.equal(prompts.length, 1);
assert.match(prompts[0].text, /Python/);
assert.match(prompts[0].text, /unknown path/);
assert.doesNotMatch(prompts[0].text, /private body|shutil/);
assert.deepEqual(prompts[0].options, ["No", "Yes, only this time"]);
reply = 0;
assert.ok((await call({ ...script, input: { language: "py", code: "file.unlink()" } }, ctx))?.block);
assert.match(prompts.at(-1).text, /delete files/);
assert.notEqual(prompts[0].text.split("\n")[0], prompts[1].text.split("\n")[0]);
assert.ok((await call({ ...script, toolCallId: "py2" }, ctx))?.block);
assert.equal(prompts.length, 3);
await handlers.get("tool_execution_start")(script, ctx);
assert.ok((await call(script, ctx))?.block);
assert.equal(prompts.length, 4);

// Do not confuse a one-off decision, cancellation or headless use with a grant.
reply = 1;
assert.equal(await call(create, ctx), undefined);
await handlers.get("tool_result")({ ...create, isError: true }, ctx);
reply = undefined;
assert.ok((await call(create, ctx))?.block);
assert.match(prompts.at(-1).text, /services\/a\.ts/);
assert.doesNotMatch(prompts.at(-1).text, /private body/);
assert.equal(prompts.at(-1).options[2], "Yes, for this session");

reply = 2;
assert.equal(await call(next, ctx), undefined);
const count = prompts.length;
reply = 0;
assert.equal(await call({ ...create, toolCallId: "c" }, ctx), undefined);
assert.equal(prompts.length, count);
assert.ok((await call(next, { ...ctx, hasUI: false }))?.block);
assert.ok((await call(next, { ...ctx, agent: { kind: "sub", id: "Reviewer" } }))?.block);
assert.equal(prompts.at(-1).options.length, 2);
assert.ok((await call(next, { ...ctx, sessionManager: { getSessionId: () => "other" } }))?.block);
assert.ok((await call({ ...next, input: { path: "services/sub/x.ts" } }, ctx))?.block);
assert.ok((await call({ ...next, input: { path: "services/.env" } }, ctx))?.block);
assert.ok((await call({ ...next, toolName: "bash", input: { command: "touch services/c.ts" } }, ctx))?.block);
assert.equal(prompts.at(-1).options.length, 2);
writeFileSync("argos.toml", policy.replace("services/**", "services/*.ts"));
assert.ok((await call({ ...create, toolCallId: "changed-rule" }, ctx))?.block);

for (const event of ["session_compact", "session_clear", "session_switch", "session_shutdown"]) {
  reply = 2;
  assert.equal(await call({ ...create, toolCallId: event }, ctx), undefined);
  await handlers.get(event)({}, ctx);
  reply = 0;
  assert.ok((await call(next, ctx))?.block, `approval survived ${event}`);
}
console.log("OMP: distinct actions, duplicate events, one-time approvals and scoped session grants passed");
