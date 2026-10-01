export function backupArtifactIDFromPath(pathname: string): string {
  const match = pathname.match(/\/backups\/artifacts\/([^/?]+)/);
  if (match) return decodeURIComponent(match[1]);
  const query = pathname.split("?", 2)[1] || "";
  return new URLSearchParams(query).get("artifactId") || "";
}
