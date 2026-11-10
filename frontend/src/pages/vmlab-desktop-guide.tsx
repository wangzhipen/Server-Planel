import { AIMessageContent } from "@/components/ai-message";
import { Card, CardContent } from "@/components/ui/card";
import { useI18n } from "@/i18n";
import guideEn from "@/content/vmlab-guide.en.md?raw";
import guideZh from "@/content/vmlab-guide.zh.md?raw";

// LabGuide is the lab's user guide and questions, in the page's language.
export function LabGuide() {
  const { language } = useI18n();
  return (
    <Card>
      <CardContent className="pt-6">
        <AIMessageContent content={language === "en-US" ? guideEn : guideZh} bare />
      </CardContent>
    </Card>
  );
}
