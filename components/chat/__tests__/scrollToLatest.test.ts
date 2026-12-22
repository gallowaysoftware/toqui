import { describe, it, expect, vi } from "vitest";
import type { FlatList } from "react-native";
import { scrollToLatest } from "../scrollToLatest";

describe("scrollToLatest", () => {
  it("asks the scroll view under the list, not the list's own estimate", () => {
    const scroller = { scrollToEnd: vi.fn() };
    const list = {
      getScrollResponder: () => scroller,
      scrollToEnd: vi.fn(),
    } as unknown as FlatList;

    scrollToLatest(list, false);
    expect(scroller.scrollToEnd).toHaveBeenCalledWith({ animated: false });
    scrollToLatest(list, true);
    expect(scroller.scrollToEnd).toHaveBeenLastCalledWith({ animated: true });
    expect(list.scrollToEnd).not.toHaveBeenCalled();
  });

  it("does nothing without a list or its scroll view", () => {
    expect(() => scrollToLatest(null, false)).not.toThrow();
    const bare = { getScrollResponder: () => null } as unknown as FlatList;
    expect(() => scrollToLatest(bare, true)).not.toThrow();
  });
});
