import { describe, expect, it } from "vitest";
import {
  formatOctalMode,
  formatOwnerGroup,
  formatSymbolicMode,
  parseModeBits,
} from "../permissions";

describe("permissions helpers", () => {
  it("formats Unix mode bits as 4-digit octal and symbolic strings", () => {
    expect(formatOctalMode(0o100644)).toBe("0644");
    expect(formatOctalMode(0o755)).toBe("0755");
    expect(formatOctalMode(undefined)).toBe("—");

    expect(formatSymbolicMode(0o100644)).toBe("rw-r--r--");
    expect(formatSymbolicMode(0o755)).toBe("rwxr-xr-x");
    expect(formatSymbolicMode(undefined)).toBe("—");
  });

  it("formats owner and group with numeric fallback", () => {
    expect(formatOwnerGroup({ owner: "www-data", group: "www-data" })).toBe(
      "www-data:www-data"
    );
    expect(formatOwnerGroup({ uid: 33, gid: 33 })).toBe("33:33");
    expect(formatOwnerGroup(null)).toBe("—");
  });

  it("parses valid octal mode inputs and rejects invalid ones", () => {
    expect(parseModeBits("0644")).toBe(0o644);
    expect(parseModeBits("755")).toBe(0o755);
    expect(parseModeBits("0o750")).toBe(0o750);
    expect(parseModeBits("888")).toBeNull();
    expect(parseModeBits("")).toBeNull();
  });
});
