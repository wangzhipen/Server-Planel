export function withNotificationReadState(
  current: ReadonlySet<string>,
  notificationId: string,
  isRead: boolean,
): Set<string> {
  const next = new Set(current);
  if (isRead) next.add(notificationId);
  else next.delete(notificationId);
  return next;
}
