// Created by: argos connect omp
// Asks Argos before each action of the agent. What Argos cannot verify is not executed.
import { spawn } from "node:child_process";

type Answer = {
	hookSpecificOutput?: { permissionDecision?: "deny" | "ask"; permissionDecisionReason?: string; additionalContext?: string };
};

function argos(event: object): Promise<Answer> {
	return new Promise((resolve, reject) => {
		const child = spawn("argos", ["guard"], { stdio: ["pipe", "pipe", "pipe"], timeout: 20_000 });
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
		child.stdin.end(JSON.stringify(event));
	});
}

// Subagents keep their files in the folder of the session that started them, and follow what
// the user asked in it.
function session(ctx: any): string {
	const file: string = ctx.sessionManager.getSessionFile?.() ?? "";
	return file.match(/_([0-9a-f]{8}-[0-9a-f-]{27})/)?.[1] ?? ctx.sessionManager.getSessionId();
}

export default function (pi: any) {
	const say = async (ctx: any, hook_event_name: string, prompt?: string) => {
		try {
			return await argos({ hook_event_name, session_id: session(ctx), cwd: ctx.cwd, prompt });
		} catch (error) {
			if (ctx.hasUI) ctx.ui.notify(`Argos: ${(error as Error).message}`, "error");
			return {};
		}
	};
	// The text as the user typed it. Only a run without a terminal lacks this event.
	pi.on("input", async (event: any, ctx: any) => {
		await say(ctx, "UserPromptSubmit", event.text);
	});
	pi.on("before_agent_start", async (event: any, ctx: any) => {
		if (ctx.agent?.kind === "main" && !ctx.hasUI) await say(ctx, "UserPromptSubmit", event.prompt);
	});
	pi.on("agent_end", async (_event: any, ctx: any) => {
		if (ctx.agent?.kind === "main") await say(ctx, "Stop");
	});
	pi.on("tool_call", async (event: any, ctx: any) => {
		let answer: Answer;
		try {
			answer = await argos({
				hook_event_name: "PreToolUse",
				session_id: session(ctx),
				cwd: ctx.cwd,
				tool_name: event.toolName,
				tool_input: event.input,
			});
		} catch (error) {
			return { block: true, reason: `Argos could not verify this action: ${(error as Error).message}` };
		}
		const { permissionDecision: decision, permissionDecisionReason: reason = "Refused by Argos" } = answer.hookSpecificOutput ?? {};
		if (!decision) return;
		if (decision === "ask") {
			// "No" comes first: an Enter meant for something else must not approve.
			const allow = "Yes, only this time";
			if (ctx.hasUI && (await ctx.ui.select(`${reason}\n\nAllow this action?`, ["No", allow])) === allow) return;
			return { block: true, reason: `${reason}\n${ctx.hasUI ? "The user refused." : "There is nobody to ask."} Do not try another way.` };
		}
		return { block: true, reason };
	});
}
