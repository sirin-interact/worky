import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import type { RunCommands, RunReceipt } from "./runs.ts";

test("Go and TypeScript agree on plan, decision and hint JSON", () => {
  const fixtures = JSON.parse(readFileSync(new URL("../testdata/runs.json", import.meta.url), "utf8"));
  const create: RunCommands["run.create"]["params"] = {
    storeId: "store_first", commandId: "save-draft",
    plan: {
      projectId: "p_example", title: "승인 흐름", base: "main", limit: 1,
      tasks: [{
        id: "verify", name: "검증", mode: "check", verify: ["git", "status", "--short"],
        verifyTimeoutSeconds: 90, approval: true,
      }],
    },
  };
  const resolve: RunCommands["decision.resolve"]["params"] = {
    storeId: create.storeId, commandId: "approve-result", runId: "r_example",
    taskId: create.plan.tasks[0].id, attemptId: "a_example", generation: 2,
    decisionId: "d_example", artifactId: "a32db27ae132e01400af63499ce6bb39021eaee7", choice: "approve",
  };
  const hint: RunReceipt = { runId: resolve.runId, seq: 17 };
  assert.deepEqual(fixtures, { "run.create": create, "decision.resolve": resolve, "run.changed": hint });
});
