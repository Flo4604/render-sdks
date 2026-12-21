# @floatframe/viewer

Embed a CS2 skin in a React 19 app. The viewer reads a Steam inspect link and renders the item with WebGPU.

```sh
npm install @floatframe/viewer
```

```jsx
"use client";

import { SkinViewer } from "@floatframe/viewer";
import "@floatframe/viewer/styles.css";

export default function Skin() {
  return (
    <SkinViewer
      viewerKey="YOUR_VIEWER_KEY"
      inspectLink="YOUR_STEAM_INSPECT_LINK"
    />
  );
}
```

[Request a viewer key](https://floatframe.gg/viewer) for the domains that will display the viewer. Anyone who visits the page can read that key. Keep your render API key on your server.

In your Steam inventory, select a CS2 skin. Copy the link address of **Inspect in Game**. Pass the entire link to `inspectLink`.

The component reserves 560 pixels of height by default. Change `height` or pass a CSS class with `className`. It loads the renderer after React mounts. The browser must support WebGPU in a secure context. If your site uses a Content Security Policy, allow blob workers and WebAssembly for local shader translation.

## Custom controls

Set `density="host"` to hide the built-in controls. Use the second argument of `onStateChange` to change the view, pattern seed or wear. Keep the callback stable across renders.

```jsx
"use client";

import { useCallback, useRef, useState } from "react";
import { SkinViewer } from "@floatframe/viewer";
import "@floatframe/viewer/styles.css";

export default function Skin({ viewerKey, inspectLink }) {
  const actions = useRef(null);
  const [ready, setReady] = useState(false);
  const update = useCallback((state, controls) => {
    actions.current = controls;
    setReady(state.status === "ready");
  }, []);

  return (
    <>
      <SkinViewer
        viewerKey={viewerKey}
        inspectLink={inspectLink}
        density="host"
        onStateChange={update}
      />
      <button disabled={!ready} onClick={() => actions.current.setMode("front")}>
        Front
      </button>
    </>
  );
}
```

The camera accepts `preview`, `front`, `back` and `3d`. Use `density="viewer"` for a smaller set of built-in controls, or omit `density` for the full interface.
