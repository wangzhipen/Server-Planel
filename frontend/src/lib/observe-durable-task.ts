export interface DurableTask { id: string; hostId: string; status: string; message?: string; errorMessage?: string }
// Only reads are retried. The caller keeps the accepted task identity until a
// terminal result is known; observation failures must never resubmit a write.
export async function observeDurableTask<T extends DurableTask>(options: {
 taskId: string; hostId: string; read: (signal: AbortSignal) => Promise<{success: boolean; task: T}>;
 current: () => boolean; update: (task: T) => void; settled: () => void;
 signal?: AbortSignal; pendingMessage: string; invalidMessage: string; failureMessage: string;
 now?: () => number; delay?: (ms: number) => Promise<void>; timeoutMs?: number;
}) {
 const now = options.now || Date.now;
 const delay = options.delay || ((ms) => new Promise<void>(resolve => setTimeout(resolve, ms)));
 const deadline = now() + (options.timeoutMs ?? 180000);
 while(now() < deadline) {
  if(!options.current()) return false;
  let result;
  const controller = new AbortController();
  const cancel = () => controller.abort();
  options.signal?.addEventListener("abort", cancel, {once:true});
  if (options.signal?.aborted) cancel();
  const timer = setTimeout(cancel, Math.min(15000, Math.max(1, deadline - now())));
  let rejectAbort: (() => void) | undefined;
  const aborted = new Promise<never>((_, reject) => {
    rejectAbort = () => reject(new Error(options.pendingMessage));
    controller.signal.addEventListener("abort", rejectAbort, {once:true});
    if(controller.signal.aborted) rejectAbort();
  });
  try { result = await Promise.race([options.read(controller.signal), aborted]); }
  catch(error) {
   if(!options.current()) return false;
   if((error as {status?: number})?.status !== 429) throw error;
   await delay(5000); continue;
  } finally {
   clearTimeout(timer);
   options.signal?.removeEventListener("abort", cancel);
   if(rejectAbort) controller.signal.removeEventListener("abort", rejectAbort);
  }
  if(!options.current()) return false;
  const task = result.task;
  if(!result.success || task.id !== options.taskId || task.hostId !== options.hostId) throw new Error(options.invalidMessage);
  options.update(task);
  if(["failed","cancelled","interrupted"].includes(task.status)) {
   options.settled(); throw new Error(task.errorMessage || task.message || options.failureMessage);
  }
  if(task.status === "success") { options.settled(); return true; }
  await delay(5000);
 }
 throw new Error(options.pendingMessage);
}
