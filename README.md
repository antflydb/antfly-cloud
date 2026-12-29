# Antfly Cloud

Public CLI, SDKs, examples, and API contract for Antfly Cloud.

The source of truth for the Antfly Cloud service implementation lives in the
private Colony repository. This repository owns public client code and public
release artifacts.

## Human SQL connections

When your deployment enables human SQL access, use `antfly-cloud login` followed by
`antfly-cloud psql production --host sql.example.com`. Substitute your instance
and its TLS hostname. For another driver, `antfly-cloud db token production --json`
returns the username, password, connection deadline and session deadline.
Keep the response out of logs.

For pgx v5, construct the Go SDK client with `NewClientWithTokenSource` and
a callback that returns the current user's CLI bearer. The helper in
`github.com/antflydb/antfly/go/pkg/identity/pgxauth` gets a fresh credential
for each physical connection and checks session expiry before reuse.

```go
cfg, err := pgxpool.ParseConfig("postgres://sql.example.com/default?sslmode=verify-full")
if err != nil {
    return err
}
source := client.DatabaseCredentialSource(orgID, instanceID)
if err := pgxauth.Configure(cfg, source); err != nil {
    return err
}
pool, err := pgxpool.NewWithConfig(ctx, cfg)
if err != nil {
    return err
}
defer pool.Close()
```

Use separate pools for each user and destination. Close the pool when the
account changes. Expiry or a membership change may interrupt a borrowed
connection. Check the outcome of an in-flight write before retrying.

## v0.4 client changes

To archive an import job, send POST to `.../import-jobs/{job_id}/archive`. The former DELETE alias has been removed. Archiving keeps the job and its run history.

The disabled account email change and confirmation operations have been removed from the public contract.

Use `antfly-cloud sources run <source>` in scripts that previously invoked
`sources sync`. Both commands used the hosted acquisition-run API.

Configure AI provider credentials on the cloud instance that uses them.
The SDK has removed the organization-level hooks `useAIProviderConfigs`,
`useCreateAIProviderConfig`, `useUpdateAIProviderConfig`, and
`useDeleteAIProviderConfig`, along with their provider configuration types.

The exported TypeScript `client` defaults to the management API base URL. For published search queries and row lookups, pass the platform origin (for example, `baseUrl: "https://platform.antfly.io"`) in the request options. For signup operations, pass the auth server base (for example, `baseUrl: "https://auth.antfly.io/auth/v1"`). Publication uploads use the management URL and accept a `Uint8Array` chunk with the `Upload-Offset` header.

## Layout

```text
openapi.yaml          Public Antfly Cloud OpenAPI bundle
go/                  Go CLI and SDK packages
ts/                  TypeScript packages
examples/            SDK usage examples
docs/                Public client documentation
```

## Packages

- TypeScript SDK: `@antfly/cloud-sdk`
- Go SDK import path: `github.com/antflydb/antfly-cloud/go/pkg/sdk`
- CLI command: `antfly-cloud`

The TypeScript client and constants do not require a UI framework. For
`@antfly/cloud-sdk/hooks`, install React 19, Next.js 16, TanStack React Query 5
and Sonner 2 in your application.

## Install the CLI

Prebuilt macOS and Linux binaries, checksum verification, and release discovery
are documented in [CLI releases](docs/cli-releases.md). Homebrew is optional.

## Development

Use Node.js 26.15.0 LTS (`.node-version`), npm 12.2.3, pnpm 12.29.0
(`ts/package.json`), and Go 1.27.5 (`go/go.mod`). Node 26 does not bundle
Corepack; install it before enabling the pinned pnpm version:

```sh
npm install --global npm@12.2.3 corepack@0.37.0
corepack enable
corepack prepare pnpm@12.29.0 --activate
```

The TypeScript SDK supports Node.js 20.19+ and browsers. Development and CI use
the pinned LTS version. The workspace checks types with TypeScript 7. SDK
generation and declaration builds use TypeScript 6 for its JavaScript compiler API.

Dependabot checks Actions, Go modules, the pnpm workspace, and Python release
dependencies weekly. Minor and patch dependency updates are grouped; major
updates remain separate for review.
Keep the SDK's TypeScript dependency on 6.x until the declaration tooling supports 7.
Keep runtime files, package-manager pins, and release workflows synchronized when
upgrading the toolchain. Python 3.15 runs the CLI release controls; the publisher's
hash-locked dependencies are in `scripts/release/requirements.txt`. This repository
does not publish a Python SDK.

```sh
make test
```

The SDKs are generated from `openapi.yaml`. Colony is responsible for producing
the public API bundle; this repository is responsible for validating and
releasing public clients.


See [managed instance capacity](docs/instance-capacity.md) for CLI creation, live credit estimates, and resizing.

For enterprise SSO, `antfly-cloud login --email you@your-company.com` pre-fills
account discovery in the browser. Your identity provider completes sign-in,
then you approve the CLI device request. If SSO reports
`SSO_MFA_POLICY_REQUIRED`, an organization admin must delegate authentication
in Settings > Identity, verify the provider, and enable it again. This delegates
MFA policy to your identity provider. The CLI cannot override that decision.

See [connected sources](docs/connected-sources.md) for browser authorization, resource selection, attachment previews and private sync.
See [manage sources from the CLI](docs/sources-manifest.md) for declarative `plan`/`apply`, runs, readiness, retirement and script exit codes.

## Release approval and publishing credentials

The CLI release build tests and packages `v*` tags without publishing credentials.
A separate promotion workflow loaded from `main` verifies the live tag and build
artifact, then records the payload and its SHA256 manifest for review.
Both release candidates and stable releases require approval through the
`antfly-cloud-cli-release` environment. One of the same five Antfly release
reviewers must approve; the person who triggered the run cannot self-approve.
Emergency administrator bypass remains enabled, matching Antfly.
Restrict the protected environment to the exact `main` branch, with no tag rules.

Store `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_ENDPOINT_URL`, and
`HOMEBREW_APP_PRIVATE_KEY` as secrets in that protected environment. Remove
Cloud's repository copies and access to the organization private-key secret so
other jobs cannot retrieve the publishing credentials without approval. The
App client ID remains the shared organization variable `HOMEBREW_APP_CLIENT_ID`.
The App is installed only on `antflydb/homebrew-taps` with Contents read/write
access. Stable releases mint a short-lived tap-only token after approval;
release candidates skip the stable formula update and do not mint that token.

The publisher verifies the original build artifact ID, manifest digest, tag,
commit, and every file before uploading the prepared files. It does not rebuild
after approval, and refuses to overwrite a different versioned R2 object.
Rotate the App key by updating its organization secret for Antfly and its
protected environment secret for Cloud before deleting the old App key.
See [CLI releases](docs/cli-releases.md) for release and recovery steps.

### Private GCS sources

Select the instance and register the bucket and its allowed prefix.

```sh
antfly-cloud instance use my-instance
antfly-cloud connections add gcs --name "Private docs" --bucket my-bucket --prefix documents
```

Give the returned connection ID to your Cloud operator so they can bind its
import identity. After the bucket owner grants read access, preview the
connection and create a private source:

```sh
antfly-cloud sources preview --connection CONNECTION_ID
antfly-cloud sources add --connection CONNECTION_ID --name my-docs --table docs
antfly-cloud sources list
antfly-grep --cloud --source my-docs 'a known phrase'
```

Preview verifies a sample through the Cloud API. The first sync verifies access
from the indexing worker. Use `--table docs` on preview to authorize it as a
writer of the destination table.

For projected PDF page text, add `--page-provenance` to preview and add. The
preview checks the original PDF citation metadata against the page text digest.
