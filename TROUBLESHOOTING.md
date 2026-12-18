# Troubleshoot Navidrome Wrapped

Start with the Navidrome version, the installed Wrapped plugin and service
versions, and the report year. Check the Navidrome and Wrapped service logs
for the same refresh. Navidrome logs `Wrapped refresh queued` with the trigger,
year, and job counts. Wrapped logs `report ingest accepted` with the outcome
when it acknowledges an upload. Consult the proxy access log if the request
never reaches Wrapped. Share only redacted log excerpts and status codes.
To retry a refresh on demand, disable and re-enable the plugin.
[Compatibility matrix](NAVIDROME_COMPATIBILITY.md) · [Configuration](CONFIGURATION.md)

## Plugin fails to enable with a missing host import

Navidrome returns HTTP 422 when an import is missing. For example, v0.63.2
reports `scrobbleretriever_getscrobbles` and v0.62.0 reports
`matcher_matchsongs`. Check the Navidrome version and the error under
**Plugins** or in the server log. Upgrade to a supported Navidrome release
(v0.65.0 is the support floor), rescan the plugin folder, and enable the
plugin again. [Compatibility matrix](NAVIDROME_COMPATIBILITY.md)

## Plays are missing because scrobble history was disabled

An upload can succeed with zero plays or incomplete totals. Check the
running Navidrome configuration for `EnableScrobbleHistory`
(`ND_ENABLESCROBBLEHISTORY`) and verify that the listener's player submits
scrobbles. Check that the play falls in the selected report year, from
January 1 up to December 1 or the refresh start, whichever comes first.
Use the report timezone. Enable history, restart
Navidrome, and verify a newly recorded play after a refresh. Enabling history
starts recording new plays and leaves previously recorded history available.
[Navidrome settings](https://www.navidrome.org/docs/usage/configuration/options/) · [Report window](spec.md#collection)

## Plays count toward the total but track details are missing

Check the report's unresolved play count. In the Navidrome **Plugins**
settings, check the plugin's library grants and confirm that the assigned
listener can find the track in Navidrome. A scrobble may count as unresolved
if either grant is missing or the track is gone. Grant only the intended
library access to both and refresh the affected year. [Collection rules](spec.md#collection)

## Navidrome blocks an upload to a private address

The refresh log can show `HTTP transport failed on retry`, with no ingest
request in the proxy or Wrapped log. Resolve the configured ingest hostname
from the Navidrome host or container. If it resolves to a private address,
check the installed package's `permissions.http.requiredHosts` for the
hostname and the resolved IP or a covering CIDR. Rebuild and reinstall with
the narrow grant, then rescan and enable the plugin.
[Private ingest endpoint grants](CONFIGURATION.md#private-ingest-endpoint-grants)

## HTTPS certificate verification fails

A Navidrome-to-Wrapped TLS failure can also surface as
`HTTP transport failed on retry`. From the Navidrome runtime, send an empty
JSON object without credentials to the actual HTTPS ingest URL. Use that
runtime's trust store, or add `--cacert /path/to/ca-bundle.pem` to test an
intended private CA bundle.

```sh
curl -sS --max-time 10 -o /dev/null -w '%{http_code}\n' \
  -H 'Content-Type: application/json' --data '{}' \
  https://wrapped.example.com/api/v1/reports
```

HTTP 401 from Wrapped confirms that TLS succeeded and the request reached
ingest. If certificate verification fails, serve a chain valid for the
configured hostname and install the issuing CA in Navidrome's trust store.
The plugin refresh confirms the private endpoint grant as well.

For Wrapped-to-Navidrome TLS, a sign-in attempt can return HTTP 503. Check the
TLS result from `navidrome-wrapped diagnose` using the Wrapped account and
environment, with all SQLite clients stopped or against a standalone backup.
Fix the hostname or chain for `WRAPPED_NAVIDROME_URL` and, for a private CA,
configure its PEM trust bundle in the Wrapped runtime.
[Operator diagnostics](CONFIGURATION.md#authentication-and-startup-examples)

## Ingest returns HTTP 401 with the plugin enabled

Look for `ingest returned HTTP 401` in Navidrome and a Wrapped rejection with
`stage=authenticate`. Check privately that **Ingest token** in the plugin
matches the service's `WRAPPED_INGEST_TOKEN_FILE` and that the proxy forwards
`Authorization` on `POST /api/v1/reports`. If a token recently changed,
restart or recreate the service so it reads the file again, save the matching
plugin setting, and enable the plugin to retry.
[Token rotation](README.md#rotate-the-ingest-token)

## Ingest returns HTTP 204 and the report stays unchanged

Check Wrapped's ingest log for `outcome=unchanged` and the saved report's
`generated_at` in its JSON export. Equal and older uploads are acknowledged
with HTTP 204 and leave the existing snapshot intact. If a freshly generated
report is unexpectedly stale, check the Navidrome clock and verify the
listener and year. After correcting the cause, run a new refresh and look
for `outcome=committed`. [Ingest contract](spec.md#snapshot)

## The signed-in listener has no report

**No report available yet** means there is no saved report for that signed-in
listener. A saved report can display zero plays. In the Navidrome **Plugins**
settings, verify the exact listener account is assigned and the refresh has
the desired year. Look for its queue activity, collection errors, and a
committed upload. In proxy auth mode, also check that the proxy sends the
listener's Navidrome username. If a report exists for a different year,
select it in the gallery. To collect an eligible past year, set
**On-load backfill year**, enable the plugin, and clear the override after
verification. [Plugin settings](CONFIGURATION.md#navidrome-plugin)

## A queued listener refresh times out

Look for Navidrome's `Task execution failed` with
`context deadline exceeded` in the `refresh` queue. Jobs run one at a time.
Measure the elapsed time between `Executing task` and the failure for the
same task ID. In v0.65.0 each job has up to 60 seconds, subject to the server's
`Plugins.MaxTaskDuration` cap. If an unusually low server cap caused the
failure, restore the intended cap. If the job reaches the plugin's own limit,
use the refresh and proxy logs to identify slow collection or upload before
retrying. Check the saved snapshot for an accepted upload if the timeout
occurred near the end. [Navidrome v0.65.0 task limits](https://github.com/navidrome/navidrome/blob/v0.65.0/plugins/README.md#task)

## Wrapped rejects SQLite state permissions

Wrapped can fail before opening its listener. Run `navidrome-wrapped
check-config` privately with the service's environment, working directory,
and user account to see the failing path or permission check.
On Unix, the service account must own the state directory (mode `0700`) and
each existing SQLite file and sidecar (mode `0600`). Check for symlinks,
unexpected hard links, and extended permissions. Stop Wrapped and any
other SQLite clients before repairing ownership or modes on the verified
paths. Keep the WAL with its database. Repeat `check-config` before restarting.
[SQLite deployment requirements](spec.md#deployment)

## Reproduce with synthetic data

Run `./preview/compatibility.sh 0.65.0 0.63.2 0.62.0` from the repository root.
The isolated fixtures check missing imports on both older hosts. On v0.65.0
they check unresolved library plays, private endpoint denial, TLS hostname
verification, missing and invalid bearer tokens, unchanged snapshots after
stale uploads, and report discovery for an unassigned listener.
[Preview setup](preview/README.md#compatibility-matrix)

Additional checks used a disposable v0.65.0 preview. A synthetic scrobble
submitted with history disabled was absent from the saved report. A
submission after re-enabling history appeared in the next refresh. Using a
trust bundle that omitted the fixture CA caused upload failures. A separate
run with `Plugins.MaxTaskDuration` set to `1ms` caused both queued jobs to
time out. Both failures preserved the saved snapshots. `check-config`
rejected a disposable state directory at mode `0755` and accepted it at
`0700` without creating a database.
