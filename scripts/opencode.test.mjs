import assert from "node:assert/strict";
import { copyFile, mkdir, mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { pathToFileURL } from "node:url";

const template = await readFile(new URL("../internal/guard/opencode.js", import.meta.url), "utf8");
const event = (tool, input) => ({ sessionID: "ses_one", agent: "build", messageID: "msg_one", id: "call_one",
	codemode: false, tool, info: { name: tool }, input });
const answer = permissionDecision => ({ hookSpecificOutput: {
	hookEventName: "PreToolUse", permissionDecision, permissionDecisionReason: "Review this change",
} });

async function fixture(t) {
	const cwd = await mkdtemp(join(tmpdir(), "argos opencode-"));
	t.after(() => rm(cwd, { recursive: true, force: true }));
	const name = process.platform === "win32" ? "argos (local).exe" : "argos (local)";
	const executable = join(cwd, name);
	// Stand in for the executable at the process boundary, not for the JS
	// transport. Reject shell interpolation, wrong scope or the wrong cwd.
	if (process.platform === "win32") {
		// Windows execFile needs a native binary. Node takes the first
		// argument ("guard") as the script name in the requested cwd.
		await copyFile(process.execPath, executable);
		await writeFile(join(cwd, "guard"), `
import { appendFileSync, readFileSync } from "node:fs";
const [, , scope, adapter, ...rest] = process.argv;
if (rest.length || !["--scope=project", "--scope=global"].includes(scope) || adapter !== "--adapter=opencode") process.exit(1);
const input = readFileSync(0, "utf8");
appendFileSync("calls", scope + " " + input + "\\n");
process.stdout.write(JSON.parse(input).hook_event_name === "PreToolUse" ? readFileSync("reply") : "{}");
`);
	} else await writeFile(executable, `#!/bin/sh
set -eu
[ "$#" = 3 ] && [ "$1" = guard ] && [ "$3" = --adapter=opencode ] || exit 1
[ "$2" = --scope=project ] || [ "$2" = --scope=global ] || exit 1
[ -f reply ] || exit 1
printf '%s ' "$2" >> calls
payload=$(cat)
printf '%s\\n' "$payload" >> calls
case "$payload" in
  *'"hook_event_name":"PreToolUse"'*) cat reply;;
  *) printf '{}';;
esac
`, { mode: 0o700 });
	await writeFile(join(cwd, "package.json"), '{"type":"module"}');
	const respond = value => writeFile(join(cwd, "reply"), typeof value === "string" ? value : JSON.stringify(value));
	await respond({});
	const location = { directory: cwd };
	async function load(scope, options = {}) {
		const directory = join(cwd, scope, "plugins");
		await mkdir(directory, { recursive: true });
		const file = join(directory, "argos.js");
		const target = scope === "project" ? "../../" + encodeURIComponent(name) : pathToFileURL(executable).href;
		await writeFile(file, template.replace('"ARGOS_PATH"', JSON.stringify(target)).replace("ARGOS_SCOPE", scope));
		const plugin = (await import(pathToFileURL(file).href)).default;
		const hooks = {};
		const hook = async (key, fn) => { hooks[key] = fn; };
		const cleanup = await plugin.setup({ location, session: { hook }, tool: { hook },
			event: options.event, permission: options.permission });
		return { before: hooks["execute.before"], after: hooks["execute.after"], compact: hooks.compaction, cleanup };
	}
	async function calls() {
		return (await readFile(join(cwd, "calls"), "utf8")).trim().split("\n").map(line => {
			const space = line.indexOf(" ");
			return { scope: line.slice(8, space), ...JSON.parse(line.slice(space + 1)) };
		});
	}
	return { cwd, load, calls, respond, executable };
}

function ui(...choices) {
	const prompts = [], rejected = [];
	let send, evaluate;
	const event = {
		async *subscribe() {
			const messages = await new Promise(resolve => { send = resolve; });
			yield* messages;
		},
	};
	const permission = {
		hook(name, fn) {
			assert.equal(name, "evaluate");
			evaluate = fn;
		},
		async assert(prompt) {
			const choice = choices.shift();
			const request = { ...prompt, effect: choice === "deny" ? "deny" : "allow" };
			await evaluate(request);
			if (request.effect === "deny") throw new Error("denied");
			if (request.effect !== "ask" || choice === "auto") return;
			prompts.push(prompt);
			const id = `per_${prompts.length}`;
			const { sessionID } = prompt;
			const reply = (requestID, reply, session = sessionID) =>
				({ type: "permission.replied", data: { sessionID: session, requestID, reply } });
			send([
				{ type: "permission.asked", data: { ...prompt, id } },
				reply(id, "once", "ses_other"), reply("per_other", "once"),
				choice === "interrupt" ? { type: "session.execution.interrupted", data: { sessionID } } :
					reply(id, choice === "host-deny" ? "once" : choice),
			]);
			await new Promise(resolve => setImmediate(resolve));
			if (choice === "reject" || choice === "host-deny") throw new Error("denied");
		},
		async reply({ requestID, decision }) { rejected.push({ requestID, decision }); },
	};
	return { prompts, rejected, permission, event };
}

test("one dispatch across scopes, one human answer per action, no reuse of a call ID", async t => {
	const { load, respond, calls } = await fixture(t);
	const host = ui("once", "always", "interrupt", "reject");
	const project = await load("project", host);
	const global = await load("global", host);
	await respond(answer("ask"));
	const write = event("write", { path: "src/new.go", content: "body", argos_choice: "approved_once" });
	await project.before({ ...write });
	await global.before({ ...write });
	assert.equal(host.prompts.length, 1);
	assert.match(host.prompts[0].action, /build.*write.*Review this change/);
	assert.equal(host.prompts[0].metadata.required, true);
	assert.equal(host.prompts[0].save, undefined);
	assert.deepEqual(host.prompts[0].source, { type: "tool", messageID: write.messageID, id: write.id });
	await assert.rejects(global.before(write), /No one-time/);
	await assert.rejects(global.before(write), /No one-time/);
	global.cleanup();
	await assert.rejects(project.before(write), /No one-time/);
	assert.equal(new Set(host.prompts.map(p => p.metadata.argosRequest)).size, 4);
	assert.deepEqual(host.rejected, [{ requestID: "per_3", decision: "reject" }]);
	assert.deepEqual((await calls()).filter(c => c.hook_event_name === "ArgosApproval").map(c => [c.scope, c.argos_choice]),
		[["global", "approved_once"], ["global", "refused"], ["global", "cancelled"], ["project", "refused"]]);
});

test("skill guidance reaches the blocked agent but never the permission dialog", async t => {
	const { load, respond } = await fixture(t);
	const host = ui("reject", "once");
	const { before } = await load("global", host);
	const reply = answer("ask");
	reply.hookSpecificOutput.permissionDecisionReason = "skill/schema: no verified read for src/db.ts";
	reply.hookSpecificOutput.additionalContext = "Read the entire .agents/skills/db/SKILL.md";
	await respond(reply);
	const write = event("write", { path: "src/db.ts", content: "private body" });
	await assert.rejects(before(write), /Read the entire .*SKILL.md/);
	await before(write);
	assert.equal(host.prompts.length, 2);
	for (const prompt of host.prompts) {
		assert.match(prompt.action, /skill\/schema.*src\/db.ts/);
		assert.doesNotMatch(JSON.stringify(prompt), /Read the entire|private body/);
	}
	reply.hookSpecificOutput.additionalContext = {};
	await respond(reply);
	await assert.rejects(before(write), /Invalid response/);
});

test("outside-project shell requires a shown request and a matching one-time reply", async t => {
	const { load, respond } = await fixture(t);
	const host = ui("auto", "deny", "host-deny", "once");
	const { before } = await load("global", host);
	await respond(answer("ask"));
	const shell = event("shell", { command: "mkdir /var/backups/example" });
	for (let i = 0; i < 3; i++) await assert.rejects(before(shell), /No one-time/);
	await before(shell);
	assert.equal(host.prompts.length, 2);
	assert.match(host.prompts[0].action, /shell.*Review this change/);
	assert.doesNotMatch(JSON.stringify(host.prompts), /mkdir/);
});

test("canonical shell, patch, Code Mode and opaque inputs cannot set guard control fields", async t => {
	const { cwd, load, calls, respond } = await fixture(t);
	const { before } = await load("project");
	const command = "echo $(touch marker)";
	await before(event("shell", { command, workdir: "src", cwd: "/wrong", session_id: "other", argos_log: false }));
	await before(event("patch", { patchText: "*** Begin Patch\n  *** Update File: a\n*** Move to: b\n@@\n-old\n+new\n*** Delete File: c\n*** End Patch" }));
	await respond(answer("ask"));
	await assert.rejects(before(event("execute", { code: "await foo()" })), /No one-time/);
	await assert.rejects(before(event("mcp__opaque", { tool_name: "read", path: "/wrong", argos_choice: "approved_once" })), /No one-time/);
	const [shell, patch, code, opaque] = (await calls()).filter(c => c.hook_event_name === "PreToolUse");
	assert.deepEqual(shell, { scope: "project", hook_event_name: "PreToolUse", argos_adapter: "opencode", argos_log: true,
		session_id: "ses_one", agent_id: "build", argos_call: "call_one", cwd, tool_name: "bash", tool_input: { command, cwd: join(cwd, "src") } });
	assert.equal(patch.tool_name, "apply_patch");
	assert.equal(patch.tool_input.input, `*** Begin Patch\n*** Update File: ${join(cwd, "a")}\n*** Move to: ${join(cwd, "b")}\n-\n+new\n*** Delete File: ${join(cwd, "c")}\n*** End Patch`);
	assert.equal(code.tool_name, "codemode");
	assert.deepEqual(code.tool_input, { code: "await foo()" });
	assert.equal(opaque.tool_name, "unknown");
	assert.deepEqual(opaque.tool_input, {});
	assert.equal(opaque.argos_choice, undefined);
});

test("only proposed text reaches preflight and no write bodies reach result events", async t => {
	const { cwd, load, calls } = await fixture(t);
	const { before, after } = await load("project");
	for (const action of [
		event("write", { path: join(cwd, "a"), content: "private body", cwd: "/wrong" }),
		event("edit", { path: "b", oldString: "private body", newString: "", new_string: "untrusted" }),
		event("patch", { patchText: "*** Begin Patch\n*** Update File: a\n@@\n private body\n-private body\n*** Add File: b\n+  private body  \n++line\n*** End Patch" }),
	]) {
		await before(action);
		await after({ ...action, status: "completed" });
	}
	const rows = await calls();
	const [write, edit, patch] = rows.filter(row => row.hook_event_name === "PreToolUse");
	assert.deepEqual(write.tool_input, { path: join(cwd, "a"), content: "private body" });
	assert.deepEqual(edit.tool_input, { path: join(cwd, "b"), new_string: "" });
	assert.equal(patch.tool_input.input, `*** Begin Patch\n*** Update File: ${join(cwd, "a")}\n-\n*** Add File: ${join(cwd, "b")}\n+  private body  \n++line\n*** End Patch`);
	assert.doesNotMatch(JSON.stringify(rows.filter(row => row.hook_event_name === "PostToolUse")), /private body/);
});

test("only a direct, complete successful read can prove a skill for the caller", async t => {
	const { cwd, load, calls } = await fixture(t);
	const { before, after, compact } = await load("project");
	const path = ".agents/skills/review/SKILL.md";
	const output = { type: "text", offset: 1, content: "body\n" };
	const result = { output, metadata: { truncated: false }, content: [{ type: "text", text: `Read file ${path}, lines 1-1\n1: body` }] };
	const read = { ...event("read", { path }), sessionID: "ses_child", agent: "explore", status: "completed", result };
	await before(read);
	await after(read);
	await after({ ...read, codemode: true });
	await after({ ...read, status: "error" });
	await after({ ...read, result: { ...result, output: { ...output, next: 2 } } });
	await after({ ...read, result: { ...result, metadata: { truncated: true } } });
	await after({ ...read, result: { ...result, content: [{ type: "text", text: "excerpt" }] } });
	await after({ ...read, input: { path, offset: 1 } });
	await after({ ...read, ...event("skill", { id: "review" }) });
	await compact({ sessionID: read.sessionID, agent: read.agent });
	const rows = await calls();
	const proofs = rows.filter(row => row.tool_response);
	assert.equal(proofs.length, 1);
	assert.equal(proofs[0].session_id, "ses_child");
	assert.equal(proofs[0].agent_id, "explore");
	assert.equal(proofs[0].argos_call, rows[0].argos_call);
	assert.deepEqual(proofs[0].tool_input, { path: join(cwd, path) });
	assert.deepEqual(proofs[0].tool_response, { content: "body\n" });
	assert.equal(rows.at(-1).source, "compact");
	assert.equal(rows.at(-1).session_id, "ses_child");
});

test("fail closed on malformed events, incomplete answers and transport failures", async t => {
	const { load, respond, executable } = await fixture(t);
	const { before } = await load("project");
	const action = event("edit", { path: "x", oldString: "x", newString: "y" });
	await assert.rejects(before({ ...action, sessionID: "" }), /Invalid OpenCode/);
	await assert.rejects(before(event("unknown_plugin", { tool_name: "read" })), /opaque tool/);
	await assert.rejects(before(event("write", { path: "gpu:/work/x" })), /local path/);
	await assert.rejects(before(event("shell", { command: "echo", workdir: {} })), /local path/);
	await assert.rejects(before(event("patch", { patchText: "*** Add File: x\n*** Delete File: ssh://remote/y" })), /local path/);
	for (const reply of ["", "{", "null", "[]", { decision: "allow" }, { hookSpecificOutput: {} }, answer("allow")]) {
		await respond(reply);
		await assert.rejects(before(action), /Invalid response/);
	}
	await respond(answer("deny"));
	await assert.rejects(before(action), /Review this change/);
	await rm(executable);
	await assert.rejects(before(action), /Could not run argos guard/);
});
