import { lazy, Suspense, useRef, useState, type ReactNode } from "react";
import { Copy, MoreHorizontal, Pencil, Plus, RefreshCw, Search, Trash2 } from "lucide-react";
import { DataTable } from "@/components/data-table";
import { FilterBar, PageActions } from "@/components/page-shell";
import { Segmented } from "@/components/ui/segmented";
import { Alert } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Combobox } from "@/components/ui/combobox";
import { DateRangePicker, presetRange } from "@/components/ui/date-range-picker";
import { DropdownMenu } from "@/components/ui/dropdown-menu";
import { Field } from "@/components/ui/field";
import { Form } from "@/components/ui/form";
import { Input } from "@/components/ui/input";
import { Progress } from "@/components/ui/progress";
import { RadioGroup } from "@/components/ui/radio-group";
import { Select } from "@/components/ui/select";
import { Skeleton, SkeletonCard, SkeletonRows } from "@/components/ui/skeleton";
import { EmptyState, LoadingState } from "@/components/ui/states";
import { Stepper } from "@/components/ui/stepper";
import { Switch } from "@/components/ui/switch";
import { DatabaseCreateWizard } from "@/pages/database-create-wizard";
import { draftFor, SiteForm } from "@/pages/operations/site-form";
import { ColorInput, Slider } from "@/components/ui/slider";
import { PlainButton } from "@/components/ui/plain-button";
import { defaultTagColor } from "@/lib/color-values";
import { Textarea } from "@/components/ui/textarea";
import { Tooltip } from "@/components/ui/tooltip";
import { metricColor, seriesColor, toneColor } from "@/lib/chart-colors";
import { useTheme } from "@/themes/theme-provider";
import { ProviderPauseLine } from "@/pages/ai/provider-pause";
import { ContextMeter } from "@/components/ai-context-meter";
import { WorkspacePicker } from "@/components/ai-workspace/workspace-picker";
import { SidePanel } from "@/pages/ai/side-panel";
import { AgentTable } from "@/pages/ai/agent-table";
import { PermissionModePicker, type PermissionMode } from "@/pages/ai/permission-mode";
import { PlanCard } from "@/pages/ai/plan-card";
import { RewindMenu } from "@/pages/ai/rewind-menu";
import { InterjectionBubble, InterjectionQueue } from "@/pages/ai/interjections";
import type { EditorLSP } from "@/components/ai-workspace/editor-lsp";
import type { StagedFile } from "@/lib/ai-review";
import { PermissionsDialog } from "@/pages/ai/permissions-dialog";
import { CostDialog } from "@/pages/ai/cost-dialog";
import { TaskBudgetCard } from "@/pages/ai/task-budget-card";
import { ExtensionsDialog, type ExtensionsTab } from "@/pages/ai/extensions-dialog";
import { ReferenceChips, useAtMenu } from "@/pages/ai/at-references";
import { BUILTIN_SLASH, slashEntries, type BuiltinSlash, type Extensions } from "@/lib/ai-slash";
import type { AtReference } from "@/lib/ai-at-references";
import { PromptMenu } from "@/components/ai-prompts";
import "@/i18n/pages/ai-extensions";
import { useI18n } from "@/i18n";
import { ToolCard } from "@/pages/ai/tool-cards";
import { ConversationTabs, SessionDot } from "@/pages/ai/conversation-tabs";
import type { SessionState } from "@/lib/ai-sessions";
import { AISettingsBody } from "@/desktop/ai-settings";
import { panelChecklist, parsePanel, type ProjectMemory } from "@/lib/ai-side-panel";

const LazyCodeEditor = lazy(() => import("@/components/ai-workspace/code-editor").then((module) => ({ default: module.CodeEditor })));

const editorSampleText = ["package main", "", "import \"fmt\"", "", "func handleLogin() error {", "\tfmt.Println(\"login\")", "\treturn check()", "}", "", "func main() {", "\t_ = handleLogin()", "}", ""].join("\n");

// A language server in the page: problems, hover and definitions for the sample.
const sampleLSP: EditorLSP = {
  query: async (op) => {
    if (op === "diagnostics") return { supported: true, running: true, server: "gopls", problems: [{ path: "main.go", line: 7, column: 9, severity: "error", message: "undefined: check", source: "compiler", code: "UndeclaredName" }, { path: "main.go", line: 11, column: 2, severity: "warning", message: "result of handleLogin is discarded" }] };
    if (op === "hover") return { supported: true, running: true, server: "gopls", hover: ["```go", "func handleLogin() error", "```", "", "handleLogin checks the session."].join("\n") };
    if (op === "definition") return { supported: true, running: true, definitions: [{ path: "main.go", line: 5, column: 6 }] };
    return { supported: true, running: true, server: "gopls" };
  },
  clean: () => true,
  onDefinition: (place) => { (window as unknown as { lastDefinition?: unknown }).lastDefinition = place; },
};

const sampleExtensions: Extensions = {
  skills: [
    { name: "release", description: "Tag, build and publish a release of this project", source: "workspace", workspaceId: "ws1", dir: ".server-panel/skills/release", files: ["scripts/tag.sh", "notes.md"] },
    { name: "code-review", description: "A checklist for reviewing changes: correctness, security, errors, tests", source: "builtin" },
    { name: "deploy-checklist", description: "Before and after a deploy: build, back up, verify, roll back", source: "builtin" },
  ],
  commands: [
    { name: "ship", description: "Release to production", argumentHint: "<version>", body: "Release $ARGUMENTS", source: "workspace", workspaceId: "ws1" },
    { name: "standup", description: "Summarise yesterday's commits", body: "Summarise", source: "user" },
  ],
  mcp: [
    { key: "ws:ws1:github", name: "github", source: "workspace", workspaceId: "ws1", transport: "stdio", command: "npx", args: ["-y", "@modelcontextprotocol/server-github"], cwd: String.raw`D:\code\shop`, runsOn: "client", fingerprint: "f1", envNames: ["GITHUB_TOKEN"], headerNames: [], approved: false, changed: false },
    { key: "user:dev1:docs", name: "docs", source: "user", transport: "http", url: "http://localhost:3333/mcp", runsOn: "client", fingerprint: "f2", envNames: [], headerNames: ["Authorization"], approved: true, changed: false, serverName: "docs", toolNames: ["search", "read_page"] },
    { key: "ws:ws2:local", name: "local", source: "workspace", workspaceId: "ws2", transport: "stdio", command: "python", args: ["server.py"], runsOn: "panel", fingerprint: "f3", envNames: [], headerNames: [], approved: false, changed: true, problem: "A local-process (command) MCP server can only run in a workspace on your own computer" },
  ],
};

function ExtensionsSample() {
  const { t } = useI18n();
  const [tab, setTab] = useState<ExtensionsTab | null>(null);
  const [input, setInput] = useState("Why does @");
  const [references, setReferences] = useState<AtReference[]>([{ kind: "file", workspaceId: "ws1", path: "src/main.go", label: "src/main.go" }]);
  const inputRef = useRef<HTMLTextAreaElement | null>(null);
  const items = [{ role: "tool", content: "", tool: { toolName: "run_command", status: "error", result: { error: "exit 1: go test ./... failed" } } }];
  const atMenu = useAtMenu({ input, setInput, inputRef, workspaces: [{ id: "ws1", hostId: "", root: "/srv/shop", git: true, writable: true }], items, references, setReferences, toast: () => undefined, sample: { tree: { ".": "src/\nweb/\ngo.mod  (1 KB)\nmain.go  (3 KB)\nREADME.md  (2 KB)" }, terminals: [{ workspaceId: "ws1", id: "t1", name: "dev server", shell: "bash", dir: "/srv/shop", alive: true, runId: "r1" }] } });
  const titles = Object.fromEntries(BUILTIN_SLASH.map((name) => [name, t(`aiExtensions.slash${name[0].toUpperCase()}${name.slice(1)}`)])) as Record<BuiltinSlash, string>;
  return (
    <div className="space-y-4" data-testid="extensions-sample">
      <div className="flex flex-wrap gap-2">
        <Button size="sm" variant="outline" onClick={() => setTab("skills")} data-testid="open-extensions-skills">Skills</Button>
        <Button size="sm" variant="outline" onClick={() => setTab("commands")}>Commands</Button>
        <Button size="sm" variant="outline" onClick={() => setTab("mcp")} data-testid="open-extensions-mcp">MCP</Button>
        <Button size="sm" variant="outline" onClick={() => setTab("git")} data-testid="open-extensions-git">Git</Button>
      </div>
      <ExtensionsDialog open={tab !== null} onOpenChange={(open) => { if (!open) setTab(null); }} tab={tab || "skills"} onTab={setTab} conversationId="" onUseCommand={() => setTab(null)} sample={sampleExtensions} gitSample={[{ platform: "github", login: "octo-dev", hint: "••••9f2c", createdAt: "2026-11-20T08:00:00Z" }]} />
      <div className="relative mt-[24rem] h-px max-w-2xl" data-testid="slash-menu-sample">
        <PromptMenu prompts={slashEntries("", titles, sampleExtensions.commands).slice(0, 7)} active={1} onPick={() => undefined} onManage={() => undefined} />
      </div>
      <div className="relative mt-[20rem] max-w-2xl rounded-2xl border bg-card pt-1" data-testid="at-menu-sample">
        {atMenu.menu}
        <ReferenceChips references={references} onRemove={(label) => setReferences((current) => current.filter((item) => item.label !== label))} />
        <Textarea ref={inputRef} value={input} onChange={(event) => setInput(event.target.value)} onKeyDown={(event) => { atMenu.onKeyDown(event); }} className="min-h-[3rem] border-0 shadow-none" />
      </div>
      <div className="h-64" />
    </div>
  );
}

function EditorLSPSample() {
  const [text, setText] = useState(editorSampleText);
  const [reveal, setReveal] = useState<{ line: number; column: number; seq: number }>();
  const lsp: EditorLSP = { ...sampleLSP, onDefinition: (place) => { sampleLSP.onDefinition(place); if (place) setReveal({ line: place.line, column: place.column, seq: Date.now() }); } };
  return (
    <div className="h-72 max-w-3xl overflow-hidden rounded-xl border" data-testid="editor-lsp-sample">
      <Suspense fallback={null}><LazyCodeEditor path="main.go" value={text} onChange={setText} onSave={() => undefined} lsp={lsp} reveal={reveal} /></Suspense>
    </div>
  );
}

/** The pause line two minutes before it asks again, and as it asks. */
function ProviderPauseSample() {
  const [now] = useState(() => Date.now());
  return (
    <div className="max-w-2xl space-y-2">
      <ProviderPauseLine item={{ key: "p1", role: "assistant", content: "", pending: true, status: "provider_paused", pauseUntil: now + 125_000, pauseRunId: "run-sample", pauseCount: 2 }} now={now} />
      <ProviderPauseLine item={{ key: "p2", role: "assistant", content: "", pending: true, status: "provider_paused", pauseUntil: now - 1, pauseRunId: "run-sample", pauseCount: 3 }} now={now} />
    </div>
  );
}


/** The chat's work panel with a run that changed files, and an empty one. */
function ClientAISample() {
  const Row = ({ label, hint, children }: { label: string; hint?: string; children: React.ReactNode }) => (
    <div className="flex items-center justify-between gap-6 py-2.5"><div className="min-w-0"><p className="text-body-sm font-medium">{label}</p>{hint && <p className="mt-0.5 text-xs text-muted-foreground">{hint}</p>}</div><div className="shrink-0">{children}</div></div>
  );
  const ai = { connected: true, deviceId: "abc123def456ghi7", bash: true, shell: "auto", defaultShell: "bash", folders: [{ id: "f1", path: String.raw`D:\code\shop` }], sites: ["docs.example.com"], terminals: [{ id: "t0123456789", name: "dev server", folder: String.raw`D:\code\shop`, shell: "bash", keep: true, created: 2 }], agentsDir: String.raw`C:\Users\me\.server-panel\agents`, agents: ["db-expert.md", "security-review.md"], extensionsDir: String.raw`C:\Users\me\.server-panel`, skills: ["release"], mcpServers: ["github"] };
  return (
    <div className="flex flex-wrap gap-4">
      <div data-testid="client-ai-sample" className="w-[34rem] max-w-full rounded-xl border p-4"><AISettingsBody Row={Row} ai={ai} /></div>
      <div className="w-[34rem] max-w-full rounded-xl border p-4"><AISettingsBody Row={Row} ai={{ ...ai, connected: false, bash: false, shell: "bash", folders: [], sites: [], terminals: [], agents: [] }} /></div>
    </div>
  );
}

// DA6: the permission mode next to the message box, a plan from plan mode,
// and a card that offers "always allow this kind".
function PermissionsSample() {
  const [mode, setMode] = useState<PermissionMode>("default");
  const [review, setReview] = useState(true);
  const [dialog, setDialog] = useState(false);
  const [costOpen, setCostOpen] = useState(false);
  const tx = (zh: string, en: string) => en || zh;
  const plan = { toolName: "plan_present", status: "success", host: "", result: { status: "presented", title: "Move the API to port 8443", plan: ["1. Change `server.listen` in `config.yaml`", "2. Restart the service", "3. Check `curl -k https://localhost:8443/health`", "", "**Risk:** clients on 8080 stop working."].join("\n") } };
  const reviewTool = { toolName: "review_findings", status: "success", host: "", result: { scope: "uncommitted changes in /srv/shop", summary: "The discount endpoint works but trusts the client for the amount.", findings: [
    { severity: "high", file: "server/discounts.go", line: 42, title: "The discount amount comes from the request", detail: "applyDiscount uses body.amount instead of looking the code up, so anyone can send any discount.", fix: "Look the code up in the discounts table and use its stored amount." },
    { severity: "medium", file: "server/discounts.go", line: 18, title: "Expired codes are accepted", detail: "expires_at is read but never compared with now.", fix: "Reject codes whose expires_at is in the past." },
    { severity: "low", file: "src/cart.ts", line: 7, title: "Unused import", fix: "Remove the import of formatPrice." },
  ] } };
  const card = { toolName: "run_command", status: "confirmation_required", host: "", result: { confirmationToken: "gallery-token", summary: "npm run build", command: "npm run build", risk: "L2", rule: { rule: "run_command(npm run *)", scope: "workspace", workspaceId: "ws1" }, hooks: [{ command: "./guard.sh", exitCode: 0, output: "ok" }] } };
  return (
    <div className="space-y-3" data-testid="permissions-sample">
      <div className="flex flex-wrap items-center gap-2">
        <PermissionModePicker value={mode} onChange={setMode} autoOff={false} review={review} onReview={() => setReview((value) => !value)} />
        <PermissionModePicker value="plan" onChange={() => undefined} autoOff compact />
        <PermissionModePicker value="auto" onChange={() => undefined} autoOff={false} compact />
        <Button size="sm" variant="outline" onClick={() => setDialog(true)} data-testid="open-permissions-sample">Permissions dialog</Button>
        <span className="text-micro text-muted-foreground"><RewindMenu onPick={() => undefined} /></span>
        <PermissionsDialog open={dialog} onOpenChange={setDialog} workspaceId="ws-gallery" sandboxSample={{ id: "ws-gallery", backend: "host", sandbox: "nonet" }} />
        <Button size="sm" variant="outline" onClick={() => setCostOpen(true)} data-testid="open-cost-sample">Usage and budget</Button>
        <CostDialog open={costOpen} onOpenChange={setCostOpen} conversationId="sample" sample={{ usage: [{ providerId: "p1", model: "claude-opus-5-5", purpose: "chat", requests: 41, tokens: 1_840_000, cost: 21.4 }, { providerId: "p1", model: "claude-haiku-5-5", purpose: "agent", requests: 18, tokens: 620_000, cost: 0.92 }, { providerId: "p2", model: "local-qwen", purpose: "summary", requests: 6, tokens: 52_000 }], budget: { maxTokens: 3_000_000, maxCost: 25, tokens: 2_512_000, cost: 22.32, currency: "USD", unpriced: 1 } }} />
      </div>
      <div className="max-w-2xl space-y-3 rounded-xl border bg-card pb-3" data-testid="interjection-sample">
        <InterjectionQueue queued={[{ key: "q1", id: "ij_1", content: "Also check the disk usage on /var", urgent: false }, { key: "q2", id: "ij_2", content: "Stop reading the logs, the problem is the certificate", urgent: true }, { key: "q3", late: true, content: "Then write a short summary", urgent: false }]} onWithdraw={() => undefined} />
        <div className="px-3"><InterjectionBubble text="Also check the disk usage on /var" /></div>
      </div>
      <PlanCard tool={plan} latest busy={false} onRun={() => undefined} onRefine={() => undefined} />
      <ToolCard tool={card} hostName={() => ""} tx={tx} now={Date.now()} onConfirm={() => undefined} onAllowAlways={() => undefined} onReject={() => undefined} busy={false} />
      <div className="max-w-2xl space-y-2" data-testid="task-budget-sample">
        <TaskBudgetCard tool={{ toolName: "task_budget", status: "success", result: { level: "warning", percent: 83, tokens: 2_512_000, maxTokens: 3_000_000, cost: 20.8, maxCost: 25, currency: "USD" } }} conversationId="sample" latest={false} busy={false} onAsk={() => undefined} onOpen={() => setCostOpen(true)} />
        <TaskBudgetCard tool={{ toolName: "task_budget", status: "success", result: { level: "reached", percent: 100, tokens: 3_004_000, maxTokens: 3_000_000 } }} conversationId="sample" latest busy={false} onAsk={() => undefined} onOpen={() => setCostOpen(true)} />
      </div>
      <div data-testid="review-findings-sample"><ToolCard tool={reviewTool} hostName={() => ""} tx={tx} now={Date.now()} onConfirm={() => undefined} onReject={() => undefined} onAsk={() => undefined} busy={false} /></div>
    </div>
  );
}

function SidePanelSample() {
  const [now] = useState(() => Date.now());
  const started = new Date(now - 47 * 60_000).toISOString();
  const panel = parsePanel({ panel: {
    run: { id: "run-sample", title: "Build the shop", status: "running", steps: 63, waiting: 0, tokens: 1_200_000, startedAt: started, updatedAt: started, live: true, todo: { items: [{ title: "Read the existing structure", status: "done" }, { title: "Write the backend API", status: "in_progress" }, { title: "Front-end pages", status: "pending" }, { title: "Deploy and check", status: "pending" }] } },
    runs: 2, compactions: 2, added: 330, removed: 58,
    files: [
      { workspaceId: "ws1", path: "src/App.tsx", kind: "M", added: 120, removed: 14, changeIds: ["a"] },
      { workspaceId: "ws1", path: "server/api.go", kind: "A", added: 210, removed: 0, changeIds: ["b"] },
      { workspaceId: "ws1", path: "old/legacy.js", kind: "D", added: 0, removed: 44, changeIds: ["c"] },
      { workspaceId: "ws1", path: "docs/notes.md", kind: "R", toPath: "docs/archive/notes.md", added: 0, removed: 0, changeIds: ["d"] },
      { workspaceId: "wt1", path: "server/discounts.go", kind: "A", added: 86, removed: 0, changeIds: ["e"] },
      { workspaceId: "wt1", path: "server/discounts_test.go", kind: "A", added: 40, removed: 0, changeIds: ["f"] },
    ],
    workspaces: [{ id: "ws1", hostId: "h1", root: "/srv/shop", git: true, writable: true }, { id: "wt1", hostId: "h1", root: "/srv/shop/.server-panel/worktrees/discount-code-a2c4e6", git: true, writable: true, parentId: "ws1", branch: "sp/discount-code-a2c4e6" }, { id: "wt2", hostId: "h1", root: "/srv/shop/.server-panel/worktrees/cart-cleanup-b7d1f0", git: true, writable: true, parentId: "ws1", branch: "sp/cart-cleanup-b7d1f0" }],
    staged: 2,
    agents: [
      { id: "a1", agent: "explore", title: "Find where orders are priced", status: "done", tools: 9, tokens: 41_200, budget: 150_000, startedAt: new Date(now - 6 * 60_000).toISOString(), finishedAt: new Date(now - 5 * 60_000).toISOString() },
      { id: "a2", agent: "general", title: "Add the discount code endpoint", status: "running", writes: true, worktree: { workspaceId: "wt1", branch: "sp/discount-code-a2c4e6" }, tools: 14, lastTool: "run_test", tokens: 88_000, budget: 150_000, startedAt: new Date(now - 3 * 60_000).toISOString() },
      { id: "a3", agent: "review", title: "Review the cart changes", status: "queued", tools: 0, tokens: 0, budget: 150_000, startedAt: new Date(now - 3 * 60_000).toISOString() },
      { id: "a4", agent: "explore", title: "Check the payment webhooks", status: "over_budget", tools: 31, tokens: 150_000, budget: 150_000, startedAt: new Date(now - 9 * 60_000).toISOString(), finishedAt: new Date(now - 7 * 60_000).toISOString(), error: "Used up its share of the token budget; the conclusion may be incomplete" },
    ],
  } });
  const state = { panel, checklist: panelChecklist([], panel.run), browser: { url: "http://localhost:5173/cart", title: "Shop · Cart", problems: 2 },
    terminals: [
      { workspaceId: "ws1", id: "t0123456789", name: "dev server", shell: "bash", dir: "/srv/shop", alive: true, runId: "run-1" },
      { workspaceId: "ws1", id: "t0123456788", name: "tests", shell: "bash", dir: "/srv/shop", alive: false, exit: 1, runId: "run-1" },
    ],
    reloadTerminals: () => undefined,
    terminalSample: { t0123456789: "$ npm run dev\n\n> shop@1.0.0 dev\n> vite\n\n  VITE v5.4.2  ready in 412 ms\n\n  ➜  Local:   http://localhost:5173/\n" } as Record<string, string> | undefined,
    memorySample: { files: [{ path: "AGENTS.md", size: 2140, truncated: false }], limit: 200, memories: [
      { id: "m1", content: "The API listens on port 3000; the front end proxies /api to it", source: "assistant" as const, updatedAt: started },
      { id: "m2", content: "Deploy with ws_deploy to the shop host, never by hand", source: "user" as const, updatedAt: started },
    ] } as ProjectMemory | undefined,
    reviewSample: [
      { id: "stg_1", path: "src/cart.ts", kind: "edit", conversationId: "sample", runId: "run-sample", updatedAt: started, added: 3, removed: 1, hunks: [{ index: 0, line: 12, lines: ["  export function total(items: Item[]) {", "-   return items.reduce((sum, item) => sum + item.price, 0);", "+   const subtotal = items.reduce((sum, item) => sum + item.price * item.qty, 0);", "+   return applyDiscount(subtotal);", "  }"] }, { index: 1, line: 40, lines: ["  ", "+ export const FREE_SHIPPING = 99;"] }] },
      { id: "stg_2", path: "src/discount.ts", kind: "create", conversationId: "sample", runId: "run-sample", updatedAt: started, added: 6, removed: 0, hunks: [{ index: 0, line: 1, lines: ["+ export function applyDiscount(value: number) {", "+   return value;", "+ }"] }] },
    ] as StagedFile[] | undefined,
    worktreeSample: true as boolean | undefined,
    tick: "sample",
    conversationId: "sample",
    open: true, setOpen: () => undefined, inline: true, reload: () => undefined, available: true };
  const empty = { ...state, panel: parsePanel({ panel: { runs: 1, run: { id: "run-2", title: "Question", status: "done", steps: 2, waiting: 0, tokens: 3_400, startedAt: started, updatedAt: started, finishedAt: new Date(now - 46 * 60_000).toISOString() }, workspaces: [{ id: "ws2", hostId: "h1", root: "/srv/blog", git: false, writable: true }] } }), checklist: undefined, browser: undefined, terminals: [], memorySample: { files: [], memories: [], limit: 200 } };
  return (
    <div className="flex flex-wrap gap-4">
      <div className="flex h-[640px] overflow-hidden rounded-xl border"><SidePanel state={state} contextUsage={{ tokens: 96_000, window: 200_000, working: 133_616, compactions: 2, notes: 3 }} now={now} busy onAsk={() => undefined} /></div>
      <div className="flex h-[360px] overflow-hidden rounded-xl border"><SidePanel state={empty} contextUsage={null} now={now} busy={false} onAsk={() => undefined} /></div>
      <div className="w-[520px] overflow-hidden rounded-xl border bg-card text-xs"><AgentTable result={{ agents: [
        { id: "a1", agent: "explore", title: "Find where orders are priced", status: "done", tokens: 41_200, elapsedMs: 62_000, answer: "Prices are computed in server/pricing.go:48 (priceOrder), called from the cart handler at server/cart.go:112 and the checkout at server/checkout.go:73. Discounts are not applied anywhere yet." },
        { id: "a2", agent: "general", title: "Add the discount code endpoint", status: "done", tokens: 96_500, elapsedMs: 241_000, worktree: { workspaceId: "wt1", branch: "sp/discount-code-a2c4e6", root: "/srv/shop/.server-panel/worktrees/discount-code-a2c4e6" }, answer: "Added POST /api/discounts/apply in server/discounts.go with tests; go test ./... passes." },
        { id: "a4", agent: "explore", title: "Check the payment webhooks", status: "over_budget", tokens: 150_000, elapsedMs: 133_000, answer: "Partial: two of three webhooks verify signatures.", error: "Used up its share of the token budget; the conclusion may be incomplete" },
      ] }} /></div>
    </div>
  );
}
function ConversationTabsSample() {
  const [active, setActive] = useState("c2");
  const [tabs, setTabs] = useState(["c1", "c2", "c3", "c4", "c5"]);
  const titles = new Map([["c1", "Build the shop"], ["c2", "Why is web01 slow?"], ["c3", "Renew the certificates on all hosts"], ["c4", "Blog migration"], ["c5", ""]]);
  const states = new Map<string, SessionState>([["c1", "running"], ["c3", "waiting"], ["c4", "done"], ["c5", "failed"]]);
  return (
    <div className="space-y-3">
      <div className="w-[640px] max-w-full overflow-hidden rounded-xl border bg-background">
        <ConversationTabs tabs={tabs} active={active} titles={titles} states={states} onOpen={setActive} onClose={(id) => setTabs((list) => list.filter((tab) => tab !== id))} onNew={() => undefined} />
        <div className="h-16" />
      </div>
      <div className="flex items-center gap-4 text-xs">{(["running", "waiting", "done", "failed"] as const).map((state) => <span key={state} className="flex items-center gap-1.5"><SessionDot state={state} />{state}</span>)}</div>
    </div>
  );
}
/** Every shared component in its states, for reviewing the interface
 * (delivery plan 3.3). Only in development builds: /dev/components. */
export function DevComponentsPage() {
  const { theme, toggleTheme } = useTheme();
  const [density, setDensity] = useState<"compact" | "comfortable" | "spacious">(() => document.documentElement.classList.contains("density-compact") ? "compact" : document.documentElement.classList.contains("density-spacious") ? "spacious" : "comfortable");
  const applyDensity = (value: typeof density) => {
    setDensity(value);
    document.documentElement.classList.toggle("density-compact", value === "compact");
    document.documentElement.classList.toggle("density-spacious", value === "spacious");
  };
  const [on, setOn] = useState(true);
  const [size, setSize] = useState(13);
  const [site, setSite] = useState(() => draftFor());
  const [colour, setColour] = useState(defaultTagColor);
  const [plan, setPlan] = useState<"daily" | "weekly" | "never">("daily");
  const [host, setHost] = useState("web-01");
  const [range, setRange] = useState(() => presetRange("24h"));
  const [name, setName] = useState("");
  return (
    <div className="space-y-page pb-12">
      <Alert title="Component gallery (development only)" action={<div className="flex gap-2"><Button size="sm" variant="outline" onClick={toggleTheme}>{theme === "light" ? "Dark" : "Light"}</Button></div>}>
        Every shared component and its states. Switch the theme and density to check all of them. Tokens: docs/ui-tokens.md.
      </Alert>
      <RadioGroup label="Density" orientation="horizontal" value={density} onValueChange={applyDensity} options={[{ value: "compact", label: "Compact" }, { value: "comfortable", label: "Comfortable" }, { value: "spacious", label: "Spacious" }]} />

      <Section title="List page (PageActions, FilterBar, DataTable)">
        <ListPageDemo />
      </Section>

      <Section title="Type scale">
        <p className="text-heading font-semibold">Heading 20 — page titles</p>
        <p className="text-title font-medium">Title 16 — card titles</p>
        <p className="text-body">Body 14 — text and forms</p>
        <p className="text-body-sm">Body small 13 — tables and dense lists</p>
        <p className="text-caption text-muted-foreground">Caption 12 — hints, times, badges</p>
        <p className="text-micro text-muted-foreground">Micro 11 — badges and counts in dense tables</p>
      </Section>

      <Section title="Colours">
        <div className="flex flex-wrap gap-3">
          {["background", "card", "muted", "accent", "primary", "success", "warning", "destructive", "info", "rail"].map((name) => <Swatch key={name} name={name} color={`hsl(var(--${name}))`} />)}
        </div>
        <div className="flex flex-wrap gap-3">
          {Array.from({ length: 8 }, (_, index) => <Swatch key={index} name={`series-${index + 1}`} color={seriesColor(index)} />)}
        </div>
        <div className="flex flex-wrap gap-3">
          {Object.entries({ ...metricColor, ...Object.fromEntries(Object.entries(toneColor).map(([key, value]) => [`tone-${key}`, value])) }).map(([key, value]) => <Swatch key={key} name={key} color={value} />)}
        </div>
        <div className="rounded-lg bg-code p-3 font-mono text-xs text-code-foreground">console text <span className="text-code-muted">muted</span> <span className="text-code-error">error</span></div>
      </Section>

      <Section title="Buttons and badges">
        <div className="flex flex-wrap items-center gap-2">
          <Button>Primary</Button>
          <Button variant="outline">Outline</Button>
          <Button variant="secondary">Secondary</Button>
          <Button variant="ghost">Ghost</Button>
          <Button variant="destructive">Destructive</Button>
          <Button disabled>Disabled</Button>
          <Button size="sm"><RefreshCw className="h-4 w-4" />Small</Button>
          <Tooltip content="Copy the address"><Button size="icon" variant="ghost" aria-label="Copy"><Copy className="h-4 w-4" /></Button></Tooltip>
          <DropdownMenu label="More actions" trigger={<MoreHorizontal className="h-4 w-4" />} items={[{ heading: "Container" }, { label: "Edit", icon: <Pencil /> }, { label: "Duplicate", icon: <Copy />, hint: "D" }, { label: "Disabled", disabled: true }, { separator: true }, { label: "Delete", icon: <Trash2 />, destructive: true }]} />
        </div>
        <div className="flex flex-wrap gap-2">
          <Badge>Default</Badge>
          <Badge variant="secondary">Secondary</Badge>
          <Badge variant="outline">Outline</Badge>
          <Badge variant="success">Success</Badge>
          <Badge variant="warning">Warning</Badge>
          <Badge variant="danger">Danger</Badge>
        </div>
      </Section>

      <Section title="Form controls">
        <div className="grid gap-4 md:grid-cols-2">
          <Field label="Name" hint="Shown in lists." required><Input value={name} onChange={(event) => setName(event.target.value)} placeholder="web-01" /></Field>
          <Field label="Port" error="Use a port between 1 and 65535."><Input defaultValue="70000" /></Field>
          <Field label="Operating system" optional="(optional)"><Select defaultValue="ubuntu"><option value="ubuntu">Ubuntu</option><option value="rocky">Rocky Linux</option></Select></Field>
          <Field label="Host" hint="Type to filter by name, address or system."><Combobox value={host} onValueChange={setHost} options={[{ value: "web-01", label: "web-01", description: "10.0.0.1 · Ubuntu" }, { value: "db-01", label: "db-01", description: "10.0.0.2 · Rocky" }, { value: "old", label: "old-box", description: "offline", disabled: true }]} /></Field>
          <Field label="Notes" className="md:col-span-2"><Textarea rows={3} placeholder="Anything worth knowing" /></Field>
          <Field label="Disabled"><Input disabled value="read only" /></Field>
        </div>
        <div className="flex flex-wrap items-center gap-6">
          <label className="flex items-center gap-2 text-sm"><Checkbox defaultChecked />Checkbox</label>
          <label className="flex items-center gap-2 text-sm"><Checkbox disabled />Disabled</label>
          <span className="flex items-center gap-2 text-sm"><Switch checked={on} onCheckedChange={setOn} aria-label="Notifications" />Switch {on ? "on" : "off"}</span>
          <span className="flex items-center gap-2 text-sm"><Switch size="sm" checked={!on} onCheckedChange={(value) => setOn(!value)} aria-label="Small" />Small</span>
          <span className="flex items-center gap-2 text-sm"><Switch checked disabled onCheckedChange={() => {}} aria-label="Disabled" />Disabled</span>
        </div>
        <div className="flex flex-wrap items-center gap-4 text-sm">
          <label className="flex items-center gap-2">Font size <Slider className="w-40" min={9} max={28} value={size} onChange={(event) => setSize(Number(event.target.value))} /> <span className="num w-6">{size}</span></label>
          <label className="flex items-center gap-2">Tag colour <ColorInput value={colour} onChange={(event) => setColour(event.target.value)} /></label>
          <PlainButton className="rounded-md border border-dashed px-3 py-1.5 text-muted-foreground hover:bg-muted">PlainButton: a styled row or chip</PlainButton>
        </div>
        <RadioGroup label="Backup schedule" value={plan} onValueChange={setPlan} options={[{ value: "daily", label: "Daily", description: "Seven copies are kept." }, { value: "weekly", label: "Weekly", description: "Four copies are kept." }, { value: "never", label: "Never", disabled: true, description: "Not allowed for this host." }]} />
        <DateRangePicker value={range} onChange={setRange} maxDays={31} />
      </Section>

      <Section title="Form">
        <Form submitLabel="Save" cancel={<Button type="button" variant="ghost">Cancel</Button>} onSubmit={async () => { await new Promise((resolve) => setTimeout(resolve, 800)); throw new Error("The panel could not reach the host."); }}>
          <Field label="Address" required><Input placeholder="10.0.0.1" /></Field>
        </Form>
      </Section>

      <Section title="Stepper">
        <Stepper label="Setup" current={2} onStepClick={() => {}} steps={[{ id: "a", title: "Account", description: "Password and 2FA" }, { id: "b", title: "Address" }, { id: "c", title: "First host" }, { id: "d", title: "Notifications", status: "error", description: "Test failed" }, { id: "e", title: "Backup" }]} />
        <Stepper orientation="vertical" current={1} steps={[{ id: "a", title: "Download" }, { id: "b", title: "Verify" }, { id: "c", title: "Install" }]} />
      </Section>

      <Section title="Create wizards (site, database)">
        <div className="grid gap-6 lg:grid-cols-2">
          <div className="rounded-xl border p-4"><SiteForm draft={site} onChange={setSite} windowsHost={false} rootBase="/var/www/" saving={false} onCancel={() => setSite(draftFor())} onSave={async () => { throw new Error("Gallery: nothing is created here."); }} /></div>
          <div className="rounded-xl border p-4"><DatabaseCreateWizard engine="mysql" existing={["blog"]} onCancel={() => {}} onCreate={async () => { throw new Error("Gallery: nothing is created here."); }} /></div>
        </div>
      </Section>

      <Section title="Alerts">
        <Alert title="Information">The next backup runs at 03:00.</Alert>
        <Alert tone="success" title="Saved">The channel received the test message.</Alert>
        <Alert tone="warning" title="Certificate expires in 9 days" action={<Button size="sm" variant="outline">Renew</Button>}>Automatic renewal failed twice.</Alert>
        <Alert tone="destructive" title="Agent offline">The host has not reported for 6 minutes.</Alert>
      </Section>

      <Section title="AI run waiting for its model service">
        <ProviderPauseSample />
        <div className="flex flex-wrap gap-2"><ContextMeter usage={{ tokens: 18_000, window: 200_000, working: 133_616, compactions: 0, notes: 0 }} /><ContextMeter usage={{ tokens: 112_000, window: 200_000, working: 133_616, compactions: 2, notes: 5 }} /></div>
        <div className="flex flex-wrap gap-2" data-testid="workspace-picker-sample"><WorkspacePicker conversationId="gallery" /></div>
      </Section>

      <Section title="AI permission modes and plans">
        <PermissionsSample />
      </Section>

      <Section title="AI work panel">
        <SidePanelSample />
      </Section>

      <Section title="AI workspace editor with a language server">
        <EditorLSPSample />
      </Section>

      <Section title="AI extensions: skills, / commands, MCP and @ attachments">
        <ExtensionsSample />
      </Section>

      <Section title="AI conversation tabs (client)">
        <ConversationTabsSample />
      </Section>

      <Section title="Client settings: AI on this computer">
        <ClientAISample />
      </Section>

      <Section title="Loading and empty">
        <div className="grid gap-4 md:grid-cols-3">
          <SkeletonCard />
          <div className="space-y-2"><Skeleton className="h-4 w-1/2" /><Skeleton className="h-24 w-full" /></div>
          <Progress value={42} />
        </div>
        <SkeletonRows rows={3} />
        <div className="grid gap-4 md:grid-cols-2">
          <LoadingState />
          <EmptyState title="No hosts yet" hint="Add a host to start monitoring it." action={<Button size="sm">Add host</Button>} />
        </div>
      </Section>
    </div>
  );
}

type DemoHost = { id: string; name: string; address: string; state: string; system: string; cpu: number };
const demoHosts: DemoHost[] = Array.from({ length: 500 }, (_, index) => ({
  id: String(index),
  name: `host-${String(index + 1).padStart(3, "0")}`,
  address: `10.0.${Math.floor(index / 250)}.${(index % 250) + 1}`,
  state: index % 7 === 0 ? "offline" : index % 5 === 0 ? "warning" : "online",
  system: ["Ubuntu 22.04", "Rocky Linux 9", "Debian 12", "Windows Server 2022"][index % 4],
  cpu: (index * 37) % 100,
}));

/** A list page as pages should build it: actions, filter bar, table. */
function ListPageDemo() {
  const [range, setRange] = useState("24h");
  const [paged, setPaged] = useState(false);
  return (
    <div className="space-y-3">
      <PageActions primary={<Button size="sm"><Plus className="h-4 w-4" />Add host</Button>}>
        <Button size="sm" variant="outline"><RefreshCw className="h-4 w-4" />Refresh</Button>
      </PageActions>
      <FilterBar
        label="Filters"
        className="bg-card"
        search={<label className="relative block"><Search className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" /><Input aria-label="Search" placeholder="Search…" className="pl-8" /></label>}
        end={<label className="flex items-center gap-2 text-xs text-muted-foreground"><Switch size="sm" checked={paged} onCheckedChange={setPaged} aria-label="Paged" />Paged</label>}
      >
        <Segmented label="Time range" value={range} onValueChange={setRange} options={[{ value: "1h", label: "1 h" }, { value: "24h", label: "24 h" }, { value: "7d", label: "7 d" }]} />
      </FilterBar>
      <DataTable
        id="dev-gallery-hosts"
        rows={demoHosts}
        rowKey={(row) => row.id}
        paged={paged}
        exportName="hosts"
        filters={[{ key: "state", label: "states", value: (row) => row.state }, { key: "system", label: "systems", value: (row) => row.system }]}
        bulkActions={(rows, clear) => <Button size="sm" variant="outline" onClick={clear}>Restart {rows.length}</Button>}
        columns={[
          { key: "name", header: "Name", cell: (row) => <span className="font-medium">{row.name}</span>, value: (row) => row.name, required: true },
          { key: "address", header: "Address", cell: (row) => <span className="font-mono text-xs">{row.address}</span>, value: (row) => row.address },
          { key: "state", header: "State", cell: (row) => <Badge variant={row.state === "online" ? "success" : row.state === "warning" ? "warning" : "danger"}>{row.state}</Badge>, value: (row) => row.state },
          { key: "system", header: "System", cell: (row) => row.system, value: (row) => row.system },
          { key: "cpu", header: "CPU", align: "right", cell: (row) => `${row.cpu}%`, value: (row) => row.cpu },
        ]}
      />
    </div>
  );
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <Card>
      <CardHeader><CardTitle>{title}</CardTitle></CardHeader>
      <CardContent className="space-y-4">{children}</CardContent>
    </Card>
  );
}

function Swatch({ name, color }: { name: string; color: string }) {
  return (
    <div className="w-24 text-caption">
      <div className="h-10 rounded-md border" style={{ background: color }} />
      <p className="mt-1 truncate text-muted-foreground">{name}</p>
    </div>
  );
}
