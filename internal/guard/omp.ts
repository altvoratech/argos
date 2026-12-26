// Created by: argos connect omp
// Asks Argos before each action of the agent. What Argos cannot verify is not executed.
import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { fileURLToPath } from "node:url";
import type { ExtensionAPI, ExtensionContext, ReadToolResultEvent, ToolCallEvent, ToolResultEvent } from "@oh-my-pi/pi-coding-agent";

const executable = fileURLToPath(new URL("ARGOS_PATH", import.meta.url));
const hookScope = "ARGOS_SCOPE";
const origin = `Argos [${hookScope}]`;

type Answer = {
	hookSpecificOutput?: {
		permissionDecision?: "deny" | "ask";
		permissionDecisionReason?: string;
		argosCreate?: { id: string; rule: string; folder: string };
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
		const child = spawn(executable, ["guard", `--scope=${hookScope}`], { stdio: ["pipe", "pipe", "pipe"], timeout: 20_000 });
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
	return { session_id: session(ctx), agent_id: ctx.agent?.id, cwd: ctx.cwd };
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
	let grants = new Set<string>();
	let dialogs = Promise.resolve();
	let sequence = 0;
	function reset() {
		calls.clear();
		grants = new Set();
	}
	function callKey(ctx: ExtensionContext, id: string) {
		return JSON.stringify([ctx.sessionManager.getSessionId(), ctx.agent?.kind, ctx.agent?.id, id]);
	}
	pi.on("session_switch", reset);
	pi.on("session_clear", reset);
	pi.on("tool_execution_start", (event, ctx) => { calls.delete(callKey(ctx, event.toolCallId)); });
	const say = async (ctx: ExtensionContext, event: object) => {
		try {
			await argos(event);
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
		await say(ctx, { hook_event_name: "UserPromptSubmit", ...actor(ctx), prompt: event.text });
	});
	pi.on("before_agent_start", async (event, ctx) => {
		if (ctx.agent?.kind === "main" && !ctx.hasUI) {
			await say(ctx, { hook_event_name: "UserPromptSubmit", ...actor(ctx), prompt: event.prompt });
		}
	});
	pi.on("agent_end", async (_event, ctx) => {
		calls.clear();
		if (ctx.agent?.kind === "main") await say(ctx, { hook_event_name: "Stop", ...actor(ctx) });
	});
	pi.on("tool_result", async (event, ctx) => {
		calls.delete(callKey(ctx, event.toolCallId));
		if (!successfulRead(event)) return;
		const read = skillRead(event);
		if (read) await say(ctx, { hook_event_name: "PostToolUse", ...actor(ctx), ...read });
	});

	// A lost read cannot grant access. A lost compaction could keep stale access,
	// so deliver it before checking another action of that OMP session.
	const pending = new Map<string, object>();
	pi.on("session_compact", async (_event, ctx) => {
		reset();
		const id = ctx.sessionManager.getSessionId();
		const event = { hook_event_name: "SessionStart", ...actor(ctx), source: "compact" };
		pending.set(id, event);
		if (await say(ctx, event)) pending.delete(id);
	});
	pi.on("session_shutdown", async (_event, ctx) => {
		reset();
		pending.delete(ctx.sessionManager.getSessionId());
		if (ctx.agent?.kind === "main") await say(ctx, { hook_event_name: "SessionEnd", session_id: session(ctx) });
	});
	async function inspect(event: ToolCallEvent, ctx: ExtensionContext, payload: string): Promise<Verdict> {
		const current = grants;
		const id = ctx.sessionManager.getSessionId();
		const compact = pending.get(id);
		if (compact) {
			await argos(compact);
			pending.delete(id);
		}
		const answer = await argos(payload);
		const { permissionDecision: decision, permissionDecisionReason: reason = `${origin}: Refused`, argosCreate } =
			answer.hookSpecificOutput ?? {};
		if (!decision) return;
		if (decision !== "ask") return { block: true, reason };
		if (!ctx.hasUI) return { block: true, reason: `${reason}\nThere is nobody to ask. Do not try another way.` };

		// Keep parallel calls from replacing each other's dialogs. Only the
		// guard can identify a single, scoped creation after checking all rules.
		const scope = ctx.agent?.kind === "main" && event.toolName === "write" ? argosCreate : undefined;
		const grant = scope && JSON.stringify([id, ctx.agent?.id, ctx.cwd, scope.id]);
		const prompt = async (): Promise<Verdict> => {
			if (current !== grants || id !== ctx.sessionManager.getSessionId()) {
				return { block: true, reason: `${origin}: The session changed before approval.` };
			}
			if (grant && current.has(grant)) return;
			const tool = event.toolName.replace(/[^a-zA-Z0-9_.-]/g, "?").slice(0, 64);
			const language = event.toolName === "eval" ? event.input.language : undefined;
			const label = language === "py" ? " (Python)" : language === "js" ? " (JavaScript)" : "";
			const who = ctx.agent?.kind === "main" ? "main agent" : "subagent";
			const title = `Argos #${++sequence} · ${who} · ${tool}${label}`;
			const once = "Yes, only this time";
			const remember = "Yes, for this session";
			const limit = scope ? `Session: ${scope.rule} in ${scope.folder}/ only (no subfolders).` : "This action only.";
			// Enter, Esc, and an unrecognized answer must never grant access.
			const choice = await ctx.ui.select(`${title}\n${reason}\n${limit}\nAllow this action?`,
				scope ? ["No", once, remember] : ["No", once]);
			if (current !== grants || id !== ctx.sessionManager.getSessionId()) {
				return { block: true, reason: `${origin}: The session changed during approval.` };
			}
			if (choice === once) return;
			if (grant && choice === remember) {
				current.add(grant);
				return;
			}
			return { block: true, reason: `${reason}\nThe user refused. Do not try another way.` };
		};
		const result = dialogs.then(prompt);
		dialogs = result.then(() => {}, () => {});
		return result;
	}

	pi.on("tool_call", (event, ctx) => {
		const payload = JSON.stringify({
			hook_event_name: "PreToolUse", argos_adapter: "omp", ...actor(ctx),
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
