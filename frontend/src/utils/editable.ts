const EDITABLE_EXTENSIONS = new Set([
  // Code & templates
  ".js",
  ".mjs",
  ".cjs",
  ".ts",
  ".tsx",
  ".jsx",
  ".vue",
  ".svelte",
  ".py",
  ".go",
  ".rs",
  ".java",
  ".kt",
  ".c",
  ".cpp",
  ".h",
  ".hpp",
  ".cs",
  ".php",
  ".phtml",
  ".rb",
  ".swift",
  ".dart",
  ".lua",
  ".pl",
  ".r",
  ".scala",
  ".clj",
  ".sh",
  ".bash",
  ".zsh",
  ".bat",
  ".ps1",
  ".html",
  ".htm",
  ".css",
  ".scss",
  ".sass",
  ".less",
  ".json",
  ".jsonc",
  ".xml",
  ".svg",
  ".yaml",
  ".yml",
  ".toml",
  ".sql",
  ".graphql",
  ".gql",
  // Text & config
  ".txt",
  ".log",
  ".ini",
  ".cfg",
  ".conf",
  ".env",
  ".htaccess",
  ".htpasswd",
  ".gitignore",
  ".gitattributes",
  ".dockerignore",
  ".editorconfig",
  ".npmrc",
  ".eslintrc",
  ".prettierrc",
  ".csv",
  ".tsv",
  // Markdown
  ".md",
  ".markdown",
]);

const EDITABLE_FILENAMES = new Set([
  "dockerfile",
  "makefile",
  "vagrantfile",
  "license",
  "readme",
  "changelog",
  "procfile",
  "caddyfile",
  ".htaccess",
  ".htpasswd",
  ".gitignore",
  ".gitattributes",
  ".dockerignore",
  ".editorconfig",
  ".env",
]);

const MAX_EDITABLE_BYTES = 10 * 1024 * 1024;

export function isEditableFile(
  item?: {
    name?: string;
    extension?: string;
    type?: string;
    isDir?: boolean;
    size?: number;
  } | null
): boolean {
  if (!item || item.isDir) return false;
  if (typeof item.size === "number" && item.size > MAX_EDITABLE_BYTES) {
    return false;
  }
  if (item.type === "text" || item.type === "textImmutable") {
    return true;
  }

  const ext = (item.extension || "").toLowerCase();
  if (ext && EDITABLE_EXTENSIONS.has(ext)) {
    return true;
  }

  const base = (item.name || "").toLowerCase();
  if (!base) return false;
  if (EDITABLE_FILENAMES.has(base) || base.startsWith(".env.")) {
    return true;
  }
  return false;
}
