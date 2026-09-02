export function canSubmitAIChat(input: string, provider: unknown): boolean {
  return Boolean(input.trim() && provider);
}

export function optionalAIHostId(hostId: string): { hostId?: string } {
  const normalized = hostId.trim();
  return normalized ? { hostId: normalized } : {};
}
