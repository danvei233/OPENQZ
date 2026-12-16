interface ImportMetaEnv {
  readonly DEV: boolean;
  readonly VITE_OPENICE_DEBUG_API: boolean;
}

interface ImportMeta {
  readonly env: ImportMetaEnv;
}
