// Created by: argos connect opencode
// OpenCode v2.4.6 Promise plugin. Throwing from execute.before rejects this call.
import { execFile } from "node:child_process";
import { randomUUID } from "node:crypto";
import { homedir } from "node:os";
import { basename, isAbsolute, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const executable = fileURLToPath(new URL("ARGOS_PATH", import.meta.url));
// Windows cannot start the npm launcher by itself, so Node does.
const [program, ...launcher] = executable.endsWith(".js") ? ["node", executable] : [executable];
const scope = "ARGOS_SCOPE";
const origin = `Argos [${scope}] (OpenCode)`;
// The Promise adapter copies hook events, but shares one Location object between
// plugins on that host. Prefer the active global installation, not a file on disk.
const globals = globalThis[Symbol.for("argos.opencode.locations.v1")] ??= new WeakSet();

function requireValue(condition, reason = "Invalid OpenCode tool event.") {
	if (!condition) throw new Error(`${origin}: ${reason}`);
}

function text(value) {
	return typeof value === "string" && value.trim() !== "" && !value.includes("\0");
}

function record(value) {
	return value !== null && typeof value === "object" && !Array.isArray(value);
}

async function guard(actor, hook_event_name, fields) {
	const payload = JSON.stringify({ ...actor, hook_event_name, ...fields });
	const stdout = await new Promise((resolve, reject) => {
		const child = execFile(program, [...launcher, "guard", `--scope=${scope}`, "--adapter=opencode"],
			{ cwd: actor.cwd, timeout: 20_000, killSignal: "SIGKILL", maxBuffer: 64 * 1024, windowsHide: true },
			(error, stdout) => error ? reject(error) : resolve(stdout));
		child.stdin.on("error", reject).end(payload);
	}).catch(() => { throw new Error(`${origin}: Could not run argos guard. Check the connection.`); });
	const invalid = "Invalid response from argos guard.";
	let reply;
	try {
		reply = JSON.parse(stdout);
	} catch {
		throw new Error(`${origin}: ${invalid}`);
	}
	requireValue(record(reply), invalid);
	if (Object.keys(reply).length === 0) return;
	const result = reply.hookSpecificOutput;
	requireValue(Object.keys(reply).length === 1 && record(result) && result.hookEventName === hook_event_name, invalid);
	const { permissionDecision, permissionDecisionReason, additionalContext, argosLogCall, argosLogError } = result;
	requireValue(additionalContext === undefined || (permissionDecision === "ask" && text(additionalContext)), invalid);
	requireValue((argosLogCall === undefined || text(argosLogCall)) &&
		(argosLogError === undefined || typeof argosLogError === "boolean"), invalid);
	requireValue(Object.keys(result).every(key => ["hookEventName", "permissionDecision", "permissionDecisionReason",
		"additionalContext", "argosLogCall", "argosLogError"].includes(key)), invalid);
	if (argosLogError === true) console.error(`${origin}: Could not record the audit event.`);
	if (permissionDecision === undefined) {
		requireValue(permissionDecisionReason === undefined && (text(argosLogCall) || argosLogError === true), invalid);
		return;
	}
	requireValue(hook_event_name === "PreToolUse" && text(permissionDecisionReason), invalid);
	if (permissionDecision === "deny") throw new Error(permissionDecisionReason);
	requireValue(permissionDecision === "ask", invalid);
	return result;
}

function actor(location, event) {
	requireValue(text(event.sessionID) && text(event.agent));
	requireValue(!location.workspaceID && text(location.directory) && isAbsolute(location.directory),
		"A local OpenCode working directory is required.");
	return { argos_adapter: "opencode", argos_log: true, cwd: location.directory,
		session_id: event.sessionID, agent_id: event.agent };
}

function target(cwd, path) {
	// Machine prefixes, virtual addresses and Argos multi-file/line selectors
	// cannot be interpreted as literal OpenCode filenames by the guard.
	const local = process.platform === "win32" && text(path) ? path.replace(/^[a-z]:(?=[\\/])/i, "") : path;
	requireValue(text(path) && !/^[^/]+:|:\/\/|[;\r\n]|:(?:raw|[-+,0-9]+)$/.test(local),
		"Use an unambiguous local path, not a machine address or a selector.");
	if (path === "~" || path.startsWith("~/")) return resolve(homedir(), "." + path.slice(1));
	return resolve(cwd, path);
}

// OpenCode trims operation headers. Keep new rows on preflight only;
// mark removals without forwarding old text.
function patch(cwd, value, includeText) {
	requireValue(text(value));
	const lines = ["*** Begin Patch"];
	for (const line of value.split("\n")) {
		const match = /^\*\*\* ((?:Add|Update|Delete) File|Move to): (.*)$/s.exec(line.trim());
		if (!match) {
			if (includeText && lines.length > 1) {
				if (line.startsWith("+")) lines.push(line);
				else if (line.startsWith("-")) lines.push("-");
			}
			continue;
		}
		const path = target(cwd, match[2].trim());
		requireValue(!path.endsWith('"'), "Ambiguous patch target.");
		lines.push(`*** ${match[1]}: ${path}`);
	}
	requireValue(lines.length > 1, "No local patch targets found.");
	lines.push("*** End Patch");
	return lines.join("\n");
}

function action(cwd, event, includeText = false) {
	const { tool, input, info } = event;
	requireValue(text(tool) && text(event.id) && text(event.messageID) && typeof event.codemode === "boolean");
	const call = (tool_name, tool_input = {}) => ({ argos_call: event.id, tool_name, tool_input });
	if (info?.options?.namespace || (info && info.name !== tool)) return call("unknown");
	if (tool === "execute") return text(input?.code) ? call("codemode", { code: input.code }) : call("unknown");
	requireValue(record(input));
	switch (tool) {
	case "shell":
		requireValue(text(input.command));
		return call("bash", { command: input.command, cwd: input.workdir === undefined ? cwd : target(cwd, input.workdir) });
	case "write":
		return call(tool, { path: target(cwd, input.path), content: includeText ? input.content : undefined });
	case "edit":
		return call(tool, { path: target(cwd, input.path), new_string: includeText ? input.newString : undefined });
	case "read":
		return call(tool, { path: target(cwd, input.path) });
	case "grep":
	case "glob": {
		const path = tool === "glob" && ["undefined", "null"].includes(input.path) ? undefined : input.path;
		return call(tool, { path: path === undefined ? cwd : target(cwd, path) });
	}
	case "patch":
		return call("apply_patch", { input: patch(cwd, input.patchText, includeText) });
	case "skill":
		requireValue(text(input.id));
		return call("skill", { skill: input.id });
	case "question": return call("ask");
	case "subagent": return call("agent"); // Child calls have their own sessionID.
	case "todowrite":
	case "webfetch":
	case "websearch": return call(tool);
	case "cd":
		// The experimental machines cwd is hidden from the plugin API.
		throw new Error(`${origin}: Cannot track cd. Use local paths or shell workdir instead.`);
	default: return call("unknown");
	}
}

function proof(event, call) {
	// The skill tool wraps and trims its instructions; it cannot prove the
	// original SKILL.md. Code Mode returns reads to a script, not the model.
	if (event.status !== "completed" || event.codemode || call.tool_name !== "read" ||
		basename(call.tool_input.path) !== "SKILL.md" || event.input.offset !== undefined || event.input.limit !== undefined) return;
	const { output, metadata, content } = event.result;
	if (metadata?.truncated !== false || output?.type !== "text" || output.offset !== 1 ||
		output.next !== undefined || !text(output.content)) return;
	// result.output retains exact text. The model sees a separate numbered
	// rendering; don't attest to a read another plugin has clipped or replaced.
	if (!Array.isArray(content) || content.length !== 1 || content[0].type !== "text") return;
	const lines = output.content.split("\n");
	if (lines.at(-1) === "") lines.pop();
	const shown = content[0].text.split("\n");
	if (shown.length !== lines.length + 1 || shown[0] !== `Read file ${event.input.path}, lines 1-${lines.length}` ||
		!lines.every((line, i) => shown[i + 1] === `${i + 1}: ${line}`)) return;
	return { content: output.content };
}

function display(value) {
	const clean = value.replace(/[\p{Cc}\p{Cf}]/gu, " ");
	return clean.length > 400 ? clean.slice(0, 400) + "… (preview)" : clean;
}

// The TUI can leave a plugin-created session form invisible. Use its native
// permission queue, but never treat assert() resolving on its own as consent.
async function approval(ctx, event, reason, shutdown) {
	const permission = ctx.permission;
	if (!permission?.hook || !permission.assert || !permission.reply || !ctx.event?.subscribe) return "no_ui";
	const { sessionID, messageID, agent, tool } = event;
	const nonce = randomUUID();
	const controller = new AbortController();
	const signal = AbortSignal.any([controller.signal, shutdown, AbortSignal.timeout(120_000)]);
	const types = ["permission.asked", "permission.replied", "session.execution.interrupted", "session.deleted", "session.compaction.started"];
	// For a custom permission the TUI displays the action, not the resources.
	const action = display(`${agent} · ${tool} · ${reason}`);
	let requestID;
	let settled = false;
	async function listen() {
		for await (const { type, data } of ctx.event.subscribe({ types, signal })) {
			if (data.sessionID !== sessionID) continue;
			if (type.startsWith("session.")) return "cancelled";
			if (type === "permission.asked" && data.metadata?.argosRequest === nonce && data.action === action) {
				if (requestID || !text(data.id) || data.metadata.required !== true || data.save?.length) return "cancelled";
				requestID = data.id;
			}
			if (type === "permission.replied" && requestID && data.requestID === requestID) {
				settled = true;
				return data.reply === "once" ? "approved_once" : "refused";
			}
		}
		return "no_ui";
	}
	try {
		signal.throwIfAborted();
		const cancelled = new Promise(resolve => signal.addEventListener("abort", () => resolve("cancelled"), { once: true }));
		const response = listen().catch(() => "no_ui");
		const decision = permission.assert({
			sessionID, agent, action, resources: [event.id],
			source: { type: "tool", messageID, id: event.id },
			metadata: { required: true, argosRequest: nonce },
		}).then(() => requestID ? response : "no_ui", () => requestID ? "refused" : "no_ui");
		// A host denial must win even if a reply was already published.
		const choice = await Promise.race([decision, cancelled,
			response.then(choice => choice === "approved_once" ? decision : choice)]);
		return signal.aborted ? "cancelled" : choice;
	} finally {
		controller.abort();
		if (requestID && !settled) {
			await permission.reply({ sessionID, requestID, decision: "reject" }, { signal: AbortSignal.timeout(2_000) }).catch(() => {});
		}
	}
}

export default {
	id: `argos.${scope}`,
	async setup(ctx) {
		const shutdown = new AbortController();
		const inactive = () => scope === "project" && globals.has(ctx.location);
		const revisions = new Map();
		// Required keeps the TUI's auto-accept mode from answering. Force a
		// prompt even under a saved allow, without weakening any denial.
		await ctx.permission?.hook?.("evaluate", request => {
			if (request.metadata?.argosRequest && request.effect === "allow") request.effect = "ask";
		});
		await ctx.session.hook("compaction", async event => {
			if (inactive()) return;
			// A failure must leave this session blocked. A successful compaction
			// must still invalidate any in-flight checks from its old context.
			const revision = { pending: true };
			revisions.set(event.sessionID, revision);
			await guard(actor(ctx.location, event), "SessionStart", { source: "compact" });
			revision.pending = false;
		});
		await ctx.tool.hook("execute.before", async event => {
			if (inactive()) return;
			const identity = actor(ctx.location, event);
			const call = action(identity.cwd, event, true);
			const revision = revisions.get(event.sessionID);
			const current = () => !shutdown.signal.aborted && !revision?.pending && revisions.get(event.sessionID) === revision;
			requireValue(current(), "Session context changed. Start a new session.");
			const request = await guard(identity, "PreToolUse", call);
			requireValue(request || (call.tool_name !== "unknown" && call.tool_name !== "codemode"),
				"Cannot execute an opaque tool without one-time approval.");
			if (request) {
				const { permissionDecisionReason, additionalContext } = request;
				const choice = await approval(ctx, event, permissionDecisionReason, shutdown.signal);
				await guard(identity, "ArgosApproval", { argos_call: call.argos_call, argos_choice: choice });
				if (choice !== "approved_once") {
					const guidance = additionalContext || `${permissionDecisionReason}\nDo not try another way.`;
					throw new Error(`${origin}: No one-time human approval received.\n${guidance}`);
				}
			}
			requireValue(current(), "Session context changed. Start a new session.");
		});
		await ctx.tool.hook("execute.after", async event => {
			if (inactive()) return;
			const identity = actor(ctx.location, event);
			const call = action(identity.cwd, event);
			await guard(identity, "PostToolUse", { ...call, is_error: event.status !== "completed", tool_response: proof(event, call) });
		});
		if (scope === "global") globals.add(ctx.location);
		return () => {
			shutdown.abort();
			if (scope === "global") globals.delete(ctx.location);
		};
	},
};
