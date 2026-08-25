import { FormEvent, useMemo, useState } from "react";
import { Bot, Loader2, MessageSquare, Send, ShieldCheck, Sparkles, UserRound } from "lucide-react";
import { v8Api, type V8AIChatRequest } from "@/api/v8";
import { useAsync } from "@/hooks/use-async";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";

interface ChatMessage {
  role: "user" | "assistant" | "system";
  content: string;
}

async function readStream(response: Response) {
  if (!response.body) return response.text();
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  let output = "";
  while (true) {
    const next = await reader.read();
    if (next.done) break;
    buffer += decoder.decode(next.value, { stream: true });
    const records = buffer.split(/\r?\n\r?\n/);
    buffer = records.pop() || "";
    for (const record of records) {
      const line = record.split(/\r?\n/).find((item) => item.startsWith("data:"));
      if (!line) continue;
      try {
        const event = JSON.parse(line.slice(5).trim()) as { type?: string; content?: string; message?: string };
        if (event.type === "error") throw new Error(event.message || "AI stream failed");
        if (event.type === "delta") output += event.content || "";
      } catch (error) {
        if (error instanceof Error && error.message !== "Unexpected end of JSON input") throw error;
      }
    }
  }
  return output;
}

export function AIAssistantPage() {
  const { t } = useI18n();
  const { selectedHostId } = useAppStore();
  const { toast } = useToast();
  const providers = useAsync(v8Api.listAIProviders, []);
  const [messages, setMessages] = useState<ChatMessage[]>([{ role: "system", content: t("ai.systemMessage") }]);
  const [input, setInput] = useState("");
  const [sending, setSending] = useState(false);
  const provider = useMemo(() => providers.data?.providers?.[0] as Record<string, unknown> | undefined, [providers.data]);

  async function submit(event: FormEvent) {
    event.preventDefault();
    const content = input.trim();
    if (!content || sending) return;
    const providerId = String(provider?.id || provider?.ID || "");
    if (!providerId) {
      toast(t("ai.providerMissing"), t("ai.providerMissingDescription"));
      return;
    }
    const nextMessages = [...messages.filter((message) => message.role !== "system"), { role: "user" as const, content }];
    setMessages((current) => [...current, { role: "user", content }]);
    setInput("");
    setSending(true);
    try {
      const payload: V8AIChatRequest = {
        contextType: "ai-assistant",
        conversationId: "",
        hostId: selectedHostId,
        messages: nextMessages.map((message) => ({ role: message.role, content: message.content })),
        model: String(provider?.model || ""),
        providerId,
        reasoning: false,
      };
      const response = await v8Api.chatAI(payload);
      const answer = await readStream(response);
      setMessages((current) => [...current, { role: "assistant", content: answer || t("ai.noResponse") }]);
    } catch (error) {
      const message = errorMessage(error, t);
      setMessages((current) => [...current, { role: "assistant", content: message }]);
      toast(t("ai.requestFailed"), message);
    } finally {
      setSending(false);
    }
  }

  return (
    <div className="space-y-6">
      <div><p className="text-2xl font-semibold tracking-tight">{t("ai.title")}</p><p className="mt-1 text-sm text-muted-foreground">{t("ai.description")}</p></div>
      <section className="grid gap-6 xl:grid-cols-[1fr_.34fr]">
        <Card className="min-h-[620px]"><CardHeader><div className="flex items-center justify-between"><div className="flex items-center gap-3"><div className="grid h-10 w-10 place-items-center rounded-xl bg-primary text-primary-foreground"><Bot className="h-5 w-5" /></div><div><CardTitle>{t("ai.conversation")}</CardTitle><CardDescription>{t("ai.conversationDescription")}</CardDescription></div></div><Badge variant={provider ? "success" : "warning"}>{provider ? t("ai.connected") : t("ai.waitingProvider")}</Badge></div></CardHeader><CardContent className="flex min-h-[500px] flex-col"><div className="flex-1 space-y-4 overflow-auto rounded-xl bg-muted/30 p-4">{messages.map((message, index) => <div key={String(index) + message.role} className={"flex gap-3 " + (message.role === "user" ? "justify-end" : "")}><div className={"grid h-8 w-8 shrink-0 place-items-center rounded-full " + (message.role === "user" ? "order-2 bg-slate-900 text-white dark:bg-white dark:text-slate-900" : "bg-primary/10 text-primary")}>{message.role === "user" ? <UserRound className="h-4 w-4" /> : <Bot className="h-4 w-4" />}</div><div className={"max-w-[80%] rounded-xl px-4 py-3 text-sm leading-6 " + (message.role === "user" ? "bg-primary text-primary-foreground" : "bg-card shadow-sm")}>{message.content}</div></div>)}</div><form onSubmit={submit} className="mt-4 flex gap-3"><Textarea value={input} onChange={(event) => setInput(event.target.value)} placeholder={t("ai.placeholder")} className="min-h-12 resize-none" disabled={sending} /><Button type="submit" aria-label={t("common.execute")} size="icon" disabled={sending || !input.trim()}>{sending ? <Loader2 className="h-4 w-4 animate-spin" /> : <Send className="h-4 w-4" />}</Button></form></CardContent></Card>
        <div className="space-y-4"><Card><CardHeader><CardTitle className="flex items-center gap-2"><ShieldCheck className="h-4 w-4 text-emerald-600" />{t("ai.securityBoundary")}</CardTitle></CardHeader><CardContent className="space-y-3 text-sm text-muted-foreground"><p>{t("ai.readOnlyContext")}</p><p>{t("ai.hostPermission")}</p><p>{t("ai.auditCalls")}</p><p>{t("ai.noDangerousCommands")}</p></CardContent></Card><Card><CardHeader><CardTitle>{t("ai.suggestions")}</CardTitle><CardDescription>{t("ai.suggestionsDescription")}</CardDescription></CardHeader><CardContent className="space-y-2">{[t("ai.currentStatus"), t("ai.highCpu"), t("ai.nginxLogs")].map((prompt) => <button key={prompt} type="button" onClick={() => setInput(prompt)} className="flex w-full items-center gap-2 rounded-lg border p-3 text-left text-sm transition-colors hover:bg-muted"><MessageSquare className="h-4 w-4 text-primary" />{prompt}</button>)}</CardContent></Card><Card className="bg-gradient-to-br from-primary/10 to-accent"><CardContent className="pt-5"><Sparkles className="h-5 w-5 text-primary" /><p className="mt-3 text-sm font-medium">{t("ai.clientTitle")}</p><p className="mt-1 text-xs leading-5 text-muted-foreground">{t("ai.clientDescription")}</p></CardContent></Card></div>
      </section>
    </div>
  );
}
