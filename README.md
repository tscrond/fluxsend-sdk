# FluxSend Go SDK

The FluxSend Go SDK provides typed, context-aware access to the FluxSend developer
API used by the FluxSend CLI.

[Read the full Go SDK documentation](https://docs.fluxsend.app/sdks/go/).

> Latest release: `v0.1.1`. The SDK remains on `v0.x`; exported APIs may change
> until `v1.0.0`.

## Requirements

- Go 1.27.5 or newer
- A FluxSend deployment URL
- A personal or workspace API key for authenticated operations

Public sharing operations can be used without an API key.

## Install

```sh
go get github.com/tscrond/fluxsend-sdk@v0.1.1
```

The public package name is `fluxsend`:

```go
import fluxsend "github.com/tscrond/fluxsend-sdk"
```

## First request

```go
ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()

client, err := fluxsend.NewClient(fluxsend.Config{
	BaseURL: "https://fluxsend.app",
	APIKey:  os.Getenv("FLUXSEND_API_KEY"),
})
if err != nil {
	return err
}

workspaces, err := client.ListWorkspaces(ctx)
if err != nil {
	return err
}
```

Keep API keys in server-side configuration or a secrets manager. Do not embed
them in browser code.

## File version history

Personal file IDs use the SDK's `int` form; workspace and version IDs stay
opaque strings. Follow `NextCursor` exactly as returned to page through
retained versions:

```go
page, err := client.ListPersonalFileVersions(ctx, fileID, 50, "")
if err != nil {
	return err
}
for {
	for _, version := range page.Versions {
		// Inspect metadata with GetPersonalFileVersion, open a streaming
		// download with DownloadPersonalFileVersion, or retain version.ID
		// for a pinned share.
		_ = version
	}
	if page.NextCursor == "" {
		break
	}
	page, err = client.ListPersonalFileVersions(ctx, fileID, 50, page.NextCursor)
	if err != nil {
		return err
	}
}

download, err := client.DownloadPersonalFileVersion(ctx, fileID, retainedID, "download")
if err != nil {
	return err
}
defer download.Body.Close()

restored, err := client.RestorePersonalFileVersion(ctx, fileID, retainedID,
	fluxsend.RestoreFileVersionRequest{ExpectedCurrentVersionID: currentID})
if errors.Is(err, fluxsend.ErrConflict) {
	return fmt.Errorf("current version changed; refresh the history before deciding again")
} else if err != nil {
	return err
}

deleted, err := client.DeletePersonalFileVersion(ctx, fileID, retainedID)
if err != nil {
	return err
}
_ = deleted.VersionID // Permanent: the retained object is now unavailable.

pinned, err := client.CreateQuickShare(ctx, fluxsend.QuickShareRequest{
	Object: "report.pdf", Duration: "24h", VersionID: restored.ID,
})
```

Leave `VersionID` empty to create an existing-style link that follows the
logical file's current version. A non-empty version creates an immutable pin.
It is rejected when the version does not belong to that file, and the link
fails closed if the pinned version is later deleted. Version downloads stream
through `*Download`; metadata models never expose buckets or storage keys.

The workspace equivalents are `ListWorkspaceFileVersions`,
`GetWorkspaceFileVersion`, `DownloadWorkspaceFileVersion`,
`RestoreWorkspaceFileVersion`, and `DeleteWorkspaceFileVersion`.

File retention overrides use `GetPersonalFileRetention` /
`UpdatePersonalFileRetention` or their workspace counterparts. Workspace share
management uses `CreateWorkspaceShare`, `ListWorkspaceShares`, and
`RevokeWorkspaceShare`; `ChangeMemberSharePermission` manages member capability.
Public workspace shares are handled by `GetPublicWorkspaceShareInfo`,
`ResolvePublicWorkspaceShare`, and streaming `DownloadPublicWorkspaceShare`.

`Restore*` and `Delete*` are never automatically retried. A transport error
can therefore leave the outcome unknown: refresh the version list before
deciding whether to issue the action again. Restore always appends a new
version, while delete is permanent.

## Documentation

| Topic | Guide |
| --- | --- |
| Installation and first request | [Go SDK quickstart](https://docs.fluxsend.app/sdks/go/quickstart/) |
| Hosted/self-hosted configuration and API keys | [Configuration & authentication](https://docs.fluxsend.app/sdks/go/configuration-authentication/) |
| Typed errors, retries, and cancellation | [Errors & reliability](https://docs.fluxsend.app/sdks/go/errors-reliability/) |
| Direct uploads, chunked uploads, and downloads | [Files & transfers](https://docs.fluxsend.app/sdks/go/files-transfers/) |
| Operation coverage and compatibility | [Operations & versions](https://docs.fluxsend.app/sdks/go/operations-versions/) |
| Generated API reference | [docs.fluxsend.app/api](https://docs.fluxsend.app/api/) |

The SDK covers all 90 operations in the FluxSend CLI API contract: 84
API-key-backed operations and 6 public sharing operations.

## Development

Regenerate the typed SDK from the backend contract:

```sh
go run ./internal/genref \
  -spec ../fluxsend-backend/docs/swagger.json \
  -out reference/operations.go \
  -types-out reference/types.go \
  -names internal/genref/names.json \
  -public-out operations.go \
  -public-types-out types.go
```

Run the main checks:

```sh
go test -race -count=1 ./...
go vet ./...
govulncheck ./...
```

Run the PostgreSQL and MinIO integration suite:

```sh
./scripts/run-integration.sh
```

Release and rollback instructions are in [RELEASING.md](RELEASING.md). Supported
operations and known limits are listed in [CHANGELOG.md](CHANGELOG.md).

## License

See [LICENSE](LICENSE).
