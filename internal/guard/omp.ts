// Created by: argos connect omp
// Asks Argos before each action of the agent. What Argos cannot verify is not executed.
import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { fileURLToPath } from "node:url";
import type { ExtensionAPI, ExtensionContext, ReadToolResultEvent, ToolCallEvent, ToolResultEvent } from "@oh-my-pi/pi-coding-agent";

const executable = fileURLToPath(new URL("ARGOS_PATH", import.meta.url));
// Windows cannot start the npm launcher by itself, so Node does.
const [program, ...launcher] = executable.endsWith(".js") ? ["node", executable] : [executable];
const hookScope = "ARGOS_SCOPE";
const origin = `Argos [${hookScope}]`;

type Answer = {
	hookSpecificOutput?: {
		permissionDecision?: "deny" | "ask";
		permissionDecisionReason?: string;
		additionalContext?: string;
		argosCreate?: { id: string; rule: string; folder: string };
		argosLogCall?: string;
		argosLogError?: boolean;
	};
};

type Verdict = { block: true; reason: string } | undefined;

// Two loaded copies can see the very same dispatch. Share only an actual
// pending check, never infer that another extension ran from files on disk.
const dispatch = Symbol.for("argos.omp.dispatch.v1");
type Checks = WeakMap<object, { scope: string; key: string; digest: string; result: Promise<Verdict>; active: () => boolean }>;
const checks = (globalThis as typeof globalThis & { [dispatch]?: Checks })[dispatch] ??= new WeakMap();

function argos(event: object | string): Promise<Answer> {
	return new Promise((resolve, reject) => {
		const child = spawn(program, [...launcher, "guard", `--scope=${hookScope}`], { stdio: ["pipe", "pipe", "pipe"], timeout: 20_000, windowsHide: true });
		let out = "";
		let problem = "";
		child.stdout.on("data", (data) => (out += data));
		child.stderr.on("data", (data) => (problem += data));
		child.stdin.on("error", () => {});
		child.on("error", reject);
		child.on("close", (code) => {
			if (code !== 0) return reject(new Error(problem.trim() || `argos guard ended with ${code}`));
			try {
				resolve(out.trim() ? JSON.parse(out) : {});
			} catch (error) {
				reject(error);
			}
		});
		child.stdin.end(typeof event === "string" ? event : JSON.stringify(event));
	});
}

// Subagents keep their files in the folder of the session that started them, and follow what
// the user asked in it.
function session(ctx: ExtensionContext): string {
	const file: string = ctx.sessionManager.getSessionFile?.() ?? "";
	return file.match(/_([0-9a-f]{8}-[0-9a-f-]{27})/)?.[1] ?? ctx.sessionManager.getSessionId();
}

function actor(ctx: ExtensionContext) {
	return { session_id: session(ctx), agent_id: ctx.agent?.id, cwd: ctx.cwd, argos_adapter: "omp", argos_log: true };
}

// Two installed scopes can receive the same lifecycle event. Both still
// enforce policy, but only the first submits the event for logging.
const logDispatch = Symbol.for("argos.omp.log.v1");
const logged = (globalThis as typeof globalThis & { [logDispatch]?: WeakSet<object> })[logDispatch] ??= new WeakSet();
function lifecycle(event: object, ctx: ExtensionContext) {
	const first = !logged.has(event);
	logged.add(event);
	return { ...actor(ctx), argos_log: first };
}

function successfulRead(event: ToolResultEvent): event is ReadToolResultEvent {
	return event.toolName === "read" && event.isError === false;
}

// Only report the text returned by read. In particular, never reopen the file to
// supply evidence: it could have changed, or the agent may have seen only a page.
function skillRead({ input, content, details }: ReadToolResultEvent) {
	if (input.offset != null || input.limit != null || typeof input.path !== "string") return;
	if (content.length !== 1 || content[0]?.type !== "text") return;
	if (details?.isDirectory || details?.suffixResolution || details?.displayReadTargets || details?.summary ||
		details?.truncation || details?.meta?.truncation || details?.meta?.limits) return;

	let path = details?.raw ? input.path.replace(/:raw$/, "") : input.path;
	let text = content[0].text;
	if (/^skill:\/\/[^/:?#]+(?:\/SKILL\.md)?$/.test(path)) {
		// A global skill can shadow a project skill. Use the file OMP actually resolved.
		if (!details?.resolvedPath?.startsWith("/") || !details.resolvedPath.endsWith("/SKILL.md")) return;
		path = details.resolvedPath;
		if (!details.raw) {
			const header = `[Skill file: ${path}]\n`;
			if (!text.startsWith(header)) return;
			text = text.slice(header.length);
		}
	} else if (path.includes("://") || !/(^|\/)SKILL\.md$/.test(path)) return;

	// OMP can number rows as N|text or [path#TAG] followed by N:text.
	if (details?.rowPrefixes) text = text.replace(/^\[.+#[0-9A-F]{4}\]\n/, "").replace(/^\d+[:|]/gm, "");
	const display = details?.displayContent;
	if (display && (display.startLine !== 1 || text !== display.text)) return;
	return { tool_name: "read", tool_input: { path }, tool_response: { content: text } };
}

export default function (pi: ExtensionAPI) {
	// A provider can reuse call IDs. Match the actor and payload too, and
	// forget the decision as soon as the call starts executing.
	const calls = new Map<string, { digest: string; result: Promise<Verdict> }>();
	const logCalls = new Map<string, string>();
	let warned = false;
	function logWarning(ctx: ExtensionContext) {
		if (warned) return;
		warned = true;
		const message = `${origin}: Could not record an OMP session event. Check .argos/logs/omp permissions.`;
		if (ctx.hasUI && ctx.ui.notify) ctx.ui.notify(message, "warning");
		else console.error(message);
	}
	let grants = new Set<string>();
	let dialogs = Promise.resolve();
	let sequence = 0;
	function reset() {
		calls.clear();
		logCalls.clear();
		warned = false;
		grants = new Set();
	}
	function callKey(ctx: ExtensionContext, id: string) {
		return JSON.stringify([ctx.sessionManager.getSessionId(), ctx.agent?.kind, ctx.agent?.id, id]);
	}
	pi.on("session_start", async (event, ctx) => {
		if (ctx.agent?.kind === "main") await say(ctx, { hook_event_name: "SessionStart", ...lifecycle(event, ctx) });
	});
	pi.on("session_switch", async (event, ctx) => {
		reset();
		if (ctx.agent?.kind === "main") await say(ctx, { hook_event_name: "SessionStart", ...lifecycle(event, ctx) });
	});
	pi.on("session_clear", reset);
	pi.on("tool_execution_start", (event, ctx) => { calls.delete(callKey(ctx, event.toolCallId)); });
	const say = async (ctx: ExtensionContext, event: object) => {
		try {
			const answer = await argos(event);
			if (answer.hookSpecificOutput?.argosLogError) logWarning(ctx);
			return true;
		} catch (error) {
			const message = `${origin}: ${(error as Error).message}`;
			if (ctx.hasUI) ctx.ui.notify(message, "error");
			else console.error(message);
			return false;
		}
	};
	// The text as the user typed it. Only a run without a terminal lacks this event.
	pi.on("input", async (event, ctx) => {
		calls.clear();
		await say(ctx, { hook_event_name: "UserPromptSubmit", ...lifecycle(event, ctx), prompt: event.text });
	});
	pi.on("before_agent_start", async (event, ctx) => {
		if (ctx.agent?.kind === "main" && !ctx.hasUI) {
			await say(ctx, { hook_event_name: "UserPromptSubmit", ...lifecycle(event, ctx), prompt: event.prompt });
		}
	});
	pi.on("agent_end", async (_event, ctx) => {
		calls.clear();
		if (ctx.agent?.kind === "main") await say(ctx, { hook_event_name: "Stop", ...actor(ctx) });
	});
	pi.on("tool_result", async (event, ctx) => {
		const key = callKey(ctx, event.toolCallId);
		calls.delete(key);
		const id = logCalls.get(key);
		logCalls.delete(key);
		const read = successfulRead(event) ? skillRead(event) : undefined;
		if (id || read) await say(ctx, {
			hook_event_name: "PostToolUse", ...actor(ctx), ...read, argos_call: id, is_error: event.isError,
		});
	});

	// A lost read cannot grant access. A lost compaction could keep stale access,
	// so deliver it before checking another action of that OMP session.
	const pending = new Map<string, object>();
	pi.on("session_compact", async (_event, ctx) => {
		reset();
		const id = ctx.sessionManager.getSessionId();
		const event = { hook_event_name: "SessionStart", ...lifecycle(_event, ctx), source: "compact" };
		pending.set(id, event);
		if (await say(ctx, event)) pending.delete(id);
	});
	pi.on("session_shutdown", async (_event, ctx) => {
		reset();
		pending.delete(ctx.sessionManager.getSessionId());
		if (ctx.agent?.kind === "main") await say(ctx, { hook_event_name: "SessionEnd", ...lifecycle(_event, ctx) });
	});
	async function inspect(event: ToolCallEvent, ctx: ExtensionContext, payload: string): Promise<Verdict> {
		const current = grants;
		const id = ctx.sessionManager.getSessionId();
		const compact = pending.get(id);
		if (compact) {
			await argos(compact);
			pending.delete(id);
		}
		const whoCalled = actor(ctx);
		const key = callKey(ctx, event.toolCallId);
		const answer = await argos(payload);
		const { permissionDecision: decision, permissionDecisionReason: reason = `${origin}: Refused`,
			additionalContext, argosCreate, argosLogCall, argosLogError } = answer.hookSpecificOutput ?? {};
		if (argosLogError) logWarning(ctx);
		function allow() {
			if (argosLogCall) logCalls.set(key, argosLogCall);
			return undefined;
		}
		async function record(choice: string) {
			if (!argosLogCall) return;
			try {
				const logged = await argos({ hook_event_name: "ArgosApproval", ...whoCalled, argos_call: argosLogCall, argos_choice: choice });
				if (logged.hookSpecificOutput?.argosLogError) logWarning(ctx);
			} catch {
				logWarning(ctx);
			}
		}
		if (!decision) return allow();
		if (decision !== "ask") return { block: true, reason };
		const blocked = additionalContext ? `${origin}: ${additionalContext}` : `${reason}\nDo not try another way.`;
		if (!ctx.hasUI) {
			await record("no_ui");
			return { block: true, reason: `${blocked}\nThere is nobody to ask.` };
		}

		// Keep parallel calls from replacing each other's dialogs. Only the
		// guard can identify a single, scoped creation after checking all rules.
		const scope = ctx.agent?.kind === "main" && event.toolName === "write" ? argosCreate : undefined;
		const grant = scope && JSON.stringify([id, ctx.agent?.id, ctx.cwd, scope.id]);
		const prompt = async (): Promise<Verdict> => {
			if (current !== grants || id !== ctx.sessionManager.getSessionId()) {
				return { block: true, reason: `${origin}: The session changed before approval.` };
			}
			if (grant && current.has(grant)) {
				await record("reused");
				if (current !== grants || id !== ctx.sessionManager.getSessionId()) {
					return { block: true, reason: `${origin}: The session changed during approval.` };
				}
				return allow();
			}
			const tool = event.toolName.replace(/[^a-zA-Z0-9_.-]/g, "?").slice(0, 64);
			const language = event.toolName === "eval" ? event.input.language : undefined;
			const label = language === "py" ? " (Python)" : language === "js" ? " (JavaScript)" : "";
			const who = ctx.agent?.kind === "main" ? "main agent" : "subagent";
			const title = `Argos #${++sequence} · ${who} · ${tool}${label}`;
			const once = "Yes, only this time";
			const remember = "Yes, for this session";
			const limit = scope ? `Session: ${scope.rule} in ${scope.folder}/ only (no subfolders).\n` : additionalContext ? "" : "This action only.\n";
			// Enter, Esc, and an unrecognized answer must never grant access.
			const choice = await ctx.ui.select(`${title}\n${reason}\n${limit}Allow this action?`,
				scope ? ["No", once, remember] : ["No", once]);
			await record(choice === once ? "approved_once" : grant && choice === remember ? "approved_session"
				: choice === "No" ? "refused" : "cancelled");
			if (current !== grants || id !== ctx.sessionManager.getSessionId()) {
				return { block: true, reason: `${origin}: The session changed during approval.` };
			}
			if (choice === once) return allow();
			if (grant && choice === remember) {
				current.add(grant);
				return allow();
			}
			return { block: true, reason: `${blocked}\nThe user did not approve this action.` };
		};
		const result = dialogs.then(prompt);
		dialogs = result.then(() => {}, () => {});
		return result;
	}

	pi.on("tool_call", (event, ctx) => {
		const payload = JSON.stringify({
			hook_event_name: "PreToolUse", ...actor(ctx),
			tool_name: event.toolName, tool_input: event.input,
		});
		const key = event.toolCallId && callKey(ctx, event.toolCallId);
		const digest = key && createHash("sha256").update(JSON.stringify([ctx.hasUI, event.parentToolCallId])).update(payload).digest("hex");
		const other = checks.get(event);
		if (other && other.scope !== hookScope && other.key === key && other.digest === digest && other.active()) {
			return other.result;
		}
		const prior = key ? calls.get(key) : undefined;
		const result = prior && prior.digest === digest ? prior.result : inspect(event, ctx, payload).catch((): Verdict => ({
			block: true, reason: `${origin} could not verify this action or obtain approval.`,
		}));
		if (key) {
			calls.set(key, { digest, result });
			checks.set(event, { scope: hookScope, key, digest, result, active: () => calls.get(key)?.result === result });
		}
		return result;
	});
}
