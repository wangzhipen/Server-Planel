export function canSubmitAIChat(input: string, provider: unknown): boolean {
  return Boolean(input.trim() && provider);
}
