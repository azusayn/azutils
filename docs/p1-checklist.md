# P1 Issue Checklist

**Context:** P0 issues in `aigateway.Client` are fixed. This document tracks the remaining P1 findings from the workspace code review.

**Legend:** `- []` = open, `- [x]` = done. Mark an item complete by changing `[]` to `[x]`.

**Suggested order:** stream correctness first, then Lark security, then utility edge cases, then observability and provider parity.

## 1. aigateway — streams and client

- [] **AIGW-01 — Cancel upstream streaming when the consumer fails**
  `aigateway/client.go:98-142`
  `CreateChatStream` does not create a cancelable child context. If `onResponse` returns an error, the provider goroutine can remain blocked on `respCh <- resp` and the underlying HTTP stream stays open until the caller cancels the original context.
  *Fix:* create `ctx, cancel := context.WithCancel(ctx)` at the start of `CreateChatStream` and `defer cancel()`.

- [] **AIGW-02 — Streams cannot carry terminal errors**
  `aigateway/service.go:10`
  `Service.CreateChatStream` returns only `<-chan *ChatResponse`. OpenAI and OpenRouter implementations therefore close the channel on both normal completion and failure; callers cannot distinguish a truncated stream from a completed one.
  *Fix:* return a stream of events (`StreamEvent{Response *ChatResponse; Err error}`) or add a terminal error field/channel.

- [] **AIGW-03 — OpenAI stream errors are discarded**
  `aigateway/openai_compatible.go:92-115`
  The loop exits when `stream.Next()` returns false, but `stream.Err()` is never checked. Network errors and parse errors become a silent channel close.
  *Fix:* after the loop, propagate `stream.Err()` through the stream error channel.

- [] **AIGW-04 — OpenRouter stream errors are discarded**
  `aigateway/openrouter.go:53-67`
  `stream.Recv()` errors are returned from the goroutine without propagation. `io.EOF` is normal, but the current code drops non-EOF errors as well (and the SDK may collapse read errors into EOF).
  *Fix:* distinguish `errors.Is(err, io.EOF)`; propagate other errors via the stream error channel. If the SDK cannot expose truncation, consider fixing or replacing that layer.

- [] **AIGW-05 — Streamed responses skip local schema validation**
  `aigateway/openai_compatible.go:200-209`
  `buildStreamParams` calls `buildChatParams` and gets `checkSchema`/`schema`, but `openaiStreamParams` drops them. `WithResponseFormat(..., localSchemaCheck: true)` only validates non-streaming responses.
  *Fix:* keep the compiled schema in the stream params and validate the accumulated response, or explicitly document that local checks do not apply to streams.

## 2. aigateway — telemetry

- [] **AIGW-06 — Request model and provider name span attributes were removed**
  `aigateway/client.go:11-20`
  `gen_ai.request.model` and `gen_ai.provider.name` are no longer set; only `gen_ai.response.model` remains. Failed requests now have no model information in the span.
  *Fix:* re-add `gen_ai.request.model` and set it before the attempt. Add a client option or service capability for the provider name.

- [] **AIGW-07 — Token usage attributes are strings**
  `aigateway/client.go:178-187`, `telemetry/telemetry.go:9`
  Usage counts are formatted with `strconv.FormatInt`, but the GenAI semantic conventions define these attributes as integers. Backends cannot aggregate them numerically.
  *Fix:* add a typed span attribute setter (for example `SetIntAttribute`) or change the callback signature to accept `any` and emit `attribute.Int64`.

- [] **AIGW-08 — Embedding operation name violates semconv**
  `aigateway/client.go:24-27`, `:161`
  `OperationTypeEmbedding` is `"embedding"`; the semantic convention value is `"embeddings"`.
  *Fix:* change the constant value and update any dashboards or queries that depend on it.

- [] **AIGW-09 — Retry policy retries non-retryable errors and ignores cancellation**
  `aigateway/client.go:189-196`
  `attempt` retries every error, including validation errors, 4xx responses, and `context.Canceled`; it also has no backoff. A timed-out request that was actually billed can be charged again.
  *Fix:* retry only on 429/5xx/network errors, stop when `ctx.Err() != nil`, and add jittered backoff.

## 3. aigateway — OpenAI-compatible service

- [] **AIGW-10 — Nil response check happens after schema validation**
  `aigateway/openai_compatible.go:48-57`
  If the SDK returns `(nil, nil)`, `resp.Choices` panics before the nil check runs.
  *Fix:* move `if resp == nil` immediately after the error check.

- [] **AIGW-11 — Empty embedding input returns `(nil, nil)`**
  `aigateway/openai_compatible.go:365-369`
  Direct callers get `nil, nil`; through `Client` this becomes `"nil embedding response"` and is retried as if it were transient.
  *Fix:* return an empty `EmbeddingResponse` with the requested model and zero usage, or a sentinel error that the retry policy treats as non-retryable.

- [] **AIGW-12 — Constructor name is still misspelled**
  `aigateway/openai_compatible.go:22`
  The type and file were renamed to `OpenAICompatible`, but `NewOpenAICompatileService` still contains the typo.
  *Fix:* add `NewOpenAICompatibleService` and keep the old function as a deprecated wrapper during migration.

## 4. aigateway — OpenRouter and model listing

- [] **AIGW-13 — Custom OpenRouter BaseURL is ignored**
  `aigateway/openrouter.go:16-20`
  `NewOpenRouterService` only passes the API key; `provider.GetBaseURL()` is unused, so self-hosted or proxied OpenRouter endpoints cannot be used.
  *Fix:* build `or.DefaultConfig(apiKey)`, override `BaseURL`, and call `or.NewClientWithConfig`.

- [] **AIGW-14 — `ListModels` leaves `Model.Type` and `Model.Protocol` empty**
  `aigateway/openai_compatible_provider.go:74`, `aigateway/openrouter_provider.go:43`
  Every returned model has only `Name`; the public `Model` fields `Type` and `Protocol` are always zero values.
  *Fix:* set `Protocol` (`chat_completions` by default). For OpenRouter, infer `Type` from `Architecture.OutputModalities`; for OpenAI-compatible providers, allow a configurable default.

- [] **AIGW-15 — Tool calls and finish reasons are not exposed**
  `aigateway/service.go:129-136`
  `WithTools` can send tool definitions, but `Choice`/`ChoiceMessage` only expose `Content` and `Role`. Callers must parse `Raw` to see tool calls and cannot see `finish_reason`.
  *Fix:* add `ToolCalls` and `FinishReason` to the response types and populate them in each provider.

## 5. im — Lark

- [] **IM-01 — Event deduplication map grows without bound**
  `im/lark.go:178-180`, `:212-217`
  Every received event ID is stored forever in a package-level `sync.Map`. Long-running bots leak memory, and empty event IDs also collapse unrelated messages.
  *Fix:* use a TTL/LRU cache and skip dedupe when `EventID == ""`.

- [] **IM-02 — Webhook has no signature or token verification**
  `im/lark.go:182-204`
  The handler accepts any POST body and echoes any `challenge`. An attacker who knows the URL can forge messages and trigger `onMessage`.
  *Fix:* verify `X-Lark-Signature` (or the verification token) before processing; reject invalid requests with 401/403.

- [] **IM-03 — ACK is delayed until after model processing**
  `im/lark.go:205-211`, `:238-249`
  `onMessage` and `SendMessage` run before the deferred `{"code":"0"}` response. Lark expects an ACK within 3 seconds and will retry slow requests.
  *Fix:* ACK immediately, then process asynchronously with a bounded worker and the dedupe cache.

- [] **IM-04 — Request body is read without a size limit**
  `im/lark.go:184`
  `io.ReadAll` can allocate unbounded memory from a malicious or malformed request.
  *Fix:* wrap `r.Body` with `http.MaxBytesReader` and return 413 on overflow.

## 6. im — Discord

- [] **IM-05 — Response bodies are closed with `defer` inside a loop**
  `im/discord.go:99`
  When sending multiple messages, connections remain open until `SendMessage` returns.
  *Fix:* close each body immediately after checking the status, or extract one request into a helper function.

- [] **IM-06 — Discord client has no HTTP timeout**
  `im/discord.go:95`
  `http.DefaultClient` has no timeout; a stalled Discord endpoint blocks the caller indefinitely.
  *Fix:* use a dedicated `http.Client{Timeout: ...}` or a context-aware client field.

- [] **IM-07 — `Embed.Color` has the wrong type**
  `im/discord.go:24`
  Discord expects an integer color; the struct declares `string`.
  *Fix:* change the field to `int` and add `omitempty` to optional embed fields.

## 7. Utilities

- [] **UTIL-01 — `str` helpers divide by zero on non-positive arguments**
  `str/str.go:13-16`, `:29-31`
  `WrapEveryNRunes(s, 0)` and `WrapAtWidth(s, 0)` panic; negative values also panic in `Grow`.
  *Fix:* guard `n <= 0` and `maxWidth <= 0` (return the input or a clear error) and add unit tests.

- [] **UTIL-02 — SQL builders panic or emit invalid SQL on inconsistent input**
  `sql/sql.go:20-58`, `:61-87`
  `BuildBatchUpdateSQL` indexes `colValues[0]`, `colTypes[j]`, and `colValues[j][i]` without length checks; a one-column update produces `SET ` with no assignments. `BuildBatchInsertSQL` does not validate row widths.
  *Fix:* validate matrix dimensions and return `(string, []any, error)`; reject empty or one-column updates and mismatched rows.

- [] **UTIL-03 — SQL identifiers are interpolated without quoting**
  `sql/sql.go:43-56`, `:78-85`
  `tableName` and column names go straight into the SQL string. This is safe only if every caller passes trusted identifiers.
  *Fix:* document the trust boundary or validate identifiers against a strict pattern; add quoting where needed.

- [] **UTIL-04 — Username checker contradicts its own regex**
  `validate/name_checker.go:75-76`, `:95-101`
  `BasicCheck` rejects all punctuation unless `allowPunct` is set, but `CheckUsername` allows `_` and `@` in its regex. Both characters are punctuation, so they can never pass.
  *Fix:* construct the checker with `WithAllowPunct()` and let the regex restrict allowed characters, or remove `_@` from the regex; hoist the regex to a package variable.

## 8. auth

- [] **AUTH-01 — JWT expiration is optional**
  `auth/auth.go:61-84`
  `jwt.ParseWithClaims` accepts tokens without `exp`. A leaked non-expiring token remains valid forever.
  *Fix:* pass `jwt.WithExpirationRequired()` (and optionally `jwt.WithIssuedAt()`) to the parser.

- [] **AUTH-02 — Subject is parsed as `int` and cast to `int32`**
  `auth/auth.go:106-116`
  `strconv.Atoi` accepts values outside the int32 range; the cast silently wraps.
  *Fix:* use `strconv.ParseInt(sub, 10, 32)` and return an error on overflow.

- [] **AUTH-03 — Key rotation ignores `kid`**
  `auth/auth.go:49`, `:61-81`
  `GenerateAccessToken` writes a `kid`, but `ValidateAccessToken` ignores it and uses one caller-supplied key. Rotated tokens cannot select their signing key.
  *Fix:* accept a key resolver (`func(kid string) (any, error)`) and look up the key by `kid`; keep the current API as a single-key wrapper.

## 9. fetchers, mail, crypto

- [] **NET-01 — Vocaloid fetcher is not context-aware and has no timeout**
  `fetcher/vocaloid_db.go:39-49`, `:109`
  `getJSON` uses `http.Get`, and `GetVocaloidRankingMessage` starts from `context.Background()`. A slow VocaDB request can hang the job forever.
  *Fix:* accept `ctx` in all fetch functions, use `http.NewRequestWithContext`, and configure an `http.Client` timeout.

- [] **NET-02 — GitHub/Oricon collectors have no timeout or User-Agent**
  `fetcher/github_trending.go:22-45`, `fetcher/oricon_ranking.go:74-132`
  Colly collectors use defaults; GitHub can rate-limit requests without a meaningful User-Agent.
  *Fix:* set `SetRequestTimeout`, use a shared `http.Client`, and set a descriptive `User-Agent` header.

- [] **NET-03 — GitHub description extraction can pick the wrong paragraph**
  `fetcher/github_trending.go:32-34`
  `e.DOM.Find("p").Each` overwrites `description` for every paragraph; if the card contains multiple `<p>` elements, the last one wins.
  *Fix:* select the first paragraph (`.First()`) or use a more specific selector.

- [] **NET-04 — Mail sending has no timeout/context and assumes STARTTLS**
  `mail/mail.go:27-40`
  `email.Send` uses `net/smtp` with no context; `smtp.PlainAuth` only works over TLS/STARTTLS, so implicit-TLS port 465 configurations fail.
  *Fix:* add a context/timeout path, validate recipients, and document the supported TLS mode (or use an explicit TLS sender).

- [] **NET-05 — Crypto random helpers panic on negative lengths**
  `crypto/crypto.go:21-31`
  `make([]byte, length)` panics for negative input; the hex helper also returns `2*length` characters despite the comment.
  *Fix:* reject negative lengths and clarify the documented output length.

## Suggested first pass

1. **AIGW-01, AIGW-02, AIGW-03, AIGW-04, AIGW-05** — stream correctness; do this before adding more providers.
2. **IM-01, IM-02, IM-03** — security and reliability of the Lark webhook.
3. **UTIL-01, UTIL-02, UTIL-04** — cheap edge-case fixes with high panic potential.
4. **AUTH-01, AUTH-02** — token hardening.
5. **AIGW-06 … AIGW-15, NET-01 … NET-05** — observability, provider parity, and network hardening.
