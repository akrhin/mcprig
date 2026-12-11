# notify Specification

## Purpose

Defines what the panel sends to a set's webhook when the set breaks: the three
events and their triggers, the JSON body, the one-event-per-transition
deduplication kept in process memory, the retry budget, and the rules that keep
secrets and the webhook address out of the body and the log. The `notify` field
rules and the write-time `400` are specified here; the surrounding registry and
set-update API are `config-format` and `panel-api`; crash and restart semantics
and the five-attempt restart budget are `manager-lifecycle`. The
operator-facing description is `docs/en/configuration.md`.

## Requirements

### Requirement: Events and triggers

The manager MUST emit exactly three event kinds to a set's webhook:
`set.crashed` when the set process exits non-zero (`server` empty, `code` the
exit code); `set.restart_failed` when all five restart attempts are spent or a
restart after a crash fails (`server` empty, `code` the last exit code);
`server.unhealthy` when a server of the set stops answering (`server` its name,
no `code`).

#### Scenario: Crash reports the exit code

- **WHEN** the set process exits with code 1 while restart budget remains
- **THEN** a `set.crashed` event is sent with `code: 1` and no `server`

#### Scenario: Spent budget reports failure

- **WHEN** the set exits non-zero after all five restart attempts were used
- **THEN** a `set.restart_failed` event is sent with the last exit code

#### Scenario: Failed restart reports failure

- **WHEN** a restart after a crash fails because the port is busy or the key was revoked
- **THEN** a `set.restart_failed` event is sent with the code of the crash exit

#### Scenario: Unhealthy server is named

- **WHEN** a server of the set stops answering
- **THEN** a `server.unhealthy` event is sent with that server's name and no `code`

### Requirement: Body shape

Each event MUST be a `POST` with `Content-Type: application/json` carrying only
`event`, `set`, `server` (omitted when empty), `code` (omitted when zero) and
`at` (the event time in RFC3339 UTC). No other field may appear.

#### Scenario: Crash body

- **WHEN** `set.crashed` fires for set `main` with exit code 1
- **THEN** the body is `{"event": "set.crashed", "set": "main", "code": 1, "at": "2026-11-15T13:40:00Z"}` with no `server` key

#### Scenario: Unhealthy body

- **WHEN** `server.unhealthy` fires for server `fs`
- **THEN** the body carries `server: "fs"` and no `code` key

### Requirement: One event per transition

Events MUST be deduplicated by `set/server` in process memory: while the same
event is recorded for a key, a repeated identical transition stays silent, but
a different event for the same key is sent, so a crash and a failed restart are
two events of one incident. The marks are memory-only, so a panel restart sends
the event once more.

#### Scenario: Same state stays silent

- **WHEN** the same transition is reported twice for one `set/server` key with no successful start or recovery between
- **THEN** only the first report is sent

#### Scenario: Two events of one incident

- **WHEN** a crash is followed by a failed restart
- **THEN** both `set.crashed` and `set.restart_failed` are sent for the same set

#### Scenario: Panel restart resends

- **WHEN** the panel restarts and the set breaks again
- **THEN** the event is sent again even though it was already sent before the restart

### Requirement: Recovery and deletion clear transitions

A successful start MUST clear the set's mark and a recovered server MUST clear
its own, so the next breakage is a new event. Deleting a set MUST clear all its
marks, so a new set with the same id is not silenced. A delivery that fails all
attempts MUST drop the mark unless a newer transition overwrote it, so the next
identical event is sent again.

#### Scenario: Start reopens the transition

- **WHEN** a set starts successfully after a crash and crashes again later
- **THEN** a new `set.crashed` event is sent

#### Scenario: Recovered server reopens

- **WHEN** a server recovers and later stops answering again
- **THEN** a new `server.unhealthy` event is sent

#### Scenario: Reused id is not silenced

- **WHEN** a set is deleted and a new set with the same id crashes
- **THEN** the event is sent

#### Scenario: Failed delivery does not suppress

- **WHEN** all three attempts fail and no newer transition overwrote the mark
- **THEN** the next identical event is sent again

### Requirement: Delivery budget

Delivery MUST run in its own goroutine so a crash or a restart never waits for
the webhook. Each event MUST be attempted at most three times with a 5-second
timeout per attempt and pauses of 100 ms then 300 ms between attempts; any 2xx
answer is success and stops the retries.

#### Scenario: Crash does not wait

- **WHEN** the webhook is slow or unreachable and the set crashes
- **THEN** the crash handling and the restart proceed without waiting for the delivery

#### Scenario: Any 2xx is success

- **WHEN** the first attempt answers 500 and the second answers 204
- **THEN** delivery succeeds after the 100 ms pause and no third attempt is made

#### Scenario: Three attempts at most

- **WHEN** every attempt fails
- **THEN** exactly three attempts are made, 100 ms and 300 ms apart, and the event is reported undelivered

### Requirement: No secrets in the body

The body MUST carry identifiers and the exit code only: no token, no `env`, no
command. The webhook is an external host and MUST NOT be trusted with the set's
secrets.

#### Scenario: Secrets stay home

- **WHEN** a set whose registry record holds a token and whose servers have `env` and commands crashes
- **THEN** the webhook body carries none of them

### Requirement: Webhook address rules

The webhook MUST be an `http://` or `https://` address with a non-empty host; an
address that fails the write-time check MUST be rejected with `400`
(`panel-api`). Before every send the manager MUST re-check the scheme and host
and MUST refuse embedded `user:pass@` credentials, so a registry edited by hand
cannot redirect notifications. No block, `null` or an empty address means no
notifications.

#### Scenario: Bad scheme is refused on write

- **WHEN** an update sets `notify.webhook` to an `ftp://` address
- **THEN** the answer is `400` and the stored value is unchanged

#### Scenario: Hand-edited registry cannot redirect

- **WHEN** the registry file is edited by hand to a `file://` address or one with `user:pass@`
- **THEN** no request is sent to that address

#### Scenario: No block, no notifications

- **WHEN** a set has no `notify` block, `null` or an empty webhook
- **THEN** no events are sent for it

### Requirement: Failure log without the address

When all attempts fail, the manager MUST log a warning naming the set and the
event. The webhook address MUST NOT appear in the log: a transport `*url.Error`
MUST be unwrapped to its cause, because it prints the full URL with any query
token.

#### Scenario: Warning names set and event

- **WHEN** all three attempts fail
- **THEN** the log carries a warning with the set id and the event name and no webhook address

#### Scenario: Transport error is unwrapped

- **WHEN** the request fails with a transport error whose URL carries a query token
- **THEN** the logged error is the underlying cause, not the full URL

## Sources

- `docs/history/audits/2026-12-11-spec-coverage.md:80` — L17 ledger row: events, dedup, retries, secret-free body, URL redaction
- `docs/history/audits/2026-12-11-spec-coverage.md:166` — wave 4 scope of `notify`
- `docs/en/configuration.md:529-565` — notify field, event table, body example, transition and delivery rules
- `internal/manager/notify.go:21-39` — three attempts, 5 s timeout, 100/300 ms backoff, event struct (code)
- `internal/manager/notify.go:61-125` — webhookOf, dedup by `set/server`, emit goroutine, clear and clearSet (code)
- `internal/manager/notify.go:134-191` — retries, warning without the address, `*url.Error` redaction, pre-send scheme/host/credential check, 2xx success (code)
- `internal/manager/runtime.go:36-37,362-363,387-460` — five-restart budget, clear on successful start, crash and restart-failed triggers (code)
- `internal/manager/health.go:295-328` — unhealthy transition and recovery clear (code)
- `internal/manager/api.go:1816-1819` — delete clears all transitions of the set (code)
- `internal/registry/types.go:65-82` — `Notify` block and write-time scheme/host check (code)
- `internal/registry/validate.go:548-568` — absent/null/object states of `notify` on update (code)
