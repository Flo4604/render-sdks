import type { CSSProperties, ReactElement } from "react";

export type CameraView = "preview" | "front" | "back" | "3d";

export interface ViewerActions {
  setMode(view: CameraView): void;
  setSeed(seed: number): void;
  setWear(wear: number): void;
}
export interface ViewerState {
  status: "idle" | "checking" | "unsupported" | "loading" | "ready" | "error";
  mode: string;
  reloading: boolean;
}
export interface SkinViewerProps {
  /** A read-only viewer key issued for the embedding domain. */
  viewerKey: string;
  /** A complete CS2 inspect link from Steam. */
  inspectLink: string;
  height?: number | string;
  style?: CSSProperties & { "--mv-color-stage"?: string; "--mv-color-accent"?: string };
  className?: string;
  density?: "full" | "viewer" | "host";
  readOnly?: boolean;
  lang?: string;
  onReady?: () => void;
  onError?: (error: Error) => void;
  onStateChange?: (state: ViewerState, actions: ViewerActions) => void;
}
export declare function SkinViewer(props: SkinViewerProps): ReactElement;
