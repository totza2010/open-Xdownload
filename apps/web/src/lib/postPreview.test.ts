import { describe, expect, it } from "vitest";
import { parseSharedLink } from "./postPreview";

describe("parseSharedLink", () => {
  it("finds a post link inside text shared from the X app", () => {
    expect(parseSharedLink("", "Look at this https://x.com/JUNO1n/status/1234567890?s=20&t=abc")).toEqual({
      type: "post",
      id: "1234567890",
      screenName: "JUNO1n",
      url: "https://x.com/JUNO1n/status/1234567890",
    });
  });

  it("accepts twitter.com, mobile links and /i/web posts", () => {
    expect(parseSharedLink("https://mobile.twitter.com/a_b/status/42/photo/1")).toMatchObject({ type: "post", id: "42", screenName: "a_b" });
    expect(parseSharedLink("x.com/i/web/status/77")).toEqual({ type: "post", id: "77", screenName: "", url: "https://x.com/i/web/status/77" });
  });

  it("maps profile links to preview lists", () => {
    expect(parseSharedLink("https://x.com/someone")).toEqual({ type: "list", kind: "user_media", input: "someone" });
    expect(parseSharedLink("https://x.com/someone/media")).toEqual({ type: "list", kind: "user_media", input: "someone" });
    expect(parseSharedLink("https://x.com/someone/likes")).toEqual({ type: "list", kind: "likes", input: "someone" });
    expect(parseSharedLink("https://x.com/someone/with_replies")).toEqual({ type: "list", kind: "user_tweets", input: "someone" });
    expect(parseSharedLink("https://x.com/i/bookmarks")).toEqual({ type: "list", kind: "bookmarks", input: "" });
  });

  it("accepts a bare handle and ignores anything else", () => {
    expect(parseSharedLink("@someone")).toEqual({ type: "list", kind: "user_media", input: "someone" });
    expect(parseSharedLink("https://x.com/home")).toBeNull();
    expect(parseSharedLink("https://example.com/a/status/1")).toBeNull();
    expect(parseSharedLink(null, undefined, "")).toBeNull();
  });
});
