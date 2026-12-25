# Sneat conversational runtime (`sneat-go-core/convo`)

Transport-independent layer that makes Sneat usable through natural-language
conversations. The LLM interprets language into **typed actions**; the
runtime validates them and executes them through **application facades** —
never DALgo, never business logic of its own.

This is a nested Go module with its own `go.mod` and its own `convo/vX.Y.Z`
tags, like `convospec`. It imports no extension and no bot framework, so a
any client can use it: `sneat-cli` is a public example.

```text
Transport (Telegram bot profile / CLI / web chat / voice ...)
        │  convomodel.Request{UserID, SpaceID, Text, Scope}
        ▼
convoruntime.Registry ── catalogs declared by extensions (convospec)
        │  fail-open trigger prefilter narrows the action set
        ▼
convoruntime.Runtime ── ONE convollm.Client call (llmanthropic, or llmmock)
        ▼
Typed ActionCalls ── validated ── resolved (name → ID) ── confirmed if destructive
        ▼
<id>/backend catalog → convo4<id> port → <id>/backend/botapi → facade4X → DALgo
```

## Packages

| Package | Purpose |
|---|---|
| `convomodel` | Request/Response/ActionCall/PendingAction/Clarification (no deps on botsfw or facades) |
| `../convospec` | The action specification: a separate dependency-free module, so a contract lib can declare a catalog |
| `convollm` | Provider-agnostic LLM client interface |
| `convollm/llmmock` | Deterministic mock: scripted fixtures + each catalog's own declared rules (`convospec.Rule`/`RuleFunc`/`ScopedRuleFunc`); default until API keys are provisioned |
| `convollm/llmanthropic` | Cloud client. The only package here that imports the Anthropic SDK; a consumer that does not import it does not build the SDK |
| `convodates` | Shared date/time extraction for interpretation rules |
| `convoruntime` | Orchestrator: prompt build → LLM → validate → resolve → execute / stage confirmation / clarify |

Catalogs live with the extension that owns them, and hosts compose them:

| Where | What |
|---|---|
| `contactus/backend/actions4contactus`, `assetus/backend/actions4assetus` | Catalogs whose port is injected |
| `calendarius/backend/actions4calendarius`, `listus/backend/actions4listus`, `trackus/backend/actions4trackus` | Catalogs bound to the `convo4<id>` contract each extension declares |
| `togethered/backend/actions4togd` | Definitions and rules only; the host binds the handlers |
| `sneat-cli` | A host: `sneat convo` runs the runtime over these catalogs with the mock LLM |

## Key rules

- This module MUST NOT import `botsfw` or any extension — transports adapt to
  `convomodel`.
- Handlers call facades only. Missing read capability? Extend the facade in
  the owning extension repo (that's how `GetList`, `GetContactBriefs`,
  `GetRecurringHappeningBriefs`, `GetActiveSingleHappenings` came to be).
- Scope comes from the client identity: extension-specific bots pass their
  own catalog ID only (ListusBot → `["listus"]`); SneatBot passes nil (all).
- Destructive actions (`Confirm: true`) are staged as `PendingAction` and
  executed only via `ResolvePending(..., approved=true)`. Transports persist
  the pending action themselves (Telegram: chat var JSON).
- Args that a `Resolve` step adds (e.g. `contactID`) must be declared in the
  ActionDef — `ResolvePending` re-validates args after the transport's JSON
  round-trip to restore Go types.
- Prefer clarification over guessing: ambiguity → `ClarificationError`.

## Extension-owned conversational grammar

`convollm/llmmock` holds no extension's grammar itself. Every catalog declares
its own deterministic interpretation beside its action catalog and attaches it via `Catalog().MustWithRules` / `.WithScopedRules`; the mock only
consumes what a host composes into it via `WithCatalogRules` /
`WithScopedCatalogRules` (see `convoruntime.Registry.Rules` / `.RuleFuncs` /
`.ScopedRuleFuncs` and `convollm/llmmock/catalogrules.go`). listus's grammar
lives in its contract lib, `sneat-ext-contracts/listus/convo4listus`, which — like
every contract lib — depends only on `sneat-go-core/convospec`.

Three seams express a catalog's interpretation, in order of preference:

- `convospec.Rule` — a declarative pattern → action call with `$n` capture
  substitution, typed and validated against the action's ArgDefs. Prefer
  this; it is inspectable data.
- `convospec.RuleFunc` — for interpretations a declarative Rule cannot
  express: several calls from one message, relative-date arithmetic, a
  lookup table (e.g. mapping a list-name word to its listID), or a
  conditional target ("bought milk" is a set-done, not an add).
- `convospec.ScopedRuleFunc` — for interpretations that depend on WHICH
  actions are on offer this turn, not on the text alone. listus's
  `ruleBareItemInListScope` is the example: a bare noun like "milk" means
  "add it to the shopping list" only when Listus is the sole extension
  listening — `convospec.OnlyCatalogInScope` is the shared check for that.

## Testing

`go test ./...` in this directory runs the unit tests, with invented grammars
only. Each extension tests its own catalog: user text → mock LLM → typed
actions → facades → `dalgo2memory` → reply. No Telegram, Firestore or cloud LLM
is required.

Known in-memory limitation: `dalgo2memory` ignores field-path/DeleteField
updates, so brief-map removals (e.g. contact deletion) are only observable
against Firestore.
