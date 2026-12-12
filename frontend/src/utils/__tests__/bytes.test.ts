import { describe, expect, it } from "vitest";
import { formatByteSize, parseByteSize } from "../bytes";

describe("bytes utilities", () => {
  it("parses plain bytes and human-readable units", () => {
    expect(parseByteSize("")).toBe(0);
    expect(parseByteSize("0")).toBe(0);
    expect(parseByteSize("512")).toBe(512);
    expect(parseByteSize("1KB")).toBe(1024);
    expect(parseByteSize("10MB")).toBe(10 * 1024 * 1024);
    expect(parseByteSize("5GB")).toBe(5 * 1024 ** 3);
    expect(parseByteSize("2GiB")).toBe(2 * 1024 ** 3);
    expect(parseByteSize("invalid", 42)).toBe(42);
  });

  it("formats byte sizes cleanly", () => {
    expect(formatByteSize(0)).toBe("0");
    expect(formatByteSize(512)).toBe("512B");
    expect(formatByteSize(10 * 1024 * 1024)).toBe("10MB");
    expect(formatByteSize(5 * 1024 ** 3)).toBe("5GB");
  });
});
