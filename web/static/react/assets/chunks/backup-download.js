async function c(i,a){return i.verification!=="verified"&&await a.verifyBackupArtifact(i.id),a.downloadBackupArtifact(i.id)}export{c as f};
