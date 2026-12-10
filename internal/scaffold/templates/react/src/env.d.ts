// Types for what gofront provides to the app.

// CSS imports are bundled by esbuild.
declare module "*.css";

interface ImportMetaEnv {
  /** "development" under gofront dev, "production" in gofront build. */
  readonly MODE: string;
  readonly PROD: boolean;
  readonly DEV: boolean;
  /** The --base the app is served under, starting and ending with "/". */
  readonly BASE_URL: string;
  // Environment variables named GOFRONT_PUBLIC_* are exposed as well:
  // readonly GOFRONT_PUBLIC_API_URL?: string;
}

interface ImportMeta {
  readonly env: ImportMetaEnv;
}
