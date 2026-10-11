# Third-batch managed Compose compatibility checkpoint

Production Panel remains 6e77986 / schema 27. The official software task 7dbe5150-c28c-4ccf-85e6-98f618fb4df1 completed installation of Compose 2.39.4; independent target readback confirms its pinned SHA-256. The shared system Compose 1.18.0 remains unchanged.

Managed project save/read/validation passed. Project start failed with a closed, sanitized Docker security-option compatibility error on Docker 1.13.1 / API 1.26. Ordinary managed containers already use the portable `no-new-privileges` spelling; managed Compose generated `no-new-privileges:true`. The checkpoint aligns the spelling while retaining capability drop and read-only confinement. A regression test fails on the previous generated configuration and passes after correction. Targeted dockerbroker/software tests pass. Actual lifecycle verification is still pending, and this checkpoint is not evidence of successful deployment or application operation.

Only the affected broker needs an incremental update; no Panel/schema/contract change is required. Keep the existing broker, Agent identity and configuration as rollback material. Production visual evidence remains separate from API/target verification.

## Restart budget observation follow-up

After the portable security option update, the same managed project actually started, served the expected content, returned logs, restarted and stopped. A second up was rejected during capacity observation. Independent inspect on the owned stopped container returned `NanoCpus=1e+08` and `Memory=6.7108864e+07`, with about 2.5 GiB physical memory available. The observation used ParseInt and rejected this old-CLI exponent formatting; this was a parsing failure, not exhausted memory.

Resource parsing now accepts exact nonnegative integer exponent representations with bounded input/exponents, rejects fractional and unbounded values, and leaves cumulative limits unchanged. Targeted regression covers both real observed values and rejection boundaries. Lifecycle after this correction still requires target verification; historical failed tasks remain failed.
