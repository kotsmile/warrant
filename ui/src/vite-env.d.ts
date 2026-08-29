/// <reference types="vite/client" />

// The deployed image tag, baked at build time by the Dockerfile (ARG UI_VERSION)
// and shown in the sidebar so a rollout is visibly confirmable.
interface ImportMetaEnv {
  readonly VITE_UI_VERSION?: string;
}

interface ImportMeta {
  readonly env: ImportMetaEnv;
}
