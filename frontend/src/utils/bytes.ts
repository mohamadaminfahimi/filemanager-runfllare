const BYTE_UNITS: Record<string, number> = {
  B: 1,
  K: 1024,
  KB: 1024,
  KIB: 1024,
  M: 1024 ** 2,
  MB: 1024 ** 2,
  MIB: 1024 ** 2,
  G: 1024 ** 3,
  GB: 1024 ** 3,
  GIB: 1024 ** 3,
  T: 1024 ** 4,
  TB: 1024 ** 4,
  TIB: 1024 ** 4,
};

function normalizeDigits(input: string): string {
  return input
    .replace(/[\u06F0-\u06F9]/g, (d) => String(d.charCodeAt(0) - 0x06f0))
    .replace(/[\u0660-\u0669]/g, (d) => String(d.charCodeAt(0) - 0x0660));
}

/**
 * Parses a plain integer byte count or a human-readable size string (e.g.
 * "500MB", "5GB", "10GiB", "0") into bytes using 1024-based units.
 */
export function parseByteSize(input: string, fallback = 0): number {
  const trimmed = normalizeDigits((input ?? "").trim());
  if (!trimmed || trimmed === "0") {
    return 0;
  }

  const match = trimmed.match(/^(\d+(?:\.\d+)?)\s*(B|K|KB|KiB|M|MB|MiB|G|GB|GiB|T|TB|TiB)?$/i);
  if (!match) {
    return fallback;
  }

  const value = parseFloat(match[1]);
  if (!Number.isFinite(value) || value < 0) {
    return fallback;
  }

  const unit = (match[2] ?? "B").toUpperCase();
  const multiplier = BYTE_UNITS[unit] ?? 1;
  return Math.round(value * multiplier);
}

/**
 * Formats a byte count into an editable compact string (e.g. 5368709120 -> "5GB", 0 -> "0").
 */
export function formatByteSize(bytes: number): string {
  if (!bytes || bytes <= 0) {
    return "0";
  }
  const units = ["B", "KB", "MB", "GB", "TB"];
  let size = bytes;
  let unitIndex = 0;
  while (size >= 1024 && unitIndex < units.length - 1) {
    size /= 1024;
    unitIndex++;
  }
  const rounded = Number.isInteger(size) ? size : parseFloat(size.toFixed(2));
  return `${rounded}${units[unitIndex]}`;
}
