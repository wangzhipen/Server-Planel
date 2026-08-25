import { motion } from "framer-motion";
import { CheckCircle2, ShieldAlert } from "lucide-react";
import type { V8DashboardRisk } from "../../api/generated/v8";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";

export function RiskCard({ risks }: { risks: V8DashboardRisk[] }) {
  const { t } = useI18n();
  return (
    <Card>
      <CardHeader><CardTitle>{t("risk.title")}</CardTitle><CardDescription>{t("risk.description")}</CardDescription></CardHeader>
      <CardContent className="space-y-3">
        {risks.length ? risks.slice(0, 4).map((risk, index) => <motion.div initial={{ opacity: 0, x: 8 }} animate={{ opacity: 1, x: 0 }} transition={{ delay: index * 0.04 }} key={risk.code} className="flex gap-3 rounded-lg bg-muted/60 p-3"><ShieldAlert className="mt-0.5 h-4 w-4 shrink-0 text-amber-600" /><div><p className="text-sm font-medium">{risk.message}</p><p className="mt-1 text-xs text-muted-foreground">{risk.code} · {statusLabel(risk.severity, t)}</p></div></motion.div>) : <div className="flex items-center gap-3 rounded-lg bg-emerald-50 p-4 text-sm text-emerald-700 dark:bg-emerald-950/30 dark:text-emerald-300"><CheckCircle2 className="h-4 w-4" />{t("risk.none")}</div>}
      </CardContent>
    </Card>
  );
}
