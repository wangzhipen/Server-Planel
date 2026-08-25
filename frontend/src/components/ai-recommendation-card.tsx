import { ArrowUpRight, Sparkles } from "lucide-react";
import type { V8DashboardAISuggestion } from "../../api/generated/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useI18n } from "@/i18n";

export function AIRecommendationCard({ suggestion, onNavigate }: { suggestion?: V8DashboardAISuggestion; onNavigate: (path: string) => void }) {
  const { t } = useI18n();
  return (
    <Card className="bg-gradient-to-br from-primary/10 via-accent to-background">
      <CardHeader><div className="flex items-center justify-between"><div className="flex items-center gap-2"><Sparkles className="h-4 w-4 text-primary" /><CardTitle>{t("recommendation.title")}</CardTitle></div><Badge variant={suggestion?.enabled ? "success" : "secondary"}>{suggestion?.enabled ? t("recommendation.available") : t("recommendation.waiting")}</Badge></div><CardDescription>{t("recommendation.description")}</CardDescription></CardHeader>
      <CardContent className="flex items-center justify-between gap-4"><p className="text-sm text-muted-foreground">{suggestion?.readOnly === false ? t("recommendation.permissionBoundary") : t("recommendation.safe")}</p><Button size="sm" variant="secondary" onClick={() => onNavigate("/diagnostic")}><Sparkles className="h-4 w-4" />{t("recommendation.start")}<ArrowUpRight className="h-4 w-4" /></Button></CardContent>
    </Card>
  );
}
