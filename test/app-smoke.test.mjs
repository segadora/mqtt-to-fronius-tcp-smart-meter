import { test } from "node:test";
import assert from "node:assert/strict";

// app.js is DOM glue; in node it cannot run (no document). What this
// test guards is the module *graph*: if any import app.js relies on
// fails to resolve or fails to provide an export, the eval fails with
// a SyntaxError instead of a ReferenceError - which is how commit
// cc4cdeb's predecessor shipped a page whose every click did nothing
// (app.js imported `incIp` that compose-parse didn't export).
test("app.js module graph resolves (only the missing DOM stops it)", async () => {
  let error;
  try {
    await import("../public/app.js");
  } catch (err) {
    error = err;
  }
  assert.ok(error, "importing app.js should fail in node (no document)");
  assert.ok(
    error instanceof ReferenceError,
    `expected ReferenceError (document is not defined), got ${error?.constructor?.name}: ${error?.message}`,
  );
});
