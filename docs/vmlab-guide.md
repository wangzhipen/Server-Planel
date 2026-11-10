# VM lab user guide

The guide users read is inside the client: VM lab → Guide (使用说明). Its sources are
`frontend/src/content/vmlab-guide.zh.md` and `frontend/src/content/vmlab-guide.en.md`;
edit those, and keep both languages in step with the interface.

The QEMU pack the lab installs is made with `desktop/tools/qemupack` from an installed
QEMU for Windows and kept in `build/cache/qemu/qemu-win64.zip`. The release copies it
next to the client only when its SHA-256 matches `qemuPackSHA256` in
`desktop/vmlab_qemupack.go`; after making a new pack, update that constant,
`qemuPackVersion` and `qemuPackSizeMB`.
