import { beforeEach, describe, expect, it, vi } from "vitest";

const fixture = vi.hoisted(() => ({
  listener: (_event: Record<string, unknown>) => {},
  content: "initial", revision: "r1", writes: [] as string[], posts: [] as Record<string, unknown>[],
  hold: null as Promise<void> | null,
}));
vi.mock("@/desktop/native", () => ({ onNativeEvent: (listener: typeof fixture.listener) => { fixture.listener = listener; } }));
const pages = vi.hoisted(() => ({} as Record<string, Record<string, string>>));
const english = (key: string) => pages[key.split(".")[0]]?.[key.split(".")[1]] ?? key;
vi.mock("@/i18n", () => ({
  definePageMessages: (page: string, _zh: Record<string, string>, en: Record<string, string>) => { pages[page] = en; },
  localize: (_zh: string, en: string) => en,
  translate: (key: string) => english(key),
  useI18n: () => ({ tx: (_zh: string, en: string) => en, t: english }),
}));
vi.mock("@/lib/desktop", () => ({ desktopPost: (post: Record<string, unknown>) => {
  fixture.posts.push(post);
  if (post.t === "editLocal") fixture.listener({ t: "localEditOpened", id: post.id });
} }));
vi.mock("@/lib/file-channel", () => ({
  toBase64: (bytes: Uint8Array) => Buffer.from(bytes).toString("base64"),
  FileChannel: class {
    async request(request: Record<string, unknown>) {
      if (request.action === "read") {
        const hold = fixture.hold; fixture.hold = null;
        if (hold) await hold;
        return { content: fixture.content, revision: fixture.revision, eof: true };
      }
      if (request.expectedRevision !== fixture.revision) throw new Error("FILE_CONFLICT");
      fixture.content = Buffer.from(String(request.data), "base64").toString();
      fixture.revision += "x";
      fixture.writes.push(fixture.content);
      return {};
    }
  },
}));
import { editLocally } from "./local-edits";

beforeEach(() => {
  vi.stubGlobal("window", { setTimeout });
  fixture.content = "initial"; fixture.revision = "r1"; fixture.writes = []; fixture.posts = []; fixture.hold = null;
});
const settle = async () => { for (let i = 0; i < 30; i++) await Promise.resolve(); };
async function open() {
  expect(await editLocally("fixture-host", "/fixture.txt", "fixture.txt", false)).toBe("");
  return fixture.posts.find((post) => post.t === "editLocal")!.id;
}
describe("local edit writes", () => {
  it("serializes writes and drains the latest save after an in-flight upload", async () => {
    const id = await open();
    let release!: () => void;
    fixture.hold = new Promise<void>((resolve) => { release = resolve; });
    fixture.listener({ t: "localEditChanged", id, content: "first" });
    await settle();
    fixture.listener({ t: "localEditChanged", id, content: "middle" });
    fixture.listener({ t: "localEditChanged", id, content: "latest" });
    release(); await settle();
    expect(fixture.writes).toEqual(["first", "latest"]);
    expect(fixture.content).toBe("latest");
    expect(fixture.posts.filter((post) => post.t === "localEditSaved").map((post) => post.content)).toEqual(["first", "latest"]);
  });
  it("does not overwrite a remote change when draining queued saves", async () => {
    const id = await open();
    let release!: () => void;
    fixture.hold = new Promise<void>((resolve) => { release = resolve; });
    fixture.listener({ t: "localEditChanged", id, content: "first" });
    fixture.listener({ t: "localEditChanged", id, content: "latest" });
    fixture.content = "someone else's work"; fixture.revision = "r2";
    release(); await settle();
    expect(fixture.writes).toEqual([]);
    expect(fixture.content).toBe("someone else's work");
  });
  it.each(["\0binary", "bad\uFFFDencoding"])("refuses unsafe remote text %j", async (content) => {
    fixture.content = content;
    expect(await editLocally("fixture-host", "/fixture.txt", "fixture.txt", false)).not.toBe("");
    expect(fixture.posts).toEqual([]);
  });
  it("refuses unsafe saved text before any write", async () => {
    const id = await open();
    fixture.listener({ t: "localEditChanged", id, content: "bad\0data" });
    await settle();
    expect(fixture.writes).toEqual([]);
  });
});
