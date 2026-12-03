// MongoDB manager: the MongoDB server on a host, through mongosh on the host
// or in its container (internal/mongoadmin). Databases, collections, a look
// at documents, and users.
import { useCallback, useEffect, useState } from "react";
import { ArrowLeft, Eye, KeyRound, Leaf, Loader2, Plus, RefreshCw, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatBytes } from "@/lib/formatters";
import { useConfirm } from "@/components/confirm-dialog";
import { useToast } from "@/components/ui/toast";
import { Button } from "@/components/ui/button";
import { LoadingState } from "@/components/ui/states";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useSession } from "@/pages/k8s/k8s-data";
import "@/i18n/pages/mongo";

type Conn = { port: number; container: string; authDb: string; credentialId: string };
type Info = { version: string; totalSize: number; databases: { name: string; size: number; empty: boolean }[] };
type Collection = { name: string; type: string; count: number; size: number; storage: number; indexes: number };
type MongoUser = { user: string; db: string; roles: string[] };
type Sample = { name: string; total: number; documents: unknown[] };

const field = "h-9 rounded-md border bg-background px-3 text-sm";
const storageKey = (hostId: string) => `server-panel-mongo:${hostId}`;
const systemDatabases = new Set(["admin", "local", "config"]);

function readConn(hostId: string): Conn | null {
  try {
    const value = JSON.parse(window.localStorage.getItem(storageKey(hostId)) || "null") as Conn | null;
    return value && value.port ? value : null;
  } catch {
    return null;
  }
}

export function MongoManager({ hostId }: { hostId: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const session = useSession();
  const isAdmin = (session.data as { user?: { role?: string } } | undefined)?.user?.role === "admin";
  const [conn, setConn] = useState<Conn | null>(() => readConn(hostId));
  const [form, setForm] = useState({ port: "27017", container: "", username: "", authDb: "admin", password: "" });
  const [connecting, setConnecting] = useState(false);
  const [info, setInfo] = useState<Info | null>(null);
  const [tab, setTab] = useState<"databases" | "users">("databases");
  const [database, setDatabase] = useState("");
  const [collections, setCollections] = useState<Collection[] | null>(null);
  const [users, setUsers] = useState<MongoUser[] | null>(null);
  const [sample, setSample] = useState<Sample | null>(null);
  const [creating, setCreating] = useState<"database" | "user" | null>(null);
  const [draft, setDraft] = useState({ db: "", collection: "", name: "", password: "", role: "readWrite" });
  const [passwordFor, setPasswordFor] = useState<MongoUser | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => { setConn(readConn(hostId)); setInfo(null); setDatabase(""); setCollections(null); setUsers(null); setError(""); }, [hostId]);

  const call = useCallback(async <T,>(action: string, extra: Record<string, unknown> = {}, target: Conn | null = conn) => {
    const response = await v8Api.call<{ result: T }>("POST", `/api/v8/hosts/${encodeURIComponent(hostId)}/mongo`, { action, conn: target, ...extra });
    return response.result;
  }, [hostId, conn]);

  const load = useCallback(async () => {
    if (!conn) return;
    setError("");
    try {
      setInfo(await call<Info>("info"));
      if (database) setCollections(await call<Collection[]>("collections", { db: database }));
      if (tab === "users") setUsers(await call<MongoUser[]>("users"));
    } catch (failure) {
      setError(errorMessage(failure, t));
    }
  }, [conn, call, database, tab, t]);
  useEffect(() => { void load(); }, [load]);

  async function connect() {
    const port = Number(form.port);
    if (!Number.isInteger(port) || port < 1 || port > 65535) return;
    setConnecting(true);
    try {
      let credentialId = "";
      if (form.username.trim() || form.password) {
        const id = `db-mongo-${hostId}`.replace(/[^A-Za-z0-9_.-]/g, "-").slice(0, 120);
        const payload = { id, username: form.username.trim(), password: form.password };
        let stored: { credential?: { id?: string } } | undefined;
        try {
          stored = (await v8Api.updateCredential(id, payload)) as typeof stored;
        } catch (failure) {
          const status = (failure as { status?: number }).status;
          if (status !== 404 && status !== 403) throw failure;
          stored = (await v8Api.createCredential(payload)) as typeof stored;
        }
        credentialId = stored?.credential?.id || id;
      }
      const next: Conn = { port, container: form.container.trim(), authDb: form.authDb.trim() || "admin", credentialId };
      setInfo(await call<Info>("info", {}, next));
      try { window.localStorage.setItem(storageKey(hostId), JSON.stringify(next)); } catch { /* per-browser convenience only */ }
      setForm({ ...form, password: "" });
      setConn(next);
    } catch (failure) {
      toast(t("mongo.connectFailed"), errorMessage(failure, t));
    } finally {
      setConnecting(false);
    }
  }

  function disconnect() {
    try { window.localStorage.removeItem(storageKey(hostId)); } catch { /* preference only */ }
    setConn(null); setInfo(null); setDatabase(""); setCollections(null); setUsers(null);
  }

  async function change(action: string, extra: Record<string, unknown>, done: string) {
    setBusy(true);
    try {
      await call(action, { ...extra, confirm: true });
      toast(done);
      setCreating(null); setPasswordFor(null);
      setDraft({ db: "", collection: "", name: "", password: "", role: "readWrite" });
      await load();
    } catch (failure) {
      toast(t("core.operationFailed"), errorMessage(failure, t));
    } finally {
      setBusy(false);
    }
  }

  async function open(name: string) {
    setDatabase(name); setCollections(null);
    try { setCollections(await call<Collection[]>("collections", { db: name })); } catch (failure) { setError(errorMessage(failure, t)); }
  }

  async function view(name: string) {
    try {
      const result = await call<{ total: number; documents: unknown[] }>("documents", { db: database, collection: name, limit: 20 });
      setSample({ name, ...result });
    } catch (failure) {
      toast(t("core.operationFailed"), errorMessage(failure, t));
    }
  }

  const header = <CardHeader>
    <div className="flex flex-wrap items-center justify-between gap-2">
      <div>
        <CardTitle className="flex items-center gap-2"><Leaf className="h-4 w-4 text-primary" />MongoDB</CardTitle>
        <CardDescription>{t("mongo.description")}</CardDescription>
      </div>
      {conn && <div className="flex gap-2"><Button size="sm" variant="outline" onClick={() => void load()}><RefreshCw className="h-3.5 w-3.5" />{t("mongo.refresh")}</Button><Button size="sm" variant="ghost" onClick={disconnect}>{t("mongo.disconnect")}</Button></div>}
    </div>
  </CardHeader>;

  if (!conn) {
    return <Card>
      {header}
      <CardContent>
        <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-6">
          <Input className={field} value={form.port} onChange={(event) => setForm({ ...form, port: event.target.value })} placeholder="27017" aria-label={t("mongo.port")} />
          <Input className={field} value={form.container} onChange={(event) => setForm({ ...form, container: event.target.value })} placeholder={t("mongo.container")} aria-label={t("mongo.container")} />
          <Input className={field} value={form.username} autoComplete="off" onChange={(event) => setForm({ ...form, username: event.target.value })} placeholder={t("mongo.username")} aria-label={t("mongo.username")} />
          <Input className={field} value={form.authDb} onChange={(event) => setForm({ ...form, authDb: event.target.value })} placeholder="admin" aria-label={t("mongo.authDb")} title={t("mongo.authDb")} />
          <Input className={field} type="password" autoComplete="off" value={form.password} onChange={(event) => setForm({ ...form, password: event.target.value })} placeholder={t("mongo.password")} aria-label={t("mongo.password")} />
          <Button disabled={connecting} onClick={() => void connect()}>{connecting && <Loader2 className="h-4 w-4 animate-spin" />}{t("mongo.connect")}</Button>
        </div>
      </CardContent>
    </Card>;
  }

  const roleOptions = [["read", t("mongo.roleRead")], ["readWrite", t("mongo.roleReadWrite")], ["dbOwner", t("mongo.roleDbOwner")], ["root", t("mongo.roleRoot")]];
  return <Card>
    {confirmDialog}
    {header}
    <CardContent className="space-y-4">
      {error && <p className="text-sm text-destructive">{error}</p>}
      {info && <div className="grid grid-cols-3 gap-2 text-sm">
        {[[t("mongo.version"), info.version], [t("mongo.count"), String(info.databases.length)], [t("mongo.total"), formatBytes(info.totalSize)]].map(([label, text]) => <div key={label} className="rounded-md border bg-muted/20 px-3 py-2"><p className="text-xs text-muted-foreground">{label}</p><p className="truncate font-medium">{text}</p></div>)}
      </div>}
      <div className="flex flex-wrap items-center gap-2">
        <TabBar>
          {(["databases", "users"] as const).map((value) => <TabBarItem key={value} active={tab === value} onClick={() => setTab(value)}>{t(`mongo.${value}`)}</TabBarItem>)}
        </TabBar>
        {isAdmin && tab === "databases" && !database && <Button size="sm" variant="outline" className="ml-auto" onClick={() => setCreating("database")}><Plus className="h-3.5 w-3.5" />{t("mongo.newDatabase")}</Button>}
        {isAdmin && tab === "users" && <Button size="sm" variant="outline" className="ml-auto" onClick={() => { setDraft({ ...draft, db: database || "admin" }); setCreating("user"); }}><Plus className="h-3.5 w-3.5" />{t("mongo.newUser")}</Button>}
      </div>

      {tab === "databases" && !database && <Table>
        <TableHeader><TableRow><TableHead>{t("mongo.name")}</TableHead><TableHead className="text-right">{t("mongo.size")}</TableHead><TableHead className="text-right">{t("mongo.actions")}</TableHead></TableRow></TableHeader>
        <TableBody>
          {(info?.databases || []).map((item) => <TableRow key={item.name}>
            <TableCell><PlainButton type="button" className="font-mono text-primary hover:underline" onClick={() => void open(item.name)}>{item.name}</PlainButton></TableCell>
            <TableCell className="text-right tabular-nums">{formatBytes(item.size)}</TableCell>
            <TableCell className="text-right">
              <Button size="sm" variant="ghost" onClick={() => void open(item.name)}>{t("mongo.open")}</Button>
              {isAdmin && !systemDatabases.has(item.name) && <Button size="sm" variant="ghost" className="text-destructive" onClick={async () => { if (await confirm(t("mongo.deleteDatabase", { name: item.name }), { destructive: true, requireText: item.name, confirmLabel: t("mongo.delete") })) void change("dropDatabase", { db: item.name }, t("mongo.deleted")); }}><Trash2 className="h-3.5 w-3.5" />{t("mongo.delete")}</Button>}
            </TableCell>
          </TableRow>)}
          {info && !info.databases.length && <TableRow><TableCell colSpan={3} className="text-center text-sm text-muted-foreground">{t("mongo.noDatabases")}</TableCell></TableRow>}
        </TableBody>
      </Table>}

      {tab === "databases" && database && <div className="space-y-2">
        <Button size="sm" variant="outline" onClick={() => { setDatabase(""); setCollections(null); }}><ArrowLeft className="h-3.5 w-3.5" />{t("mongo.back")}</Button>
        <p className="font-mono text-sm font-semibold">{database}</p>
        <Table>
          <TableHeader><TableRow><TableHead>{t("mongo.collections")}</TableHead><TableHead className="text-right">{t("mongo.documents")}</TableHead><TableHead className="text-right">{t("mongo.size")}</TableHead><TableHead className="text-right">{t("mongo.indexes")}</TableHead><TableHead className="text-right">{t("mongo.actions")}</TableHead></TableRow></TableHeader>
          <TableBody>
            {collections === null && <TableRow><TableCell colSpan={5} className="text-center"><LoadingState className="py-4" /></TableCell></TableRow>}
            {collections?.map((item) => <TableRow key={item.name}>
              <TableCell className="font-mono">{item.name}{item.type === "view" ? " (view)" : ""}</TableCell>
              <TableCell className="text-right tabular-nums">{item.count.toLocaleString()}</TableCell>
              <TableCell className="text-right tabular-nums">{formatBytes(item.size)}</TableCell>
              <TableCell className="text-right tabular-nums">{item.indexes}</TableCell>
              <TableCell className="text-right">
                <Button size="sm" variant="ghost" onClick={() => void view(item.name)}><Eye className="h-3.5 w-3.5" />{t("mongo.view")}</Button>
                {isAdmin && !item.name.startsWith("system.") && <Button size="sm" variant="ghost" className="text-destructive" onClick={async () => { if (await confirm(t("mongo.deleteCollection", { name: item.name }), { destructive: true, confirmLabel: t("mongo.delete") })) void change("dropCollection", { db: database, collection: item.name }, t("mongo.deleted")); }}><Trash2 className="h-3.5 w-3.5" /></Button>}
              </TableCell>
            </TableRow>)}
            {collections && !collections.length && <TableRow><TableCell colSpan={5} className="text-center text-sm text-muted-foreground">{t("mongo.noCollections")}</TableCell></TableRow>}
          </TableBody>
        </Table>
      </div>}

      {tab === "users" && <Table>
        <TableHeader><TableRow><TableHead>{t("mongo.user")}</TableHead><TableHead>{t("mongo.database")}</TableHead><TableHead>{t("mongo.roles")}</TableHead><TableHead className="text-right">{t("mongo.actions")}</TableHead></TableRow></TableHeader>
        <TableBody>
          {users === null && <TableRow><TableCell colSpan={4} className="text-center"><LoadingState className="py-4" /></TableCell></TableRow>}
          {users?.map((item) => <TableRow key={`${item.db}.${item.user}`}>
            <TableCell className="font-mono">{item.user}</TableCell>
            <TableCell className="font-mono">{item.db}</TableCell>
            <TableCell className="text-xs">{item.roles.join(", ")}</TableCell>
            <TableCell className="text-right">{isAdmin && <>
              <Button size="sm" variant="ghost" onClick={() => { setDraft({ ...draft, password: "" }); setPasswordFor(item); }}><KeyRound className="h-3.5 w-3.5" />{t("mongo.changePassword")}</Button>
              <Button size="sm" variant="ghost" className="text-destructive" onClick={async () => { if (await confirm(t("mongo.deleteUser", { name: item.user, db: item.db }), { destructive: true, confirmLabel: t("mongo.delete") })) void change("dropUser", { db: item.db, name: item.user }, t("mongo.deleted")); }}><Trash2 className="h-3.5 w-3.5" /></Button>
            </>}</TableCell>
          </TableRow>)}
          {users && !users.length && <TableRow><TableCell colSpan={4} className="text-center text-sm text-muted-foreground">{t("mongo.noUsers")}</TableCell></TableRow>}
        </TableBody>
      </Table>}
    </CardContent>

    {sample && <Dialog open onOpenChange={(value) => { if (!value) setSample(null); }}>
      <DialogContent className="max-w-3xl">
        <DialogHeader><DialogTitle className="font-mono">{database}.{sample.name}</DialogTitle><DialogDescription>{t("mongo.sample", { name: sample.name, shown: sample.documents.length, total: sample.total })}</DialogDescription></DialogHeader>
        <DialogBody className="space-y-2">
          {sample.documents.length ? sample.documents.map((item, index) => <pre key={index} className="overflow-x-auto whitespace-pre-wrap rounded-lg border bg-muted/30 p-2 font-mono text-xs">{JSON.stringify(item, null, 2)}</pre>) : <p className="text-sm text-muted-foreground">{t("mongo.noDocuments")}</p>}
        </DialogBody>
      </DialogContent>
    </Dialog>}

    {(creating || passwordFor) && <Dialog open onOpenChange={(value) => { if (!value && !busy) { setCreating(null); setPasswordFor(null); } }}>
      <DialogContent className="max-w-md">
        <DialogHeader><DialogTitle>{passwordFor ? `${t("mongo.changePassword")} · ${passwordFor.user}` : creating === "database" ? t("mongo.newDatabase") : t("mongo.newUser")}</DialogTitle>{creating === "database" && <DialogDescription>{t("mongo.newDatabaseHint")}</DialogDescription>}</DialogHeader>
        <DialogBody className="space-y-3 text-sm">
          {creating && <label className="block space-y-1"><span className="text-muted-foreground">{creating === "database" ? t("mongo.databaseName") : t("mongo.database")}</span><Input className="h-9 font-mono" value={draft.db} onChange={(event) => setDraft({ ...draft, db: event.target.value })} /></label>}
          {creating === "database" && <label className="block space-y-1"><span className="text-muted-foreground">{t("mongo.firstCollection")}</span><Input className="h-9 font-mono" value={draft.collection} onChange={(event) => setDraft({ ...draft, collection: event.target.value })} /></label>}
          {creating === "user" && <>
            <label className="block space-y-1"><span className="text-muted-foreground">{t("mongo.user")}</span><Input className="h-9 font-mono" autoComplete="off" value={draft.name} onChange={(event) => setDraft({ ...draft, name: event.target.value })} /></label>
            <label className="block space-y-1"><span className="text-muted-foreground">{t("mongo.role")}</span><Select className={`${field} w-full`} value={draft.role} onChange={(event) => setDraft({ ...draft, role: event.target.value })}>{roleOptions.map(([value, label]) => <option key={value} value={value}>{label}</option>)}</Select></label>
          </>}
          {(creating === "user" || passwordFor) && <label className="block space-y-1"><span className="text-muted-foreground">{t("mongo.newPassword")}</span><Input className="h-9" type="password" autoComplete="new-password" value={draft.password} onChange={(event) => setDraft({ ...draft, password: event.target.value })} /></label>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" disabled={busy} onClick={() => { setCreating(null); setPasswordFor(null); }}>{t("mongo.cancel")}</Button>
          <Button disabled={busy} onClick={() => {
            if (passwordFor) void change("password", { db: passwordFor.db, name: passwordFor.user, newPassword: draft.password }, t("mongo.passwordChanged"));
            else if (creating === "database") void change("createDatabase", { db: draft.db.trim(), collection: draft.collection.trim() }, t("mongo.created"));
            else void change("createUser", { db: draft.db.trim(), name: draft.name.trim(), role: draft.role, newPassword: draft.password }, t("mongo.created"));
          }}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{passwordFor ? t("mongo.changePassword") : t("mongo.create")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>}
  </Card>;
}
