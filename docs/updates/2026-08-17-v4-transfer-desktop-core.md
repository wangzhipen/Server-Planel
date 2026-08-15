# V4 transfer and desktop core

The V4 mainline now contains a persisted transfer task model, a dual-host
authorization boundary, an Agent tunnel relay that forwards bounded frames,
and an in-memory RemoteDesktop session model with capability-driven RDP/VNC
selection. Desktop credentials are held only by the session object and are
removed on close; arbitrary browser TCP targets are not accepted.
