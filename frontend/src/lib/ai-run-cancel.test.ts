import {afterEach,expect,it,vi} from "vitest";
import {cancelRun} from "./ai-run";
afterEach(()=>vi.unstubAllGlobals());
it.each([401,403,500])("does not report successful cancellation after HTTP %s",async(status)=>{vi.stubGlobal("fetch",vi.fn().mockResolvedValue(new Response("{}",{status})));await expect(cancelRun("fixture")).rejects.toThrow();});
it("does not swallow a network cancellation failure",async()=>{vi.stubGlobal("fetch",vi.fn().mockRejectedValue(new TypeError("offline")));await expect(cancelRun("fixture")).rejects.toThrow("offline");});
it("accepts server cancellation",async()=>{vi.stubGlobal("fetch",vi.fn().mockResolvedValue(new Response(JSON.stringify({success:true,stopped:true}),{status:200})));await expect(cancelRun("fixture")).resolves.toBeUndefined();});

it("keeps an unconfirmed worker observable after HTTP 202",async()=>{vi.stubGlobal("fetch",vi.fn().mockResolvedValue(new Response(JSON.stringify({success:true,stopped:false}),{status:202})));await expect(cancelRun("fixture")).rejects.toThrow("has not stopped");});
