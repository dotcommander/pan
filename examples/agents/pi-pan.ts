import { execFile } from "node:child_process";
import { Type } from "@earendil-works/pi-ai";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

export default function (pi: ExtensionAPI) {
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
      const result = await new Promise<string>((resolve, reject) => {
        execFile(process.env.PAN_AGENT_BIN || "pan", args, {
          cwd: ctx.cwd,
          signal,
          timeout: 30_000,
          maxBuffer: 262_144,
        }, (error, stdout, stderr) => {
          if (error) {
            reject(new Error(stderr.trim() || error.message));
          } else {
            resolve(stdout.trimEnd());
          }
        });
      });
      return { content: [{ type: "text", text: result }], details: {} };
    },
  });
}
