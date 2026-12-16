# Connect and sync source content

These commands require a compatible Colony API with source installation enabled.
Provider credentials belong to the hosted service. Users authorize Google
Workspace, Microsoft 365, Slack or Discord in their browser. Provider tokens
and client secrets are managed by the hosted service.

Select your organization and instance using the existing flags or saved context:

```sh
antfly-cloud login
antfly-cloud --org YOUR_ORG --instance YOUR_INSTANCE connections connect google-workspace --services drive,gmail,calendar
```

The link opens Antfly first. Sign in using the same Antfly user that started the
command, then continue to Google, Discord or Slack to approve access. The command waits for the
installation result and prints the connection ID. `--no-browser` prints the URL
without opening it; `--no-wait` returns the URL and flow ID immediately. An existing
Google connection can enable additional services with `--reconnect CONNECTION_ID`.
Drive, Gmail and Calendar share one Google Workspace connection.

List content and preview a selection, using the IDs returned by the server:

```sh
antfly-cloud connections list
antfly-cloud connections resources CONNECTION_ID --resource gmail
antfly-cloud sources preview --connection CONNECTION_ID --resource gmail --select LABEL_ID --attachments
```

For Drive select one folder (`--resource drive --select FOLDER_ID`); `--parent`
browses that folder's children when listing resources. Calendar uses
`--resource calendar --select CALENDAR_ID`. Gmail messages must match every selected
label. Resource listings may return a next cursor; pass it with `--cursor`.

Create a source in a dedicated destination table you have provisioned:

```sh
antfly-cloud sources add --connection CONNECTION_ID --resource gmail --select LABEL_ID --attachments --name customer-mail --table SOURCE_TABLE --every 15m
antfly-cloud sources list
antfly-cloud sources runs wait SOURCE_ID RUN_ID
```

To declare sources in a versioned file, inspect runs and readiness, or retire
sources, see [Manage sources from the CLI](sources-manifest.md).

The default sharing policy is private to the current user. `--shared` explicitly
shares with all readers authorized for the destination table. Attachments are
opt-in. Previews include one parent and up to eight attachment samples, with each
text sample limited to 8 KiB. Calendar Drive attachments also need the connection's Drive grant. The
server needs PDF/OCR extraction tools for those attachment formats.

Source creation queues the first run and prints its ID and idempotency key. Watch
that run with `sources runs wait`; `sources run` submits another acquisition.
The printed watch and retry commands pin the resolved organization and instance
IDs. They also retain an explicit config path and the resolved API URL, with
shell quoting, so copying a command cannot silently switch Cloud contexts.
Queue acceptance does not mean the content is searchable. Check processing
readiness and the published catalog before searching.
If first-run submission fails after the source is saved, JSON errors include
`source_id` and, when the submission was sent, `idempotency_key`. Use the printed
retry command; do not repeat `sources add`.

For Discord run `connections connect discord`, select the server in the provider
browser, then list `connections resources CONNECTION_ID --resource discord` and
use channel IDs with `sources preview` / `sources add`. Slack uses
`connections connect slack` and `--resource slack`. The managed Discord app needs
Message Content access and installation in the selected server. Each source stays
bound to its connection's server/workspace.

After successful publication, use the normal selected Cloud context with
`antfly-grep --cloud --files` and search the source alias. Provider authorization,
destination table access and source sharing are separate checks. Unsupported API
versions and unavailable installations return explicit errors.

Organization owners/admins can select source connections. A destination table write
grant alone does not authorize importing another user’s private provider content.

## Microsoft 365

Microsoft sources require a compatible server with Microsoft 365 enabled.
Connect a work or school account; SharePoint usually requires administrator
approval. OneDrive quick start requests only access to your own work OneDrive.

```sh
antfly-cloud connections connect microsoft-365
# Or start with your own work OneDrive:
antfly-cloud connections connect microsoft-365 --services onedrive

antfly-cloud sources preview --connection CONNECTION_ID --resource sharepoint --select 'https://contoso.sharepoint.com/sites/research/Documents'
antfly-cloud sources add --connection CONNECTION_ID --resource sharepoint --select 'https://contoso.sharepoint.com/sites/research/Documents' --name Reports --table knowledge
# Own OneDrive instead of a SharePoint link:
antfly-cloud sources add --connection CONNECTION_ID --resource onedrive --name 'My OneDrive' --table knowledge
```

The server resolves the drive and folder IDs during preview. If a site-only
link returns libraries, choose one and repeat with its browser URL. CLI sources
are private to the signed-in user and default to hourly sync and a one-hour
access lease. Use the dashboard for Specific people or to request tenant
administrator approval.

A source manager must create the first managed source in the `knowledge`
table before members can add their own. OneDrive selects the whole work drive.
Large drives may exceed the permission audit limit and fail to sync.

If the response to a save is uncertain, inspect `sources list --all` before running
`sources add` again. If the source was saved but its first sync could not be
confirmed, use the `sources run` command printed by the CLI. That command
targets the saved source and reuses the run key if a submission was attempted.
Use the printed watch command to check progress after the run is queued.

Content sync and permission checks have separate schedules. For example,
`--every 24h --permission-ttl 1m` refreshes content daily and requires successful
access checks less than a minute old. Hosted workers schedule recurring checks
at their due times; search pauses if checks cannot complete before the lease
expires. The default validity is 15 minutes. Adding another service to the same
Workspace connection preserves access checks for its existing sources.


Slack previews reuse their sampled message and attachment bytes instead of fetching
the same history again. Background attachment throttling honors the provider's
Retry-After deadline across worker restarts; repeated manual sync requests are
unnecessary during that cooldown. Adding a Google service to the same Workspace
account preserves running backfill checkpoints as well as published access checks.
Account, selection and processing changes still require a fresh run.

### Authorize each viewer through Drive or Microsoft 365

For a managed Google Workspace Drive folder, OneDrive work drive or SharePoint
library, add `--provider-permissions` to `antfly-cloud sources add`. This selects
direct text acquisition. Use a permission lease of at most one hour. Leave
`--shared` off. Each reader needs table access and a separate personal OAuth
connection for the matching provider. Choose SharePoint for team libraries.

`add`, `plan` and `apply` require `federated_search: true` in `sources capabilities --json`
for provider permissions, including those inherited when a manifest omits
`permissions` on an existing source. If ranked search is unavailable, the
command exits 6 (`unsupported`) before saving any sources. The CLI skips this
check for an explicitly declared static audience. The server still decides
whether an audience change is allowed. Do not use `--shared` as a workaround.

The source is available through ranked search. Raw table access and exhaustive
grep cannot perform these checks. Revoking personal consent removes that
reader's delegated access without stopping the shared import. Choose a new
source when changing between provider checks and a static audience.
