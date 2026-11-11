import { useEffect, useState } from "react";
import { Loader2, ShieldCheck } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";

export type AIPrivacy = { redact: boolean; maskAddresses: boolean };

export const aiPrivacyApi = {
  get: () => v8Api.call<{ success: boolean; privacy: AIPrivacy }>("GET", "/api/v8/ai/privacy"),
  save: (privacy: AIPrivacy) => v8Api.call<{ success: boolean; privacy: AIPrivacy }>("PUT", "/api/v8/ai/privacy", privacy),
};

/** What leaves the panel for the model, and what is masked first
 * (delivery plan 2.6). */
export function AIPrivacyCard() {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const [value, setValue] = useState<AIPrivacy | null>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    aiPrivacyApi.get().then((r) => setValue(r.privacy)).catch((error) => toast(tx("读取数据外发设置失败", "Could not load the data settings"), errorMessage(error, t)));
  }, [t, toast, tx]);
  async function save(next: AIPrivacy) {
    const previous = value;
    setValue(next);
    setBusy(true);
    try {
      setValue((await aiPrivacyApi.save(next)).privacy);
      toast(tx("已保存", "Saved"));
    } catch (error) {
      setValue(previous);
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><ShieldCheck className="h-4 w-4" />{tx("数据外发", "Data sent to the model")}</CardTitle>
        <CardDescription>{tx("AI 助手工作时，对话内容以及它读取的日志、配置文件、命令输出会发送给你配置的模型服务商（例如 DeepSeek、通义千问）。面板不会把数据发给其他地方。", "While the assistant works, the conversation and what it reads (logs, configuration files, command output) go to the model provider you configured, such as DeepSeek or Qwen. The panel sends them nowhere else.")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        {!value ? <Loader2 className="h-4 w-4 animate-spin" /> : <>
          <label className="flex items-start gap-2"><Checkbox className="mt-0.5" checked={value.redact} disabled={busy} onChange={(event) => void save({ ...value, redact: event.target.checked })} /><span>{tx("发送前隐藏密码、密钥和令牌（推荐）", "Hide passwords, keys and tokens before sending (recommended)")}<span className="block text-xs text-muted-foreground">{tx("例如 PASSWORD=…、api_key、Bearer 令牌、数据库连接串里的密码和私钥，会替换成 [hidden]。字段名保留，AI 仍能看懂配置。", "Such as PASSWORD=…, api_key, Bearer tokens, passwords in connection strings and private keys; they become [hidden]. Names stay, so the AI can still read the configuration.")}</span></span></label>
          <label className="flex items-start gap-2"><Checkbox className="mt-0.5" checked={value.maskAddresses} disabled={busy} onChange={(event) => void save({ ...value, maskAddresses: event.target.checked })} /><span>{tx("同时隐藏 IP 地址", "Also hide IP addresses")}<span className="block text-xs text-muted-foreground">{tx("每个地址换成固定的代号（如 ip-3fa2c1），AI 仍能区分不同主机，但不知道真实地址。127.0.0.1 保留。", "Each address becomes a fixed alias such as ip-3fa2c1: the AI can still tell hosts apart without learning where they are. 127.0.0.1 is kept.")}</span></span></label>
          {!value.redact && <p className="rounded-md border border-warning/40 bg-warning/10 p-2 text-xs">{tx("已关闭隐藏：密码和密钥会原样发给模型服务商。", "Hiding is off: passwords and keys go to the provider as they are.")}</p>}
        </>}
      </CardContent>
    </Card>
  );
}
