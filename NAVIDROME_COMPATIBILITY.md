# Navidrome compatibility

Navidrome **v0.65.0** is the production support floor. The current Wrapped
plugin ABI first works on v0.64.0. Use the runtime results to assess the
plugin, and the upstream advisories to assess the server. v0.64.1 fixed
Subsonic authentication throttling and library filtering. v0.65.0 adds fixes
for trusted proxy authentication, artwork serving and further library scoping.
[v0.64.1 security fixes](https://github.com/navidrome/navidrome/releases/tag/v0.64.1#security)
· [v0.65.0 security fixes](https://github.com/navidrome/navidrome/releases/tag/v0.65.0#security)

| Navidrome | Install and ABI | Historical collection | Wrapped permissions and security smoke | Deployment status |
| --- | --- | --- | --- | --- |
| v0.65.0 | Enabled, initialized and scheduled | Passed | Passed | Supported |
| v0.64.2 (the version used by SynoCommunity) | Enabled, initialized and scheduled | Passed | Passed in Docker | Functionally compatible, below the production security floor |
| v0.64.1 | Enabled, initialized and scheduled | Passed | Passed | Functionally compatible, below the production security floor |
| v0.64.0 | Enabled, initialized and scheduled | Passed | Passed | Functionally compatible, also lacks the v0.64.1 security fixes |
| v0.63.2 | HTTP 422, missing `scrobbleretriever_getscrobbles` | Blocked at load | Unverified | Incompatible |
| v0.62.0 | HTTP 422, missing `matcher_matchsongs` | Blocked at load | Unverified | Incompatible |

Upgrade an incompatible server to the supported release to preserve historical
reports and the current permission model. The v0.64.2 result covers the upstream
container image. The SynoCommunity package and its local HTTP variant were not
tested.

## Host ABI and behavior

The Go 1.27.5 WASI artifact uses the v0.65.0 PDK at
`b2debbb31c4c`. It exports `_initialize`, `nd_on_init`,
`nd_scheduler_callback`, `nd_task_execute` and `memory`. Standard WASI and Extism imports
include memory operations, logging and `config_get`. The latter reads
`ingest_url`, `ingest_token`, `report_timezone` and `report_year` from the
admin configuration. The `extism:host/user` imports use an Extism
pointer to a JSON request and return a pointer to a JSON result or error.

| Imports | Contract used by Wrapped |
| --- | --- |
| `scheduler_scheduleonetime`, `scheduler_schedulerecurring` | The lifecycle export schedules an on-load callback and a nightly run at 04:00 server time. The scheduler export receives the schedule ID in its JSON request. The normal call timeout is 30 seconds. |
| `task_createqueue`, `task_enqueue` | The lifecycle export creates a single-worker queue and the scheduler enqueues each listener's report year. Navidrome v0.65.0 allows up to 60 seconds per listener, subject to the server cap. The v0.64 releases use a 30-second limit per listener. |
| `users_getusers` | Lists assigned usernames when scheduling jobs and rechecks the listener's assignment when each job starts. Configuration uses the admin plugin endpoint with JSON-encoded user IDs and library IDs. |
| `scrobbleretriever_getscrobbles` | Reads the assigned listener's history in pages of up to 5,000, with inclusive Unix-second bounds and host-supplied continuation options. Enable scrobble history before collecting plays. |
| `matcher_matchsongs` | Resolves media IDs in input order for the specified listener. The host intersects listener and plugin library access and leaves disallowed entries unmatched. |
| `subsonicapi_callraw` | Retrieves track and album covers as the assigned listener. |
| `http_send` | Sends a buffered POST with headers, byte body and `noFollowRedirects`. The host checks private addresses at dial time. The buffered response cap is 10 MiB. Wrapped enforces its own 8 MiB upload cap. |

The manifest declares HTTP, scheduler, task queue, users, Subsonic API,
scrobble retrieval, Matcher and library permissions. v0.63.0 added Matcher,
and v0.64.0 added ScrobbleRetriever. v0.65.0 adds the streaming HTTP host API
alongside the buffered API used by Wrapped.
[v0.62.0 loader](https://github.com/navidrome/navidrome/blob/v0.62.0/plugins/manager_loader.go)
· [v0.63.0 release](https://github.com/navidrome/navidrome/releases/tag/v0.63.0#plugins)
· [v0.63.2 loader](https://github.com/navidrome/navidrome/blob/v0.63.2/plugins/manager_loader.go)
· [v0.64.0 loader](https://github.com/navidrome/navidrome/blob/v0.64.0/plugins/manager_loader.go)
· [v0.64.1 loader](https://github.com/navidrome/navidrome/blob/v0.64.1/plugins/manager_loader.go)
· [v0.64.2 loader](https://github.com/navidrome/navidrome/blob/v0.64.2/plugins/manager_loader.go)
· [v0.65.0 loader](https://github.com/navidrome/navidrome/blob/v0.65.0/plugins/manager_loader.go)

The tagged host implementations describe the details above.
[Scheduler](https://github.com/navidrome/navidrome/blob/v0.64.2/plugins/host_scheduler.go)
· [History](https://github.com/navidrome/navidrome/blob/v0.64.2/plugins/host_scrobbleretriever.go)
· [Matcher](https://github.com/navidrome/navidrome/blob/v0.64.2/plugins/host_matcher.go)
· [Subsonic](https://github.com/navidrome/navidrome/blob/v0.64.2/plugins/host_subsonicapi.go)
· [HTTP](https://github.com/navidrome/navidrome/blob/v0.64.2/plugins/host_httpclient.go)
· [Admin API](https://github.com/navidrome/navidrome/blob/v0.64.2/server/nativeapi/plugin.go)

## Runtime evidence

The queued plugin passed the full compatibility matrix on 2026-12-12.
On v0.65.0 and each v0.64 release in the table, the worker published both
historical years. v0.63.2 and v0.62.0 still rejected the plugin at load with
the missing host imports listed above.

The 2026-12-12 run before listener jobs moved to the task queue used the
[pinned image manifests](preview/navidrome-images.txt)
on Linux arm64 with fresh data for each version, one Linux service build and
one HTTPS fixture. SHA-256 values from that run follow.

| Artifact | SHA-256 |
| --- | --- |
| Original `.ndp` from `make build-plugin` | `a1e22b81a0215e270272e2b72d88596388cecc4e3ffd69d7a15a0a7b00abd755` |
| Preview `.ndp` with the fixture hostname and IP grant | `389120b371f0d35bbc687e458f690c13be682e9d68cea05c0bc7bc06167cafeb` |
| `plugin.wasm` shared by both packages | `8fad640997abc6173bce709687c6b6a21cd122e29b061296178d75fde86f179f` |

The successful hosts returned HTTP 204 for both reports in each backfill year.
The 2024 reports contained two plays for listener A and one for listener B.
The 2025 reports contained 5,005 plays for listener A, including one unresolved
play, and one play for listener B. The unassigned listener had no report.
The smoke test also checks the year boundaries in Europe/Nicosia, track and
album covers, ownership for HTML, JSON, CSV and ZIP, missing and invalid
ingest credentials, forged proxy headers, redirect refusal, private endpoint
denial without a grant and secret redaction. Equal and stale uploads
return 204 and preserve the preceding snapshot. The 503 fixture receives two
attempts per listener and preserves both reports, as do the redirect and
private destination failures. The Go tests also exercise a failed history
page or Matcher batch after partial collection.

The [preview instructions](preview/README.md#compatibility-matrix) reproduce the
full run. CI runs the supported release, the two later v0.64 patches for
compatibility evidence, and explicit loader rejection checks for v0.63.2 and
v0.62.0.
