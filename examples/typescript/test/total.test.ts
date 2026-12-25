import assert from "node:assert/strict";
import { test } from "node:test";

import { total } from "../src/total.ts";

test("takes 10% off from 100 up", () => {
  assert.equal(total(99), 99);
  assert.equal(total(100), 90);
});
