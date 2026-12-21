"use client";
import { createElement, lazy, Suspense, useState, useEffect } from "react";

const controls = { theme: false };
const Viewer = lazy(async () => {
  const { MedalbotViewer } = await import("./dist/viewer.js");
  return { default: MedalbotViewer };
});

export function SkinViewer({ viewerKey, inspectLink, height = 560, style, ...props }) {
  const [mounted, setMounted] = useState(false);
  useEffect(() => setMounted(true), []);
  const dimensions = { height, ...style };
  const fallback = createElement("div", {
    style: dimensions,
    className: props.className,
    role: "status",
    "aria-label": "Loading 3D viewer",
  });

  if (!mounted) {
    return fallback;
  }

  return createElement(
    Suspense,
    { fallback },
    createElement(Viewer, {
      ...props,
      api: "https://api.floatframe.gg",
      apiKey: viewerKey,
      steamUrl: inspectLink,
      theme: "dark",
      controls,
      style: dimensions,
    }),
  );
}
