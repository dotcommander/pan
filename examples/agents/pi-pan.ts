import { execFile } from "node:child_process";
import { Type } from "@earendil-works/pi-ai";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

const PAN_TIMEOUT_MS = 30_000;
const PAN_MAX_BUFFER = 262_144;

function runPan(args: string[], cwd: string, signal?: AbortSignal): Promise<string> {
  return new Promise((resolve, reject) => {
    execFile(process.env.PAN_AGENT_BIN || "pan", args, {
      cwd,
      signal,
      timeout: PAN_TIMEOUT_MS,
      maxBuffer: PAN_MAX_BUFFER,
    }, (error, stdout, stderr) => {
      if (error) {
        reject(new Error(stderr.trim() || error.message));
      } else {
        resolve(stdout.trimEnd());
      }
    });
  });
}

export default function (pi: ExtensionAPI) {
  pi.registerTool({
    name: "pan_context_brief",
    label: "Find files for a coding task",
    description: "Rank repository files relevant to a task intent before reading or editing code.",
    parameters: Type.Object({
      intent: Type.String({ description: "Short description of the task or question.", minLength: 1, maxLength: 512 }),
      detail: Type.Optional(Type.Union([Type.Literal("paths"), Type.Literal("evidence")], {
        description: "Return compact file paths (default) or fuller ranked evidence.",
      })),
    }),
    annotations: { readOnlyHint: true },
    async execute(_id, { intent, detail }, signal, _update, ctx) {
      const task = intent.trim();
      if (!task) throw new Error("intent must not be empty");
      if (Buffer.byteLength(task, "utf8") > 512) throw new Error("intent must be at most 512 UTF-8 bytes");
      const mode = detail === "evidence" ? "evidence" : "paths";
      const text = await runPan(["--repo", ctx.cwd, "context", "brief", "--detail", mode, "--", task], ctx.cwd, signal);
      return { content: [{ type: "text", text }], details: {} };
    },
  });

  pi.registerTool({
    name: "pan_context_impact",
    label: "Check file blast radius",
    description: "Inspect importers, affected packages, and related tests before modifying a file.",
    parameters: Type.Object({
      file: Type.String({ description: "Repository-relative file path to inspect.", minLength: 1, maxLength: 512 }),
    }),
    annotations: { readOnlyHint: true },
    async execute(_id, { file }, signal, _update, ctx) {
      const target = file.trim();
      if (!target) throw new Error("file must not be empty");
      const text = await runPan(["--repo", ctx.cwd, "context", "impact", "--", target], ctx.cwd, signal);
      return { content: [{ type: "text", text }], details: {} };
    },
  });

  pi.registerTool({
    name: "pan_review_trace",
    label: "Trace a Go code change",
    description: "Find the first caller and relevant test to inspect before editing a named Go function or method.",
    parameters: Type.Object({
      intent: Type.Optional(Type.String({ description: "Proposed change used to recommend one test.", maxLength: 512 })),
      selector: Type.String({ description: "A Go name, file:path.go:Name, or an exact symbol handle.", minLength: 1, maxLength: 512 }),
    }),
    annotations: { readOnlyHint: true },
    async execute(_id, { selector, intent }, signal, _update, ctx) {
      const qualified = /^[^:]+\.go:[^:]+$/.test(selector) ? `file:${selector}` : selector;
      const change = intent?.trim() ?? "";
      if (Buffer.byteLength(change, "utf8") > 512) throw new Error("intent must be at most 512 UTF-8 bytes");
      const args = ["--repo", ctx.cwd, "review", "trace"];
      if (change) args.push(`--intent=${change}`);
      args.push("--", qualified);
      const text = await runPan(args, ctx.cwd, signal);
      return { content: [{ type: "text", text }], details: {} };
    },
  });
}
