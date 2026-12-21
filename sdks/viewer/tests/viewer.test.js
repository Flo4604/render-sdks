import test from "node:test";
import assert from "node:assert/strict";
import { createElement } from "react";
import { renderToString } from "react-dom/server";
import { SkinViewer } from "../index.js";

for (const density of ["full", "host"]) {
  test("Server render with " + density + " controls", () => {
    const props = {
      viewerKey: "test-viewer-only",
      inspectLink: "steam://rungame/730/76561202255233023/+csgo_econ_action_preview%20S123A456D789",
      density,
    };
    const html = renderToString(createElement(SkinViewer, props));
    assert.match(html, /560px/);
    assert.ok(!html.includes(props.viewerKey));
    assert.match(html, /Loading 3D viewer/);
  });
}

test("Native React component loads from the package", async () => {
  const { MedalbotViewer } = await import("../dist/viewer.js");
  assert.equal(typeof MedalbotViewer, "function");
});
