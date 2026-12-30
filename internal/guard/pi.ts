// Created by: argos connect pi
// Pi delivers tool_call after tool_execution_start, before the tool runs.
import { execFile } from "node:child_process";
import { createHash } from "node:crypto";
import { homedir } from "node:os";
import { basename, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import type { ExtensionAPI, ExtensionContext, ToolCallEvent } from "@earendil-works/pi-coding-agent";

const executable = fileURLToPath(new URL("ARGOS_PATH", import.meta.url));
// Windows cannot start the npm launcher by itself, so Node does.
const [program, ...launcher] = executable.endsWith(".js") ? ["node", executable] : [executable];
const hookScope = "ARGOS_SCOPE";
const origin = `Argos [${hookScope}]`;
type Verdict = { block: true; reason: string } | undefined;
type Answer = { permissionDecision: "deny" | "ask"; permissionDecisionReason: string; additionalContext?: string };

// Only share the same live dispatch across the two loaded extensions.
const dispatch = Symbol.for("argos.pi.dispatch.v1");
type Checks = WeakMap<object, { scope: string; key: string; digest: string; result: Promise<Verdict>; active: () => boolean }>;
const checks = (globalThis as typeof globalThis & { [dispatch]?: Checks })[dispatch] ??= new WeakMap();

async function guard(payload: string): Promise<Answer | undefined> {
	const { promise, resolve, reject } = Promise.withResolvers<string>();
	const child = execFile(program, [...launcher, "guard", `--scope=${hookScope}`], { timeout: 20_000, windowsHide: true }, (error, stdout) => {
		if (error) reject(error);
		else resolve(stdout);
	});
	child.stdin!.on("error", reject).end(payload);
	const stdout = await promise;
	if (!stdout.trim()) return;
	const answer = JSON.parse(stdout).hookSpecificOutput;
	if (!answer) throw new Error("Invalid Argos response");
	return answer;
}

function message(ctx: ExtensionContext, hook_event_name: string, fields: object) {
	const session_id = ctx.sessionManager.getSessionId();
	return JSON.stringify({ hook_event_name, argos_adapter: "pi", session_id, cwd: ctx.cwd, ...fields });
}

// Pi's file tools accept @paths and file URLs. They are local paths, not
// virtual agent addresses. Report the same target without mutating the call.
function target(cwd: string, input: string) {
	const path = input.replace(/[\u00a0\u2000-\u200a\u202f\u205f\u3000]/g, " ").replace(/^@/, "");
	if (path.startsWith("file://")) return fileURLToPath(path);
	if (path === "~" || path.startsWith("~/")) return resolve(homedir(), "." + path.slice(1));
	return resolve(cwd, path);
}

export default function (pi: ExtensionAPI) {
	const calls = new Map<string, { digest: string; result: Promise<Verdict> }>();
	let dialogs = Promise.resolve();
	let sequence = 0;
	let generation = 0;
	let synchronized = true;
	function reset() {
		generation++;
		calls.clear();
	}
	async function report(ctx: ExtensionContext, hook_event_name: string, fields = {}) {
		try {
			await guard(message(ctx, hook_event_name, fields));
		} catch {
			// Dropping a read cannot grant access. Dropping a user restriction
			// or context change could, so do not continue with stale state.
			if (hook_event_name !== "PostToolUse") synchronized = false;
			const message = `${origin} could not record ${hook_event_name}.`;
			if (ctx.hasUI) ctx.ui.notify(message, "error");
			else console.error(message);
		}
	}
	pi.on("session_start", async (event, ctx) => {
		reset();
		await report(ctx, "SessionStart", { source: event.reason });
	});
	pi.on("session_compact", async (_event, ctx) => {
		reset();
		await report(ctx, "SessionStart", { source: "compact" });
	});
	// Moving to a different branch can discard the messages containing a read.
	pi.on("session_tree", async (_event, ctx) => {
		reset();
		await report(ctx, "SessionEnd");
	});
	pi.on("session_shutdown", async (_event, ctx) => {
		reset();
		await report(ctx, "SessionEnd");
	});
	pi.on("input", async (event, ctx) => {
		// Do not treat extension messages or expanded templates as user orders.
		if (event.source === "extension") return;
		reset();
		await report(ctx, "UserPromptSubmit", { prompt: event.text });
	});
	pi.on("agent_settled", async (_event, ctx) => {
		reset();
		await report(ctx, "Stop");
	});

	// Pi sends execution_end even for a blocked call, which has no tool_result.
	// A new execution with a reused provider ID must always be checked again.
	pi.on("tool_execution_start", (event) => { calls.delete(event.toolCallId); });
	pi.on("tool_execution_end", (event) => { calls.delete(event.toolCallId); });
	pi.on("tool_result", async (event, ctx) => {
		calls.delete(event.toolCallId);
		// Nested reads return to the calling tool, not necessarily to the model.
		if (event.parentToolCallId || event.toolName !== "read" || event.isError !== false) return;
		const { input, content, details } = event;
		if (input.offset != null || input.limit != null || typeof input.path !== "string") return;
		// Pi attaches details.truncation to clipped results and no details to a full read.
		if (details != null || content.length !== 1 || content[0].type !== "text") return;
		const path = target(ctx.cwd, input.path);
		if (basename(path) !== "SKILL.md") return;
		await report(ctx, "PostToolUse", {
			tool_name: "read", tool_input: { path }, tool_response: { content: content[0].text },
		});
	});

	async function inspect(event: ToolCallEvent, ctx: ExtensionContext, payload: string): Promise<Verdict> {
		const session = ctx.sessionManager.getSessionId();
		const start = generation;
		const stale = () => start !== generation || session !== ctx.sessionManager.getSessionId() || ctx.signal?.aborted;
		const changed = { block: true, reason: `${origin}: The session changed or the action was cancelled.` } as const;
		const answer = await guard(payload);
		if (stale()) return changed;
		if (!answer) return;
		const reason = answer.permissionDecisionReason || `${origin}: Refused`;
		if (answer.permissionDecision !== "ask") return { block: true, reason };
		const blocked = answer.additionalContext ? `${origin}: ${answer.additionalContext}` : `${reason}\nDo not try another way.`;
		// RPC has a UI too, but a program answering a dialog is not the user.
		if (ctx.mode !== "tui" || !ctx.hasUI) {
			return { block: true, reason: `${blocked}\nThere is nobody to ask.` };
		}
		const result = dialogs.then(async (): Promise<Verdict> => {
			if (stale()) return changed;
			const tool = event.toolName.replace(/[^a-zA-Z0-9_.-]/g, "?").slice(0, 64);
			const once = "Yes, only this time";
			const choice = await ctx.ui.select(`Argos #${++sequence} · ${tool}\n${reason}\nAllow this action?`,
				["No", once], { signal: ctx.signal, blockedKind: "permission" });
			if (stale()) return changed;
			if (choice !== once) return { block: true, reason: `${blocked}\nThe user did not approve this action.` };
		});
		dialogs = result.then(() => {}, () => {});
		return result;
	}

	pi.on("tool_call", (event, ctx) => {
		if (!synchronized) return { block: true, reason: `${origin} lost session state. Start a new session.` };
		const { toolName, toolCallId, input } = event;
		let tool_input = input;
		if ("path" in input && typeof input.path === "string" &&
			["read", "write", "edit", "grep", "find", "ls"].includes(toolName)) {
			tool_input = { ...input, path: target(ctx.cwd, input.path) };
		}
		const payload = message(ctx, "PreToolUse", { tool_name: toolName, tool_input });
		const digest = createHash("sha256").update(JSON.stringify([ctx.mode, ctx.hasUI, event.parentToolCallId]))
			.update(payload).digest("hex");
		const other = checks.get(event);
		if (other && other.scope !== hookScope && other.key === toolCallId && other.digest === digest && other.active()) {
			return other.result;
		}
		const prior = calls.get(toolCallId);
		const result = prior?.digest === digest ? prior.result : inspect(event, ctx, payload).catch((): Verdict => ({
			block: true, reason: `${origin} could not verify this action or obtain approval.`,
		}));
		if (toolCallId) {
			calls.set(toolCallId, { digest, result });
			checks.set(event, { scope: hookScope, key: toolCallId, digest, result, active: () => calls.get(toolCallId)?.result === result });
		}
		return result;
	});
}
