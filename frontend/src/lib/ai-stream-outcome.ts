export function appendAIStreamOutcome(content: string, outcome: string) {
  return content ? content + "\n\n" + outcome : outcome;
}

export function settlePendingAIStream<T extends {
  role: string;
  content: string;
  pending?: boolean;
  status?: string;
}>(messages: T[], outcome: string): T[] {
  for (let index = messages.length - 1; index >= 0; index -= 1) {
    const message = messages[index];
    if (message.role !== "assistant" || !message.pending) continue;
    return [
      ...messages.slice(0, index),
      {
        ...message,
        content: appendAIStreamOutcome(message.content, outcome),
        pending: false,
        status: "interrupted",
      },
      ...messages.slice(index + 1),
    ];
  }
  return messages;
}
