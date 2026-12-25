package fluxsend

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWorkspaceSharingAndPerFileRetentionOperations(t *testing.T) {
	requests := map[string]map[string]any{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests[r.Method+" "+r.URL.Path] = nil
		if r.Body != nil {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err == nil {
				requests[r.Method+" "+r.URL.Path] = body
			}
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /api/workspaces/ws/files/file-1/shares":
			io.WriteString(w, `{"response":{"id":"share-1","workspace_id":"ws","file_id":"file-1","target":"pinned","pinned_version_id":"version-1","pinned_version_number":2}}`)
		case "GET /api/workspaces/ws/shares":
			io.WriteString(w, `{"response":[{"id":"share-1","target":"current"}]}`)
		case "POST /api/workspaces/ws/shares/share-1/revoke":
			io.WriteString(w, `{"response":{"id":"share-1","revoked_at":"2026-12-25T12:00:00Z"}}`)
		case "PATCH /api/workspaces/members/share-permission":
			io.WriteString(w, `{"response":{"workspace_id":"ws","user_id":"user-2","can_share":false,"share_permission_override":false}}`)
		case "PATCH /api/workspaces/ws/files/file-1/retention":
			io.WriteString(w, `{"response":{"workspace_id":"ws","file_id":"file-1","version_retention_seconds":86400,"version_retention_seconds_source":"file"}}`)
		default:
			http.Error(w, "unexpected request", http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := mustTestClient(t, server, "key")
	ctx := context.Background()

	share, err := client.CreateWorkspaceShare(ctx, "ws", "file-1", WorkspaceShareCreateRequest{
		Duration: "24h", Email: "member@example.com", Password: "secret", VersionID: "version-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if share.ID != "share-1" || share.Target != "pinned" || share.PinnedVersionNumber == nil || *share.PinnedVersionNumber != 2 {
		t.Fatalf("share = %+v", share)
	}
	if body := requests["POST /api/workspaces/ws/files/file-1/shares"]; body["version_id"] != "version-1" || body["email"] != "member@example.com" {
		t.Fatalf("create body = %#v", body)
	}

	shares, err := client.ListWorkspaceShares(ctx, "ws")
	if err != nil || len(shares) != 1 || shares[0].ID != "share-1" {
		t.Fatalf("shares = %#v, err = %v", shares, err)
	}
	revoked, err := client.RevokeWorkspaceShare(ctx, "ws", "share-1")
	if err != nil || revoked.RevokedAt == nil {
		t.Fatalf("revoked = %+v, err = %v", revoked, err)
	}
	permission, err := client.ChangeMemberSharePermission(ctx, WorkspaceMemberSharePermissionRequest{
		WorkspaceID: "ws", UserID: "user-2", SharePermissionOverride: OptionalValue(false),
	})
	if err != nil || permission.SharePermissionOverride == nil || *permission.SharePermissionOverride {
		t.Fatalf("permission = %+v, err = %v", permission, err)
	}
	if body := requests["PATCH /api/workspaces/members/share-permission"]; body["share_permission_override"] != false {
		t.Fatalf("permission body = %#v", body)
	}

	retention, err := client.UpdateWorkspaceFileRetention(ctx, "ws", "file-1", FileRetentionUpdateRequest{
		VersionRetentionSeconds: OptionalValue[int64](86400),
	})
	if err != nil || retention.VersionRetentionSeconds != 86400 {
		t.Fatalf("retention = %+v, err = %v", retention, err)
	}
	if body := requests["PATCH /api/workspaces/ws/files/file-1/retention"]; body["version_retention_seconds"] != float64(86400) {
		t.Fatalf("retention body = %#v", body)
	}
}

func TestPublicWorkspaceShareCanResolveAndDownloadWithoutAPIKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "" {
			t.Errorf("%s sent API key", r.URL.Path)
		}
		switch r.URL.Path {
		case "/api/workspace-shares/info/token":
			io.WriteString(w, `{"response":{"file_name":"report.pdf","target":"current","expires_at":"2026-12-26T00:00:00Z"}}`)
		case "/api/workspace-shares/resolve/token":
			io.WriteString(w, `{"response":{"url":"https://download.example/report","file_name":"report.pdf"}}`)
		case "/api/workspace-d/token":
			io.WriteString(w, "workspace bytes")
		default:
			http.Error(w, "unexpected request", http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := mustTestClient(t, server, "key")
	ctx := context.Background()

	info, err := client.GetPublicWorkspaceShareInfo(ctx, "token")
	if err != nil || info.FileName != "report.pdf" || info.Target != "current" {
		t.Fatalf("info = %+v, err = %v", info, err)
	}
	resolved, err := client.ResolvePublicWorkspaceShare(ctx, "token", "download", SharePasswordRequest{Password: "secret"})
	if err != nil || resolved.FileName != "report.pdf" || resolved.URL == "" {
		t.Fatalf("resolved = %+v, err = %v", resolved, err)
	}
	download, err := client.DownloadPublicWorkspaceShare(ctx, "token", "download")
	if err != nil {
		t.Fatal(err)
	}
	defer download.Body.Close()
	if body, err := io.ReadAll(download.Body); err != nil || string(body) != "workspace bytes" {
		t.Fatalf("download = %q, err = %v", body, err)
	}
}
