# V4 AI Conversation History Boundary

The production AI assistant previously kept its message history only in a
browser array. A page refresh lost the visible conversation, and future
requests could diverge from the Go service's persisted message history.

The runtime now:

- lists the authenticated user's conversations from `/api/v4/ai/conversations`;
- selects the latest conversation for the current Host and restores its
  persisted messages;
- reads the current conversation from Go before every chat request and sends
  only the bounded recent server history plus the new user message;
- keeps no browser-owned `state.history` business state.

Conversation ownership, Host authorization, provider credentials, streaming,
usage recording, and persistence remain server-side in `AIService`.

Verification:

```text
go test ./internal/web -run 'TestAIProductionRuntimeRestoresServerOwnedConversationHistory|TestAIConversationAndStreamAPIIsUserScoped' -count=1
node --check web/static/js/ai-runtime.js
git diff --check
```
