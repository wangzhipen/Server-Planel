# V4 Direct Linux Acceptance

## Executed

- Built an isolated Go Panel from the current source on `127.0.0.1:8445`.
- Configured one strict SHA-256 SSH host-key fingerprint for the Linux SSH
  target `192.168.64.125:22`; no insecure host-key callback was used by the
  Panel.
- Created a server-side encrypted credential reference and a Direct Host with
  the Linux root test account. The credential was sent only to the local
  acceptance runtime and was not logged or committed.
- The authenticated HTTP path returned a live Direct monitoring sample with
  `source=direct_ssh` and a live Host Operations overview with `Source=direct`.
- The authenticated Direct WebSocket opened a PTY through Go SSH. `printf`
  returned an identity marker and Chinese text through the PTY.
- The authenticated Direct SFTP WebSocket completed `list`/root discovery,
  `mkdir`, `upload.begin`, acknowledged chunk upload, SHA-256 finalize, `stat`,
  `rename`, and streamed `download` framing. The final client logout returned
  the normal `302` response.
- A second strict-key integration run verified successful read-only SSH plus
  rejection of an invalid fingerprint, invalid password, handshake timeout,
  and cancelled context.

## Safety Boundary

The acceptance created unique files below `/tmp` and intentionally did not
invoke the remote delete operation, in accordance with the repository's
explicit no-delete instruction. The isolated Panel was stopped after the
run; its local acceptance artifacts and remote test files were left intact.

## Remaining

- Browser upload target-mode and resumable browser acceptance remain pending.
- Live audit/alert delivery and configured AI provider streaming remain
  pending. Windows winget remains blocked by the LocalSystem environment.
