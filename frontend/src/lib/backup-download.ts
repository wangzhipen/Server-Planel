// The panel only hands out archives it has verified, so downloading one that
// was never verified (every scheduled backup starts that way) verifies it
// first, the same way a restore does.
type ArchiveApi = {
  verifyBackupArtifact(artifactID: string): Promise<unknown>;
  downloadBackupArtifact(artifactID: string): Promise<Response>;
};

/** Verifies the archive when needed, then fetches it. A failed check stops before the download. */
export async function fetchArchive(item: { id: string; verification?: string }, api: ArchiveApi): Promise<Response> {
  if (item.verification !== "verified") await api.verifyBackupArtifact(item.id);
  return api.downloadBackupArtifact(item.id);
}
