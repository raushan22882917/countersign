import { readFileSync } from "node:fs";
import assert from "node:assert/strict";
import { b64, canonical, challenge, digest, visible } from "./core.ts";

const vectors = JSON.parse(readFileSync(new URL("../core/vectors.json", import.meta.url), "utf8"));
for (const v of vectors) {
  const c = canonical(JSON.parse(v.Input));
  assert.equal(c, v.Canonical);
  assert.equal(await digest(c), v.Digest);
  assert.equal(b64(await challenge("approve", v.Digest)), v.Approve);
}
assert.throws(() => canonical(1.5));
assert.throws(() => canonical("\ud800"));
assert.equal(visible("a\u202eb\nc नमस्ते"), "a[U+202E]b[U+000A]c नमस्ते");
console.log(`${vectors.length} shared vectors match`);
