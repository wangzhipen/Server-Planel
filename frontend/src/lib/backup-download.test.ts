import { describe, expect, it, vi } from "vitest";
import { fetchArchive } from "./backup-download";

// Scheduled backups are never verified, and the panel refuses to hand out an
// unverified archive, so Download was greyed out on every nightly backup in
// the backup center and failed on the website backup page (found in
// acceptance, r389).
describe("fetchArchive", () => {
  const api = () => ({
    verifyBackupArtifact: vi.fn(async () => ({})),
    downloadBackupArtifact: vi.fn(async () => new Response("data")),
  });

  it("verifies an unverified archive before downloading it", async () => {
    const calls = api();
    await fetchArchive({ id: "a1", verification: "not_verified" }, calls);
    expect(calls.verifyBackupArtifact).toHaveBeenCalledWith("a1");
    expect(calls.downloadBackupArtifact).toHaveBeenCalledWith("a1");
    expect(calls.verifyBackupArtifact.mock.invocationCallOrder[0]).toBeLessThan(calls.downloadBackupArtifact.mock.invocationCallOrder[0]);
  });

  it("does not download when the check fails", async () => {
    const calls = api();
    calls.verifyBackupArtifact.mockRejectedValueOnce(new Error("checksum mismatch"));
    await expect(fetchArchive({ id: "a2", verification: "not_verified" }, calls)).rejects.toThrow("checksum mismatch");
    expect(calls.downloadBackupArtifact).not.toHaveBeenCalled();
  });

  it("downloads a verified archive straight away", async () => {
    const calls = api();
    await fetchArchive({ id: "a3", verification: "verified" }, calls);
    expect(calls.verifyBackupArtifact).not.toHaveBeenCalled();
    expect(calls.downloadBackupArtifact).toHaveBeenCalledWith("a3");
  });
});
