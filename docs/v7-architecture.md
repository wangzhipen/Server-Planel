# V7 Architecture

```text
Browser
  -> authenticated V7 API
  -> Service (plugin / app catalog / automation / license)
  -> Task + Audit boundary
  -> existing Executor
  -> Agent or Direct SSH
```

## Safety boundaries

- Plugin Marketplace persists signed-like metadata only. Registration never loads arbitrary Go, JavaScript or shell code.
- Application Marketplace returns catalog metadata and delegates deployment to the existing validated Docker request vocabulary.
- Automation actions are a closed enum. Cron is stored as five fields and never becomes a shell command.
- Every Host action passes `HostAccessResolver`; member actions cannot cross an assigned Host boundary.
- License edition and feature checks execute in the service layer, not only in UI visibility.
- Audit messages contain identifiers and outcomes only; password, token, secret and API key values are excluded.
