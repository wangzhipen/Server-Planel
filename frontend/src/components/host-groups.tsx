import { useCallback, useEffect, useMemo, useState } from "react";
import { FolderTree, Loader2, Plus, ScanSearch, Tag, Trash2 } from "lucide-react";
import { hostGroupApi, type HostGroup, type HostMeta, type HostTag } from "@/api/account";
import { useConfirm } from "@/components/confirm-dialog";
import { GroupConsistencyDialog } from "@/components/group-consistency";
import "@/i18n/pages/changes";
import { Button } from "@/components/ui/button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { Checkbox } from "@/components/ui/checkbox";
import { ColorInput } from "@/components/ui/slider";
import { defaultTagColor } from "@/lib/color-values";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";

const field = "h-9 rounded-md border bg-background px-3 text-sm";

function text(error: unknown) {
  return error && typeof error === "object" && "message" in error ? String((error as { message: unknown }).message) : String(error);
}

/** Host groups, tags and per-host bindings. */
export function useHostMeta() {
  const [groups, setGroups] = useState<HostGroup[]>([]);
  const [tags, setTags] = useState<HostTag[]>([]);
  const [bindings, setBindings] = useState<HostMeta[]>([]);
  const [loaded, setLoaded] = useState(false);
  const reload = useCallback(() => {
    hostGroupApi
      .list()
      .then((result) => {
        setGroups(result.groups || []);
        setTags(result.tags || []);
        setBindings(result.hosts || []);
      })
      .catch(() => undefined)
      .finally(() => setLoaded(true));
  }, []);
  useEffect(reload, [reload]);
  const byHost = useMemo(() => new Map(bindings.map((item) => [item.hostId, item])), [bindings]);
  return { groups, tags, byHost, loaded, reload };
}

export function HostMetaChips({ meta }: { meta?: HostMeta }) {
  if (!meta || (!meta.group && !meta.tags.length)) return null;
  return (
    <span className="flex flex-wrap gap-1">
      {meta.group && <span className="inline-flex items-center gap-1 rounded-full bg-primary/10 px-2 py-0.5 text-micro text-primary"><FolderTree className="h-3 w-3" />{meta.group.name}</span>}
      {meta.tags.map((tag) => (
        <span key={tag.id} className="inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-micro" style={tag.color ? { borderColor: tag.color, color: tag.color } : undefined}><Tag className="h-3 w-3" />{tag.name}</span>
      ))}
    </span>
  );
}

/** Admin panel: create, rename and delete groups and tags. */
export function HostGroupsPanel({ groups, tags, counts, onChanged }: { groups: HostGroup[]; tags: HostTag[]; counts: Map<string, number>; onChanged: () => void }) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [checking, setChecking] = useState<HostGroup | null>(null);
  const [groupName, setGroupName] = useState("");
  const [tagName, setTagName] = useState("");
  const [tagColor, setTagColor] = useState(defaultTagColor);
  const [busy, setBusy] = useState(false);
  async function run(action: () => Promise<unknown>, done: string) {
    setBusy(true);
    try {
      await action();
      toast(done);
      onChanged();
      return true;
    } catch (error) {
      toast(tx("操作失败", "Operation failed"), text(error));
      return false;
    } finally {
      setBusy(false);
    }
  }
  return (
    // Folded by default: groups and tags are set up once, the host list is the daily view.
    <details className="group space-y-3 rounded-lg border px-3 py-2 [&[open]]:pb-3">
      {confirmDialog}
      {checking && <GroupConsistencyDialog groupId={checking.id} groupName={checking.name} open onOpenChange={(open) => { if (!open) setChecking(null); }} />}
      <summary data-no-ask-ai="true" className="flex cursor-pointer select-none list-none items-center gap-2 text-sm font-medium [&::-webkit-details-marker]:hidden"><FolderTree className="h-4 w-4" />{tx("分组与标签", "Groups & tags")}<span className="text-xs font-normal text-muted-foreground">{tx("{groups} 个分组 · {tags} 个标签", "{groups} groups · {tags} tags", { groups: groups.length, tags: tags.length })}</span><span className="ml-auto text-xs font-normal text-muted-foreground group-open:hidden">{tx("管理", "Manage")}</span></summary>
      <p className="text-xs text-muted-foreground">{tx("分组可用于按组授权给用户（用户管理 → 主机权限），标签用于筛选。每台主机属于一个分组，可有多个标签。", "Groups can be granted to users (Users → Host access); tags help filtering. A host belongs to one group and can have several tags.")}</p>
      <div className="flex flex-wrap gap-2">
        {groups.map((group) => (
          <span key={group.id} className="inline-flex items-center gap-1 rounded-full bg-primary/10 py-0.5 pl-3 pr-1 text-xs text-primary">
            {group.name} <span className="text-muted-foreground">({counts.get(group.id) || 0})</span>
            <PlainButton type="button" aria-label={`${t("changes.groupCheck")} · ${group.name}`} title={t("changes.groupCheck")} disabled={busy} className="rounded-full p-1 hover:bg-primary/10" onClick={() => setChecking(group)}><ScanSearch className="h-3 w-3" /></PlainButton>
            <PlainButton type="button" aria-label={tx("删除分组 {name}", "Delete group {name}", { name: group.name })} disabled={busy} className="rounded-full p-1 hover:bg-destructive/10 hover:text-destructive" onClick={async () => {
              if (await confirm(tx("删除分组「{name}」？组内主机会变为未分组，按组授予的权限也会一起取消。", "Delete group {name}? Its hosts become ungrouped and group grants are removed.", { name: group.name }), { destructive: true })) await run(() => hostGroupApi.deleteGroup(group.id), tx("分组已删除", "Group deleted"));
            }}><Trash2 className="h-3 w-3" /></PlainButton>
          </span>
        ))}
        {!groups.length && <span className="text-xs text-muted-foreground">{tx("还没有分组", "No groups yet")}</span>}
      </div>
      <form className="flex flex-wrap gap-2" onSubmit={async (event) => {
        event.preventDefault();
        if (groupName.trim() && (await run(() => hostGroupApi.createGroup(groupName.trim()), tx("分组已创建", "Group created")))) setGroupName("");
      }}>
        <Input className={`${field} w-44`} maxLength={64} value={groupName} onChange={(e) => setGroupName(e.target.value)} placeholder={tx("新分组名称", "New group name")} aria-label={tx("新分组名称", "New group name")} />
        <Button size="sm" type="submit" variant="outline" disabled={busy || !groupName.trim()}><Plus className="h-3.5 w-3.5" />{tx("添加分组", "Add group")}</Button>
      </form>
      <div className="flex flex-wrap gap-2">
        {tags.map((tag) => (
          <span key={tag.id} className="inline-flex items-center gap-1 rounded-full border py-0.5 pl-3 pr-1 text-xs" style={tag.color ? { borderColor: tag.color, color: tag.color } : undefined}>
            {tag.name}
            <PlainButton type="button" aria-label={tx("删除标签 {name}", "Delete tag {name}", { name: tag.name })} disabled={busy} className="rounded-full p-1 hover:bg-destructive/10 hover:text-destructive" onClick={async () => {
              if (await confirm(tx("删除标签「{name}」？", "Delete tag {name}?", { name: tag.name }), { destructive: true })) await run(() => hostGroupApi.deleteTag(tag.id), tx("标签已删除", "Tag deleted"));
            }}><Trash2 className="h-3 w-3" /></PlainButton>
          </span>
        ))}
      </div>
      <form className="flex flex-wrap items-center gap-2" onSubmit={async (event) => {
        event.preventDefault();
        if (tagName.trim() && (await run(() => hostGroupApi.createTag(tagName.trim(), tagColor), tx("标签已创建", "Tag created")))) setTagName("");
      }}>
        <Input className={`${field} w-44`} maxLength={64} value={tagName} onChange={(e) => setTagName(e.target.value)} placeholder={tx("新标签名称", "New tag name")} aria-label={tx("新标签名称", "New tag name")} />
        <ColorInput value={tagColor} onChange={(e) => setTagColor(e.target.value)} aria-label={tx("标签颜色", "Tag color")} />
        <Button size="sm" type="submit" variant="outline" disabled={busy || !tagName.trim()}><Plus className="h-3.5 w-3.5" />{tx("添加标签", "Add tag")}</Button>
      </form>
    </details>
  );
}

/** Admin dialog: set a host's group and tags. */
export function HostMetaDialog({ hostId, hostName, groups, tags, meta, open, onOpenChange, onSaved }: { hostId: string; hostName: string; groups: HostGroup[]; tags: HostTag[]; meta?: HostMeta; open: boolean; onOpenChange: (open: boolean) => void; onSaved: () => void }) {
  const { tx } = useI18n();
  const [groupId, setGroupId] = useState(meta?.group?.id || "");
  const [tagIds, setTagIds] = useState<string[]>(meta?.tags.map((t) => t.id) || []);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    if (open) {
      setGroupId(meta?.group?.id || "");
      setTagIds(meta?.tags.map((t) => t.id) || []);
      setError("");
    }
  }, [open, meta]);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{tx("分组与标签", "Group & tags")}</DialogTitle>
          <DialogDescription>{hostName}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-4">
          <label className="block space-y-1 text-sm"><span className="text-muted-foreground">{tx("分组", "Group")}</span>
            <Select className={`${field} w-full`} value={groupId} onChange={(e) => setGroupId(e.target.value)}>
              <option value="">{tx("未分组", "Ungrouped")}</option>
              {groups.map((group) => <option key={group.id} value={group.id}>{group.name}</option>)}
            </Select>
          </label>
          <div className="space-y-1 text-sm"><span className="text-muted-foreground">{tx("标签", "Tags")}</span>
            <div className="flex flex-wrap gap-2">
              {tags.map((tag) => (
                <label key={tag.id} className="flex items-center gap-1 rounded-full border px-2 py-1 text-xs"><Checkbox checked={tagIds.includes(tag.id)} onChange={() => setTagIds((items) => (items.includes(tag.id) ? items.filter((id) => id !== tag.id) : [...items, tag.id]))} />{tag.name}</label>
              ))}
              {!tags.length && <span className="text-xs text-muted-foreground">{tx("还没有标签", "No tags yet")}</span>}
            </div>
          </div>
          {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>{tx("取消", "Cancel")}</Button>
          <Button disabled={busy} onClick={async () => {
            setBusy(true);
            try {
              await hostGroupApi.setHostMeta(hostId, groupId, tagIds);
              onOpenChange(false);
              onSaved();
            } catch (err) {
              setError(text(err));
            } finally {
              setBusy(false);
            }
          }}>{busy && <Loader2 className="h-4 w-4 animate-spin" />}{tx("保存", "Save")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
