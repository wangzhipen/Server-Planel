import {describe,it,expect,vi} from "vitest";
import {observeDurableTask} from "./observe-durable-task";
describe("accepted task observation",()=>{
 const task={id:"t",hostId:"h",status:"success"};
 function options(read:any) {let time=0; return {taskId:"t",hostId:"h",read,current:()=>true,update:vi.fn(),settled:vi.fn(),pendingMessage:"pending",invalidMessage:"wrong task",failureMessage:"failed",now:()=>time,delay:async(ms:number)=>{time+=ms},timeoutMs:10000};}
 it("rate-limited reads resume the same accepted task",async()=>{
  const read=vi.fn().mockRejectedValueOnce({status:429}).mockResolvedValue({success:true,task});
  const o=options(read); expect(await observeDurableTask(o)).toBe(true); expect(read).toHaveBeenCalledTimes(2); expect(o.settled).toHaveBeenCalledOnce();
 });
 it("unknown results preserve accepted identity and forbid false success",async()=>{
  const o=options(vi.fn().mockRejectedValue({status:429}));
  await expect(observeDurableTask(o)).rejects.toThrow("pending"); expect(o.settled).not.toHaveBeenCalled();
 });
 it("rejects another host and discards responses after context change",async()=>{
  const o=options(async()=>({success:true,task:{...task,hostId:"other"}}));
  await expect(observeDurableTask(o)).rejects.toThrow("wrong task"); expect(o.settled).not.toHaveBeenCalled();
  let current=true; const stale=options(async()=>{current=false;return {success:true,task};});stale.current=()=>current;
  expect(await observeDurableTask(stale)).toBe(false); expect(stale.update).not.toHaveBeenCalled();
 });
 it("bounds a hanging GET without abandoning the accepted task",async()=>{
  vi.useFakeTimers();
  try {
   const o=options(()=>new Promise(()=>{})); o.timeoutMs=25;
   const result=expect(observeDurableTask(o)).rejects.toThrow("pending");
   await vi.advanceTimersByTimeAsync(25); await result;
   expect(o.settled).not.toHaveBeenCalled(); expect(vi.getTimerCount()).toBe(0);
  } finally {vi.useRealTimers();}
 });
 it("only a confirmed terminal failure permits another submission",async()=>{
  const o=options(async()=>({success:true,task:{...task,status:"failed",message:"registry unavailable"}}));
  await expect(observeDurableTask(o)).rejects.toThrow("registry unavailable");expect(o.settled).toHaveBeenCalledOnce();
 });
});
