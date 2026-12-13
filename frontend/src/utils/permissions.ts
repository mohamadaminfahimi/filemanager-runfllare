export function formatOctalMode(mode?: number): string {
  if (typeof mode !== "number" || !Number.isFinite(mode)) return "—";
  const perm = mode & 0o7777;
  return perm.toString(8).padStart(4, "0");
}

export function formatSymbolicMode(mode?: number): string {
  if (typeof mode !== "number" || !Number.isFinite(mode)) return "—";
  const p = mode & 0o777;
  const bits = [
    p & 0o400 ? "r" : "-",
    p & 0o200 ? "w" : "-",
    p & 0o100 ? "x" : "-",
    p & 0o040 ? "r" : "-",
    p & 0o020 ? "w" : "-",
    p & 0o010 ? "x" : "-",
    p & 0o004 ? "r" : "-",
    p & 0o002 ? "w" : "-",
    p & 0o001 ? "x" : "-",
  ];
  return bits.join("");
}

export function formatOwnerGroup(
  item?: {
    owner?: string;
    group?: string;
    uid?: number;
    gid?: number;
  } | null
): string {
  if (!item) return "—";
  const owner =
    item.owner ?? (typeof item.uid === "number" ? String(item.uid) : "");
  const group =
    item.group ?? (typeof item.gid === "number" ? String(item.gid) : "");
  if (!owner && !group) return "—";
  if (owner && group) return `${owner}:${group}`;
  return owner || group;
}

export function parseModeBits(octalStr: string): number | null {
  const cleaned = octalStr.trim().replace(/^0[oO]/, "");
  if (!/^[0-7]{3,4}$/.test(cleaned)) return null;
  const val = parseInt(cleaned, 8);
  if (!Number.isFinite(val) || val < 0 || val > 0o7777) return null;
  return val;
}
