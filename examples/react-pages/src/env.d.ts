// Types for what gofront build provides to the app.

// CSS imports are bundled by esbuild.
declare module "*.css";

interface ImportMetaEnv {
  readonly MODE: string;
  readonly PROD: boolean;
  readonly DEV: boolean;
  /** The --base the app was built with, starting and ending with "/". */
  readonly BASE_URL: string;
  /** Set from the environment variable of the same name at build time. */
  readonly GOFRONT_PUBLIC_COMMIT?: string;
}

interface ImportMeta {
  readonly env: ImportMetaEnv;
}
