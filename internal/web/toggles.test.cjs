// Run with node --test internal/web/toggles.test.cjs (no dependencies).
const test = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");

for (const kind of ["read", "star"]) {
  test(kind + " button describes the next submitted action", async () => {
    let submit;
    vm.runInNewContext(fs.readFileSync(__dirname + "/templates/app.js", "utf8"), {
      document: {
        addEventListener(event, listener) { if (event === "submit") submit = listener; },
        getElementById() { return null; },
      },
      window: { addEventListener() {} },
      fetch: async () => ({ type: "opaqueredirect" }),
      FormData: class {},
    });
    const input = { value: "1" };
    const button = { setAttribute(key, value) { this[key] = value; } };
    const target = {
      dataset: { kind },
      classList: { contains: () => true },
      querySelector: (selector) => selector === "button" ? button : input,
      closest: () => null,
    };
    for (const active of [true, false]) {
      submit({ target, preventDefault() {} });
      await new Promise(setImmediate);
      assert.equal(button.disabled, false);
      assert.equal(input.value, active ? "0" : "1");
      if (kind === "star") {
        assert.equal(button["aria-pressed"], String(active));
        assert.equal(button.textContent, active ? "unstar" : "star");
      } else {
        assert.equal(button.textContent, active ? "mark unread" : "mark read");
      }
    }
  });
}
