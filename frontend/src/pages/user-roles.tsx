// The "what each role can do" table on the users page.
import { useState } from "react";
import { HelpCircle } from "lucide-react";
import "@/i18n/pages/user-roles";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useI18n } from "@/i18n";

const roles = ["roleAdmin", "roleMember", "roleUser", "roleReadonly", "roleAuditor"];
// Cells in the order of roles.
const rows: [string, string[]][] = [
  ["scope", ["all", "granted", "granted", "granted", "auditOnly"]],
  ["view", ["yes", "yes", "yes", "yes", "auditOnly"]],
  ["operate", ["yes", "needOperate", "needOperate", "no", "no"]],
  ["manage", ["yes", "needManage", "no", "no", "no"]],
  ["k8s", ["all", "k8sProject", "k8sView", "k8sView", "no"]],
  ["recordings", ["yes", "no", "no", "no", "yes"]],
  ["admin", ["yes", "no", "no", "no", "no"]],
];

export function RoleTableButton() {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button variant="outline" onClick={() => setOpen(true)}><HelpCircle className="h-4 w-4" />{t("userRoles.button")}</Button>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="max-w-4xl">
          <DialogHeader>
            <DialogTitle>{t("userRoles.title")}</DialogTitle>
            <DialogDescription>{t("userRoles.hint")}</DialogDescription>
          </DialogHeader>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="min-w-48">{t("userRoles.ability")}</TableHead>
                {roles.map((role) => <TableHead key={role} className="whitespace-nowrap">{t(`userRoles.${role}`)}</TableHead>)}
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map(([key, cells]) => (
                <TableRow key={key}>
                  <TableCell className="whitespace-normal font-medium">{t(`userRoles.${key}`)}</TableCell>
                  {cells.map((cell, index) => <TableCell key={roles[index]} className={cell === "no" ? "text-muted-foreground" : ""}>{t(`userRoles.${cell}`)}</TableCell>)}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </DialogContent>
      </Dialog>
    </>
  );
}
